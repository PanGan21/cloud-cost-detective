package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

const (
	// questionLimit is the most questions in one conversation (section 5.8.5).
	questionLimit = 10
	// questionTimeout is the time limit of one question (section 5.8.1).
	questionTimeout = 5 * time.Minute
	// bytesPerToken estimates tokens as bytes divided by 4 (section 5.8.1).
	bytesPerToken = 4
	// maxModelRequests stops a model that never gives a final answer.
	maxModelRequests = maxToolCalls + 3
)

const (
	// invalidAnswerText says only what happened. The fix says what to do, and the UI shows the evidence with its own words.
	invalidAnswerText = "The model did not return a valid answer."
	invalidAnswerFix  = "Try again, or rephrase the question. If it happens often, test the model in Settings."
	cancelledText     = "You stopped the question."
	tooLargeText      = "Result too large: ask for fewer rows or a shorter period."
	reportQuestion    = "Why did the cost change between the two periods?"
)

// errNoData is the error of a question on a workspace with no cost data.
var errNoData = domain.Errorf(domain.KindConflict, "Import a billing file or try the sample data first.", "The workspace has no cost data to ask about.")

// question is one question to answer: from the user, or for a report paragraph.
type question struct {
	text           string
	findingKey     string
	conversationID string
	turn           int
	source         LogSource
	history        []storage.AILog
	// report is set for a report paragraph, which uses a guided Increase question with fixed periods.
	report *reportParams
}

type reportParams struct {
	period, compare domain.Period
	currency        domain.Currency
}

// runner answers one question.
type runner struct {
	s       *Service
	st      stored
	q       question
	mode    AssistantMode
	started time.Time
	p       *provider
	red     *redaction
	ix      *evidenceIndex
	env     *toolEnv
	budget  int
	// calls counts the tool calls of the question.
	calls int
	val   Validation
	// requests and responses are the exact bodies, for the AI log.
	requests, responses []json.RawMessage
	// evidenceMessages are the messages whose content is evidence, for answer validation.
	evidenceMessages []message
	// lastMessages are the messages of the last request and its reply, for the retry.
	lastMessages []message
}

// outcome is the stored and the shown result of a question.
type outcome struct {
	result AnswerResult
	log    storage.AILog
}

// answer answers a question and returns its result and its AI log row. A
// failure of the AI provider gives a result with the status failed and a
// KindUpstream error. A cancelled question gives the context error.
func (s *Service) answer(ctx context.Context, st stored, q question, progress func(int, string)) (outcome, error) {
	progress(5, "Getting evidence")
	cov, err := s.engine.Coverage(ctx)
	if err != nil {
		return outcome{}, err
	}
	if cov.Empty {
		return outcome{}, errNoData
	}
	key, err := s.apiKey(st)
	if err != nil {
		return outcome{}, err
	}
	p, err := newProvider(st.AssistantSettings, key, s.transport)
	if err != nil {
		return outcome{}, err
	}
	red, err := newRedaction(ctx, s.store, st.AssistantSettings, true)
	if err != nil {
		return outcome{}, err
	}
	rows, err := decodeLogs(q.history)
	if err != nil {
		return outcome{}, err
	}
	earlier := make([][]Evidence, len(rows))
	for i, row := range rows {
		earlier[i] = row.evidence
	}
	ix := newEvidenceIndex(earlier)
	r := &runner{
		s: s, st: st, q: q, mode: st.mode(), started: time.Now(), p: p, red: red, ix: ix,
		env:    &toolEnv{engine: s.engine, findings: s.findings, set: st.AssistantSettings, red: red, ev: ix},
		budget: (st.ContextTokens - st.AnswerTokens) * bytesPerToken,
	}
	sent := reportQuestion
	if q.report == nil {
		if sent, err = red.question(ctx, q.text); err != nil {
			return outcome{}, err
		}
	}
	r.val = Validation{SentQuestion: sent, Errors: []string{}, UnmatchedNumbers: []string{}, UnknownNames: []string{}}
	user, fixed, err := r.firstMessage(ctx, sent, cov)
	if err != nil {
		return outcome{}, err
	}
	if fixed != "" {
		answer := Answer{Facts: []AnswerFact{}, PossibleCauses: []AnswerCause{}, NextSteps: []AnswerText{},
			Unknowns: []AnswerText{{Text: fixed, Parts: []TextPart{{Text: fixed}}}}}
		return r.finish(ctx, AnswerAnswered, &answer)
	}
	progress(30, "Waiting for the model")
	content, err := r.converse(ctx, user, rows)
	if err != nil {
		return r.failed(ctx, err)
	}
	progress(90, "Validating the answer")
	raw, err := parseAnswer(content)
	if err != nil {
		r.val.Retried = true
		r.val.Errors = append(r.val.Errors, err.Error())
		if content, err = r.retry(ctx, content, err); err != nil {
			return r.failed(ctx, err)
		}
		if raw, err = parseAnswer(content); err != nil {
			r.val.Errors = append(r.val.Errors, err.Error())
			r.val.Error, r.val.Fix = invalidAnswerText, invalidAnswerFix
			return r.finish(ctx, AnswerInvalid, nil)
		}
	}
	v, err := r.validator()
	if err != nil {
		return outcome{}, err
	}
	answer, checked := v.validate(raw)
	r.val.LeftOut, r.val.UnmatchedNumbers, r.val.UnknownNames = checked.LeftOut, checked.UnmatchedNumbers, checked.UnknownNames
	// An answer with no statements tells the user nothing, so it is not a valid answer.
	if answer.empty() {
		r.val.Errors = append(r.val.Errors, "The answer has no statements that cite valid evidence.")
		r.val.Error, r.val.Fix = invalidAnswerText, invalidAnswerFix
		return r.finish(ctx, AnswerInvalid, nil)
	}
	return r.finish(ctx, AnswerAnswered, &answer)
}

// failed records a question that the AI provider failed, or that the user
// stopped after requests went to the AI provider. Other errors record nothing.
func (r *runner) failed(ctx context.Context, err error) (outcome, error) {
	var p *providerError
	switch {
	case errors.As(err, &p):
		r.val.Error, r.val.Fix, r.val.ProviderError = p.Detail, p.Fix, p.Raw
		out, ferr := r.finish(ctx, AnswerFailed, nil)
		if ferr != nil {
			return outcome{}, ferr
		}
		return out, asUpstream(err)
	case errors.Is(err, context.Canceled) && len(r.requests) > 0:
		r.val.Error = cancelledText
		// The context of the job is cancelled, but the log row must still record the requests that went to the AI provider.
		if _, ferr := r.finish(context.WithoutCancel(ctx), AnswerCancelled, nil); ferr != nil {
			return outcome{}, errors.Join(err, ferr)
		}
	}
	return outcome{}, err
}

// firstMessage returns the user message with the question and the evidence.
// In guided mode, it runs the tools of the question type. A unit cost
// question gets a fixed answer and needs no model.
func (r *runner) firstMessage(ctx context.Context, sent string, cov analytics.Coverage) (message, string, error) {
	var evidence map[string]any
	if r.q.report != nil || r.mode == ModeGuided {
		ev, qtype, fixed, err := r.s.guidedEvidence(ctx, r.env, sent, r.q.findingKey, r.q.report, cov)
		r.val.QuestionType = qtype
		if err != nil || fixed != "" {
			return message{}, fixed, err
		}
		evidence = ev
	} else {
		fid, err := r.s.findingID(ctx, r.ix, r.q.findingKey)
		if err != nil {
			return message{}, "", err
		}
		currencies := []domain.Currency{}
		for _, c := range cov.Currencies {
			currencies = append(currencies, c.Currency)
		}
		evidence = map[string]any{
			"reference_date": cov.ReferenceDate.String(), "first_date": cov.FirstDate.String(), "data_end_date": cov.DataEndDate.String(),
			"last_full_month": periodArg(reports.LastFullMonth(*cov.ReferenceDate)), "currencies": currencies,
		}
		if fid != "" {
			evidence["finding_on_screen"] = fid
		}
	}
	redacted, err := r.red.value(ctx, evidence)
	if err != nil {
		return message{}, "", err
	}
	text, err := userMessage{Question: sent, Evidence: redacted}.text()
	if err != nil {
		return message{}, "", err
	}
	return message{Role: "user", Content: text}, "", nil
}

// findingID gives the finding on the screen its F-ID, or returns "" when the question has no finding.
func (s *Service) findingID(ctx context.Context, ix *evidenceIndex, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	d, err := s.findings.Get(ctx, key)
	if err != nil {
		return "", err
	}
	return ix.finding(key, d.Finding.Title), nil
}

// guidedEvidence runs the tools of a guided question and returns the evidence
// object, before redaction. The preview and the question use it, so the
// preview shows what the question sends. A unit cost question with no samples of its driver gets a fixed answer.
func (s *Service) guidedEvidence(ctx context.Context, env *toolEnv, sent, findingKey string, report *reportParams, cov analytics.Coverage) (map[string]any, QuestionType, string, error) {
	fid, err := s.findingID(ctx, env.ev, findingKey)
	if err != nil {
		return nil, "", "", err
	}
	qtype := classify(sent, findingKey)
	var p guidedParams
	if report != nil {
		qtype = QuestionIncrease
		p = guidedParams{period: report.period, compare: report.compare, dimension: domain.DimensionService,
			filters: []filterArg{{Dimension: "currency", Values: []string{string(report.currency)}}}}
	} else {
		if qtype == QuestionUnitCost {
			has, err := s.hasDriver(ctx, unitDriver(strings.ToLower(sent)))
			if err != nil {
				return nil, "", "", err
			}
			if !has {
				return nil, qtype, unitCostAnswer, nil
			}
		}
		services, err := serviceNames(ctx, s.engine, cov)
		if err != nil {
			return nil, "", "", err
		}
		p = params(sent, *cov.ReferenceDate, services, accountIDs(cov), env.set, env.red.r)
	}
	results, err := runPlan(ctx, env, plan(qtype, p, fid))
	if err != nil {
		return nil, "", "", err
	}
	return map[string]any{"reference_date": cov.ReferenceDate.String(), "results": results}, qtype, "", nil
}

func accountIDs(cov analytics.Coverage) []string {
	out := make([]string, len(cov.Accounts))
	for i, a := range cov.Accounts {
		out[i] = a.BillingAccountID
	}
	return out
}

func size(msgs []message) int {
	n := 0
	for _, m := range msgs {
		b, _ := json.Marshal(m)
		n += len(b)
	}
	return n
}

// converse sends the question and, in tool mode, runs the tool calls of the
// model until it gives its final answer (section 5.8.2).
func (r *runner) converse(ctx context.Context, user message, history []logRow) (string, error) {
	system := message{Role: "system", Content: systemPrompt(r.mode)}
	r.evidenceMessages = append(r.evidenceMessages, user)
	room := r.budget - size([]message{system, user})
	if room < 0 {
		return "", domain.Errorf(domain.KindConflict, "Raise context_tokens in the AI settings, or ask about a shorter period.",
			"The evidence of this question is larger than the context of the model.")
	}
	if r.mode == ModeTool {
		// Tool mode keeps half of the room for the tool results.
		room /= 2
	}
	hist, err := r.historyMessages(ctx, history, room)
	if err != nil {
		return "", err
	}
	msgs := append(append([]message{system}, hist...), user)
	for range maxModelRequests {
		withTools := r.mode == ModeTool && r.calls < maxToolCalls
		reply, err := r.chat(ctx, msgs, withTools)
		if err != nil {
			return "", err
		}
		if !withTools || len(reply.ToolCalls) == 0 {
			return reply.Content, nil
		}
		msgs = append(msgs, message{Role: "assistant", Content: reply.Content, ToolCalls: reply.ToolCalls})
		for _, call := range reply.ToolCalls {
			msg, err := r.callTool(ctx, call, size(msgs))
			if err != nil {
				return "", err
			}
			msgs = append(msgs, msg)
			r.evidenceMessages = append(r.evidenceMessages, msg)
		}
	}
	return "", &providerError{Detail: "The model did not give a final answer after the tool calls.", Fix: invalidAnswerFix}
}

// toolReply is the tool message of a call, with the result after redaction.
func (r *runner) toolReply(ctx context.Context, call toolCall, v any) (message, error) {
	redacted, err := r.red.value(ctx, v)
	if err != nil {
		return message{}, err
	}
	b, err := json.Marshal(redacted)
	if err != nil {
		return message{}, err
	}
	return message{Role: "tool", ToolCallID: call.ID, Content: string(b)}, nil
}

// toolErrorResult is the result of a call that failed. It never repeats the input of the model.
func toolErrorResult(msg string) map[string]string { return map[string]string{"error": msg} }

// callTool runs one tool call of the model. Tool errors go to the model as
// the tool result. used is the size of the messages so far, for the budget.
func (r *runner) callTool(ctx context.Context, call toolCall, used int) (message, error) {
	if r.calls >= maxToolCalls {
		return r.toolReply(ctx, call, toolErrorResult("The limit of tool calls is reached. Give the final answer with the evidence that you have."))
	}
	r.calls++
	t, ok := findTool(call.Function.Name)
	if !ok {
		return r.toolReply(ctx, call, toolErrorResult("This tool does not exist. Use only the tools of the list."))
	}
	saved := r.ix.clone()
	rows := r.ix.rows
	result, err := t.run(ctx, r.env, json.RawMessage(call.Function.args()))
	var te toolError
	if errors.As(err, &te) {
		r.ix.restore(saved)
		return r.toolReply(ctx, call, toolErrorResult(te.msg))
	}
	if err != nil {
		return message{}, err
	}
	msg, err := r.toolReply(ctx, call, result)
	if err != nil {
		return msg, err
	}
	if used+len(msg.Content) <= r.budget {
		if r.ix.rows > rows {
			r.env.notePeriods(json.RawMessage(call.Function.args()))
		}
		return msg, nil
	}
	r.ix.restore(saved)
	return r.toolReply(ctx, call, toolErrorResult(tooLargeText))
}

// chat sends the messages and records the exchange.
func (r *runner) chat(ctx context.Context, msgs []message, withTools bool) (message, error) {
	req := chatRequest{Messages: msgs, MaxTokens: r.st.AnswerTokens}
	if withTools {
		req.Tools = definitions()
	}
	if r.st.Test != nil && r.st.Test.JSONMethod == JSONResponseFormat {
		req.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	resp, ex, err := r.p.chat(ctx, req)
	if ex.Request != nil {
		r.requests = append(r.requests, ex.Request)
		r.responses = append(r.responses, nonEmpty(ex.Response))
	}
	if err != nil {
		return message{}, err
	}
	reply, err := resp.reply()
	if err != nil {
		return message{}, &providerError{Detail: "The AI provider sent a response with no answer.", Fix: invalidAnswerFix}
	}
	r.lastMessages = append(msgs[:len(msgs):len(msgs)], reply)
	return reply, nil
}

func nonEmpty(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("null")
	}
	return b
}

// retry asks the model one more time after a parse or schema error, with the error and no tools.
func (r *runner) retry(ctx context.Context, content string, parseErr error) (string, error) {
	text, err := json.Marshal(retryMessage{Error: retryText + " The problem: " + parseErr.Error() + "."})
	if err != nil {
		return "", err
	}
	msgs := append(r.lastMessages[:len(r.lastMessages)-1:len(r.lastMessages)-1],
		message{Role: "assistant", Content: content}, message{Role: "user", Content: string(text)})
	reply, err := r.chat(ctx, msgs, false)
	if err != nil {
		return "", err
	}
	return reply.Content, nil
}

// historyTurn is one earlier question and answer of the conversation, after redaction.
type historyTurn struct {
	question string
	items    any
	answer   string
}

// historyMessages returns the earlier questions and answers of the
// conversation that fit in room bytes. The oldest evidence goes first, and
// then the oldest questions (section 5.8.5). The texts go through redaction
// again, in case they hold IDs that the current settings do not share.
func (r *runner) historyMessages(ctx context.Context, history []logRow, room int) ([]message, error) {
	var turns []historyTurn
	for _, row := range history {
		if row.log.Status != string(AnswerAnswered) || row.answer == nil {
			continue
		}
		items := make([]map[string]string, len(row.evidence))
		for i, e := range row.evidence {
			items[i] = map[string]string{"id": e.ID, "label": e.Label, "value": e.Value}
		}
		x, err := r.red.again(ctx, map[string]any{"question": row.val.SentQuestion, "items": items, "answer": modelAnswer(*row.answer)})
		if err != nil {
			return nil, err
		}
		m := x.(map[string]any)
		answer, err := json.Marshal(m["answer"])
		if err != nil {
			return nil, err
		}
		turns = append(turns, historyTurn{question: m["question"].(string), items: m["items"], answer: string(answer)})
	}
	build := func() ([]message, error) {
		var out []message
		for _, t := range turns {
			var evidence any
			if list, ok := t.items.([]any); ok && len(list) > 0 {
				evidence = map[string]any{"items": list}
			}
			text, err := userMessage{Question: t.question, Evidence: evidence}.text()
			if err != nil {
				return nil, err
			}
			out = append(out, message{Role: "user", Content: text}, message{Role: "assistant", Content: t.answer})
		}
		return out, nil
	}
	for {
		msgs, err := build()
		if err != nil || size(msgs) <= room {
			for i := 0; i < len(msgs); i += 2 {
				r.evidenceMessages = append(r.evidenceMessages, msgs[i])
			}
			return msgs, err
		}
		dropped := false
		for i := range turns {
			if turns[i].items != nil {
				turns[i].items, dropped = nil, true
				break
			}
		}
		if !dropped {
			turns = turns[1:]
		}
	}
}

// modelAnswer is an answer in the form that the model writes, for the history of a conversation.
func modelAnswer(a Answer) map[string]any {
	facts := make([]map[string]any, len(a.Facts))
	for i, f := range a.Facts {
		facts[i] = map[string]any{"text": f.Text, "evidence": f.Evidence}
	}
	causes := make([]map[string]any, len(a.PossibleCauses))
	for i, c := range a.PossibleCauses {
		causes[i] = map[string]any{"text": c.Text, "evidence": c.Evidence, "test": c.Test.Text}
	}
	texts := func(list []AnswerText) []string {
		out := make([]string, len(list))
		for i, t := range list {
			out[i] = t.Text
		}
		return out
	}
	return map[string]any{"facts": facts, "possible_causes": causes, "unknowns": texts(a.Unknowns), "next_steps": texts(a.NextSteps)}
}

// logRow is an AI log row with its JSON fields read.
type logRow struct {
	log      storage.AILog
	val      Validation
	answer   *Answer
	evidence []Evidence
}

func decodeLog(l storage.AILog) (logRow, error) {
	row := logRow{log: l}
	err := errors.Join(json.Unmarshal(l.Validation, &row.val), json.Unmarshal(l.Evidence, &row.evidence))
	if len(l.Answer) > 0 {
		row.answer = &Answer{}
		err = errors.Join(err, json.Unmarshal(l.Answer, row.answer))
	}
	if err != nil {
		return logRow{}, fmt.Errorf("read AI log row %s: %w", l.ID, err)
	}
	return row, nil
}

func decodeLogs(list []storage.AILog) ([]logRow, error) {
	out := make([]logRow, len(list))
	for i, l := range list {
		var err error
		if out[i], err = decodeLog(l); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// validator returns the answer validation of this question: the IDs of the
// conversation, and the evidence of the messages that went to the model.
func (r *runner) validator() (*validator, error) {
	contents := make([]string, len(r.evidenceMessages))
	for i, m := range r.evidenceMessages {
		contents[i] = m.Content
	}
	return newValidator(contents, r.ix.known, r.red.r)
}

// newValidator reads the values and the names of the evidence in the JSON
// contents of the messages. The answer can quote the names.
func newValidator(contents []string, ids map[string]bool, red *redact.Redactor) (*validator, error) {
	v := &validator{ids: ids, numbers: newNumberSet(), red: red}
	seen := map[string]bool{}
	for _, content := range contents {
		tree, err := decodeTree([]byte(content))
		if err != nil {
			return nil, fmt.Errorf("read the evidence: %w", err)
		}
		v.numbers.addJSON(tree, "")
		walkStrings(tree, "", func(field, s string) string {
			if nameFields[field] && !seen[s] && len(s) >= 3 && strings.ContainsFunc(s, unicode.IsDigit) {
				seen[s] = true
				v.quotes = append(v.quotes, s)
			}
			return s
		})
	}
	return v, nil
}

// finish stores the AI log row of a question and returns its result.
func (r *runner) finish(ctx context.Context, status AnswerStatus, answer *Answer) (outcome, error) {
	items := make([]Evidence, len(r.ix.items))
	for i, e := range r.ix.items {
		redacted, err := r.red.value(ctx, map[string]string{"label": e.Label, "value": e.Value})
		if err != nil {
			return outcome{}, err
		}
		m := redacted.(map[string]any)
		items[i] = Evidence{ID: e.ID, Label: m["label"].(string), Value: m["value"].(string), QueryRef: e.QueryRef, FindingKey: e.FindingKey}
	}
	l := storage.AILog{
		ID: storage.NewID(), ConversationID: r.q.conversationID, Source: string(r.q.source), Turn: r.q.turn, At: r.s.now(), Question: r.q.text,
		Status: string(status), PromptVersion: PromptVersion, DurationMS: time.Since(r.started).Milliseconds(), Endpoint: r.st.Endpoint,
	}
	var err error
	if l.Requests, err = json.Marshal(nonNilRaw(r.requests)); err != nil {
		return outcome{}, err
	}
	if l.Responses, err = json.Marshal(nonNilRaw(r.responses)); err != nil {
		return outcome{}, err
	}
	if l.Evidence, err = json.Marshal(items); err != nil {
		return outcome{}, err
	}
	r.val.Periods = r.env.periods
	if l.Validation, err = json.Marshal(r.val); err != nil {
		return outcome{}, err
	}
	if answer != nil {
		if l.Answer, err = json.Marshal(answer); err != nil {
			return outcome{}, err
		}
	}
	if err := r.s.store.AddAILog(ctx, l); err != nil {
		return outcome{}, err
	}
	titles, err := r.s.findingTitles(ctx)
	if err != nil {
		return outcome{}, err
	}
	return outcome{result: resultOf(logRow{log: l, val: r.val, answer: answer, evidence: items}, r.mode, r.red, titles), log: l}, nil
}

func nonNilRaw(list []json.RawMessage) []json.RawMessage {
	if list == nil {
		return []json.RawMessage{}
	}
	return list
}

// findingTitles returns the title of each finding by its key.
func (s *Service) findingTitles(ctx context.Context) (map[string]string, error) {
	list, err := s.store.Findings(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(list))
	for _, f := range list {
		out[f.Key] = f.Title
	}
	return out, nil
}

// resultOf is the result of a question for the user, with the real names. A finding shows its title from titles,
// the same as on the Findings screen. A stand-in name changes back to a resource ID, but a title can name the resource
// by its name. The evidence items of a finding start with its title, so they get it too.
func resultOf(row logRow, mode AssistantMode, red *redaction, titles map[string]string) AnswerResult {
	l, val := row.log, row.val
	out := AnswerResult{
		LogID: l.ID, ConversationID: l.ConversationID, Turn: l.Turn, At: l.At, Question: l.Question, SentQuestion: val.SentQuestion,
		Mode: mode, QuestionType: val.QuestionType, Status: AnswerStatus(l.Status), LeftOut: val.LeftOut,
		Evidence: make([]Evidence, len(row.evidence)), Periods: val.Periods, Error: val.Error, Fix: val.Fix,
	}
	if out.Periods == nil {
		out.Periods = []DataPeriod{}
	}
	shownTitles := map[string]string{}
	for _, e := range row.evidence {
		if title, ok := titles[e.FindingKey]; ok && e.FindingKey != "" {
			shownTitles[e.Label] = title
		}
	}
	if row.answer != nil {
		// The model can copy the title that it got. The answer then shows the real title, the same as the evidence.
		sent := slices.SortedFunc(maps.Keys(shownTitles), func(a, b string) int { return len(b) - len(a) })
		pairs := make([]string, 0, 2*len(sent))
		for _, t := range sent {
			pairs = append(pairs, t, shownTitles[t])
		}
		withTitles := strings.NewReplacer(pairs...)
		shown := reverseAnswer(*row.answer, func(s string) string { return red.reverse(withTitles.Replace(s)) })
		out.Answer = &shown
	}
	for i, e := range row.evidence {
		label := red.reverse(e.Label)
		for sent, title := range shownTitles {
			if e.Label == sent {
				label = title
			} else if rest, ok := strings.CutPrefix(e.Label, sent+": "); ok {
				label = title + ": " + red.reverse(rest)
			}
		}
		out.Evidence[i] = Evidence{ID: e.ID, Label: label, Value: red.reverse(e.Value), QueryRef: e.QueryRef, FindingKey: e.FindingKey}
	}
	return out
}
