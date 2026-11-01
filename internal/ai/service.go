package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Service is the AI assistant of one workspace.
type Service struct {
	store    *storage.Store
	engine   *analytics.Engine
	findings *findings.Service
	secrets  *secrets.Store
	queue    *jobs.Queue
	// transport replaces the HTTP transport to the AI provider in tests. It is nil otherwise.
	transport http.RoundTripper
	now       func() time.Time

	mu sync.Mutex
	// running maps each conversation with a question to the job of the question. An empty job ID means that the job starts now.
	running map[string]string
}

// New returns the AI assistant of a workspace.
func New(store *storage.Store, engine *analytics.Engine, f *findings.Service, queue *jobs.Queue) *Service {
	return &Service{
		store: store, engine: engine, findings: f, secrets: secrets.New(store.Dir()), queue: queue,
		now: func() time.Time { return time.Now().UTC() }, running: map[string]string{},
	}
}

// Status tells whether the assistant is ready and where questions go.
func (s *Service) Status(ctx context.Context) (AssistantStatus, error) {
	st, err := s.load(ctx)
	if err != nil {
		return AssistantStatus{}, err
	}
	key, err := s.keyState()
	if err != nil {
		return AssistantStatus{}, err
	}
	needed, err := s.consentNeeded(ctx, st.AssistantSettings)
	if err != nil {
		return AssistantStatus{}, err
	}
	out := AssistantStatus{
		Ready: st.ready(), Enabled: st.Enabled, Local: isLocal(hostname(st.Endpoint)), EndpointHost: endpointHost(st.Endpoint),
		Model: st.Model, Mode: st.mode(), APIKeyStore: key.store, APIKeyNote: key.note, ConsentNeeded: needed,
	}
	if st.Test != nil {
		out.TestedAt = &st.Test.TestedAt
	}
	// A key for another host blocks the test too, so its reason comes first.
	if out.Reason, out.Fix = keyMismatch(st, key.store); out.Reason != "" {
		out.Ready, out.APIKeyOtherHost = false, true
	} else if !out.Ready {
		out.Reason, out.Fix = notReadyReason(st)
	}
	return out, nil
}

// keyInfo is the state of the API key, never the key itself.
type keyInfo struct {
	set   bool
	store secrets.KeyStore
	note  string
}

func (s *Service) keyState() (keyInfo, error) {
	key, store, err := s.secrets.Get(secrets.AIKey)
	if err != nil {
		return keyInfo{}, err
	}
	note, err := s.secrets.Note(secrets.AIKey)
	return keyInfo{set: key != "", store: store, note: note}, err
}

// otherHost reports whether the stored API key is for another endpoint: another scheme, host, port, or path.
func otherHost(st stored, store secrets.KeyStore) bool {
	reason, _ := keyMismatch(st, store)
	return reason != ""
}

// apiKey returns the API key for the endpoint of the settings. A stored key
// goes only to the host that the user stored it for (section 10.1).
func (s *Service) apiKey(st stored) (string, error) {
	key, store, err := s.secrets.Get(secrets.AIKey)
	if err != nil {
		return "", err
	}
	if reason, fix := keyMismatch(st, store); reason != "" {
		return "", notReady(reason, fix)
	}
	return key, nil
}

func hostname(endpoint string) string {
	u, err := parseEndpoint(endpoint)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// Settings returns the AI settings, the test result, and the state of the API key. It never returns the key.
func (s *Service) Settings(ctx context.Context) (AssistantSettingsResponse, error) {
	st, err := s.load(ctx)
	if err != nil {
		return AssistantSettingsResponse{}, err
	}
	key, err := s.keyState()
	if err != nil {
		return AssistantSettingsResponse{}, err
	}
	return AssistantSettingsResponse{AssistantSettings: st.AssistantSettings, Test: st.Test, APIKeySet: key.set, APIKeyStore: key.store, APIKeyNote: key.note,
		APIKeyOtherHost: otherHost(st, key.store)}, nil
}

// UpdateSettings replaces the AI settings. A change to the endpoint or the
// model clears the test result. The assistant can change from off to on only
// after a passed test.
func (s *Service) UpdateSettings(ctx context.Context, in AssistantSettings) (AssistantSettingsResponse, error) {
	in = normalize(in)
	if err := validate(in); err != nil {
		return AssistantSettingsResponse{}, err
	}
	old, err := s.load(ctx)
	if err != nil {
		return AssistantSettingsResponse{}, err
	}
	next := stored{AssistantSettings: in, Test: old.Test, KeyEndpoint: old.KeyEndpoint}
	if in.Endpoint != old.Endpoint || in.Model != old.Model {
		next.Test = nil
	}
	if in.Enabled && !old.Enabled && !next.mode().ready() {
		return AssistantSettingsResponse{}, domain.Errorf(domain.KindConflict, "Open Settings and press Save and test model first.",
			"You can enable the assistant only after the model test passes.")
	}
	if err := s.save(ctx, next); err != nil {
		return AssistantSettingsResponse{}, err
	}
	return s.Settings(ctx)
}

// maxKeyBytes is the largest API key that the tool stores.
const maxKeyBytes = 4096

// SetKey stores the API key for the endpoint, and clears the test result.
func (s *Service) SetKey(ctx context.Context, key string) (AssistantSettingsResponse, error) {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > maxKeyBytes {
		return AssistantSettingsResponse{}, invalid("Give the API key of the AI provider.", "The API key is empty or longer than 4096 bytes.")
	}
	st, err := s.load(ctx)
	if err != nil {
		return AssistantSettingsResponse{}, err
	}
	if _, err := s.secrets.Set(secrets.AIKey, key); err != nil {
		return AssistantSettingsResponse{}, err
	}
	return s.clearTest(ctx, st.Endpoint)
}

// DeleteKey removes the API key and clears the test result.
func (s *Service) DeleteKey(ctx context.Context) (AssistantSettingsResponse, error) {
	if err := s.secrets.Delete(secrets.AIKey); err != nil {
		return AssistantSettingsResponse{}, err
	}
	return s.clearTest(ctx, "")
}

// clearTest clears the test result after a change of the key, and records the endpoint of the key.
func (s *Service) clearTest(ctx context.Context, keyEndpoint string) (AssistantSettingsResponse, error) {
	st, err := s.load(ctx)
	if err != nil {
		return AssistantSettingsResponse{}, err
	}
	st.Test, st.KeyEndpoint = nil, keyEndpoint
	if err := s.save(ctx, st); err != nil {
		return AssistantSettingsResponse{}, err
	}
	return s.Settings(ctx)
}

// ready returns the settings when the assistant can answer questions.
func (s *Service) ready(ctx context.Context) (stored, error) {
	st, err := s.load(ctx)
	if err != nil {
		return stored{}, err
	}
	if !st.ready() {
		return stored{}, errNotReady(st)
	}
	if _, err := s.apiKey(st); err != nil {
		return stored{}, err
	}
	return st, nil
}

// Preview shows what a question sends. It sends nothing and stores nothing, also no pseudonyms.
func (s *Service) Preview(ctx context.Context, req QuestionPreviewRequest) (QuestionPreview, error) {
	st, err := s.ready(ctx)
	if err != nil {
		return QuestionPreview{}, err
	}
	needed, err := s.consentNeeded(ctx, st.AssistantSettings)
	if err != nil {
		return QuestionPreview{}, err
	}
	cov, err := s.engine.Coverage(ctx)
	if err != nil {
		return QuestionPreview{}, err
	}
	if cov.Empty {
		return QuestionPreview{}, errNoData
	}
	red, err := newRedaction(ctx, s.store, st.AssistantSettings, false)
	if err != nil {
		return QuestionPreview{}, err
	}
	sent, err := red.question(ctx, req.Question)
	if err != nil {
		return QuestionPreview{}, err
	}
	out := QuestionPreview{
		EndpointHost: endpointHost(st.Endpoint), Local: isLocal(hostname(st.Endpoint)), ConsentNeeded: needed, Mode: st.mode(),
		Question: sent, Sends: []string{"The question"}, NotSent: notSent(st.AssistantSettings), Tools: []ToolInfo{},
	}
	if st.mode() == ModeTool {
		for _, t := range tools {
			out.Tools = append(out.Tools, ToolInfo{Name: t.name, Label: t.label, Sends: t.sends})
		}
		out.Sends = append(out.Sends, "The data that the model asks for, at most 6 times")
		return out, nil
	}
	env := &toolEnv{engine: s.engine, findings: s.findings, set: st.AssistantSettings, red: red, ev: newEvidenceIndex(nil)}
	evidence, qtype, fixed, err := s.guidedEvidence(ctx, env, sent, req.FindingKey, nil, cov)
	if err != nil {
		return QuestionPreview{}, err
	}
	out.QuestionType = qtype
	if fixed != "" {
		out.FixedAnswer, out.Sends = fixed, []string{}
		return out, nil
	}
	results := evidence["results"].([]guidedResult)
	for _, r := range results {
		out.Sends = append(out.Sends, describe(r))
	}
	redacted, err := red.value(ctx, evidence)
	if err != nil {
		return QuestionPreview{}, err
	}
	b, err := json.MarshalIndent(redacted, "", "  ")
	if err != nil {
		return QuestionPreview{}, err
	}
	out.Evidence = string(b)
	return out, nil
}

// notSent lists what a question never sends, for the consent sheet.
func notSent(set AssistantSettings) []string {
	out := []string{"Billing rows", "Internal record numbers and file names"}
	if !set.ShareAccountIDs {
		out = append(out, "Account IDs (shown as account-1, account-2, and so on)")
	}
	if !set.ShareResourceIDs {
		out = append(out, "Resource IDs and names (shown as resource-1, resource-2, and so on)")
	}
	tags := "Tags"
	if len(set.TagKeys) > 0 {
		tags = "Tags other than " + strings.Join(set.TagKeys, ", ")
	}
	return append(out, tags)
}

// describe says in one line what one tool result of a guided question sends.
func describe(r guidedResult) string {
	t, _ := findTool(r.Tool)
	if r.Error != "" {
		return "A note from the tool: " + strings.ToLower(t.label[:1]) + t.label[1:]
	}
	m, _ := r.Result.(map[string]any)
	count := func(name string) int {
		if list, ok := m[name].([]map[string]any); ok {
			if total, ok := m["rows_total"].(int); ok {
				return min(total, len(list))
			}
			return len(list)
		}
		return 0
	}
	switch r.Tool {
	case "get_summary":
		return "Cost totals for each currency (" + plural(count("rows"), "row") + ")"
	case "get_breakdown":
		return fmt.Sprintf("Totals, not single records, by %s (%s)", dimensionText(fmt.Sprint(m["dimension"])), plural(count("rows"), "row"))
	case "compare_periods":
		return "Totals, not single records, for 2 periods (" + plural(count("totals")+count("rows"), "row") + ")"
	case "get_top_contributors":
		return "The largest changes between 2 periods (" + plural(count("contributors"), "row") + ")"
	case "list_findings":
		return plural(count("findings"), "finding") + " with the title, the impact, and the scope"
	}
	return t.label
}

// plural is a count with its noun, for example "1 row" or "14 rows".
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// dimensionText is a dimension in plain words, for example "billing account" or "tag env".
func dimensionText(d string) string {
	return strings.ReplaceAll(strings.Replace(d, "tag:", "tag ", 1), "_", " ")
}

// CreateConversation starts a new conversation with the current endpoint, model, mode, and privacy settings.
func (s *Service) CreateConversation(ctx context.Context) (Conversation, error) {
	st, err := s.ready(ctx)
	if err != nil {
		return Conversation{}, err
	}
	c := storage.Conversation{ID: storage.NewID(), CreatedAt: s.now(), Endpoint: st.Endpoint, Model: st.Model, Mode: string(st.mode()), Privacy: st.privacy()}
	if err := s.store.CreateConversation(ctx, c); err != nil {
		return Conversation{}, err
	}
	return Conversation{ConversationSummary: s.summary(ctx, c), Turns: []AnswerResult{}}, nil
}

// ended reports whether a conversation ended: a change to the endpoint, the
// model, the mode, or the privacy settings ends it (section 5.8.5).
func ended(c storage.Conversation, st stored) bool {
	return c.EndedAt != nil || c.Endpoint != st.Endpoint || c.Model != st.Model || c.Mode != string(st.mode()) || c.Privacy != st.privacy()
}

var errEnded = domain.Errorf(domain.KindConflict, "Start a new conversation.",
	"This conversation ended, because the endpoint, the model, the mode, or the privacy settings changed.")

func (s *Service) summary(ctx context.Context, c storage.Conversation) ConversationSummary {
	return ConversationSummary{
		ID: c.ID, CreatedAt: c.CreatedAt, EndpointHost: endpointHost(c.Endpoint), Model: c.Model, Mode: AssistantMode(c.Mode),
		EndedAt: c.EndedAt, QuestionCount: c.QuestionCount, QuestionLimit: questionLimit, RunningJobID: s.runningJob(ctx, c.ID),
	}
}

// runningJob returns the job of the question that runs in a conversation, or "".
func (s *Service) runningJob(ctx context.Context, conversationID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id := s.running[conversationID]; id != "" && s.busyLocked(ctx, conversationID) {
		return id
	}
	return ""
}

// busyLocked reports whether a question runs in a conversation. The caller holds s.mu.
// An empty job ID is a question that a request submits now. A cancelled job
// that never started leaves its entry, so the status of the job decides.
func (s *Service) busyLocked(ctx context.Context, conversationID string) bool {
	id, ok := s.running[conversationID]
	if !ok {
		return false
	}
	if id == "" {
		return true
	}
	j, err := s.queue.Get(ctx, id)
	return err == nil && !j.Status.Done()
}

// Conversations lists the conversations, newest first.
func (s *Service) Conversations(ctx context.Context) (ConversationList, error) {
	list, err := s.store.Conversations(ctx)
	if err != nil {
		return ConversationList{}, err
	}
	out := ConversationList{Conversations: make([]ConversationSummary, len(list))}
	for i, c := range list {
		out.Conversations[i] = s.summary(ctx, c)
	}
	return out, nil
}

// Conversation returns a conversation with its questions and answers, with the real names.
func (s *Service) Conversation(ctx context.Context, id string) (Conversation, error) {
	c, err := s.conversation(ctx, id)
	if err != nil {
		return Conversation{}, err
	}
	rows, err := s.store.ConversationLog(ctx, id)
	if err != nil {
		return Conversation{}, err
	}
	decoded, err := decodeLogs(rows)
	if err != nil {
		return Conversation{}, err
	}
	red, err := s.reverser(ctx)
	if err != nil {
		return Conversation{}, err
	}
	titles, err := s.findingTitles(ctx)
	if err != nil {
		return Conversation{}, err
	}
	out := Conversation{ConversationSummary: s.summary(ctx, c), Turns: make([]AnswerResult, len(decoded))}
	for i, row := range decoded {
		out.Turns[i] = resultOf(row, AssistantMode(c.Mode), red, titles)
	}
	return out, nil
}

var errNoConversation = domain.Errorf(domain.KindNotFound, "Start a new conversation.", "This conversation does not exist. Maybe someone deleted the AI log.")

func (s *Service) conversation(ctx context.Context, id string) (storage.Conversation, error) {
	c, err := s.store.GetConversation(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return storage.Conversation{}, errNoConversation
	}
	return c, err
}

// reverser changes stand-in names back to real values with the whole pseudonym map.
func (s *Service) reverser(ctx context.Context) (*redaction, error) {
	r := redact.New(storage.Identifiers{})
	if err := r.Assign(ctx, s.store, false); err != nil {
		return nil, err
	}
	return &redaction{r: r, store: s.store}, nil
}

// Ask checks a question and starts its ai_answer job (section 5.8.5).
func (s *Service) Ask(ctx context.Context, conversationID string, req AskRequest) (storage.Job, error) {
	st, err := s.ready(ctx)
	if err != nil {
		return storage.Job{}, err
	}
	c, err := s.conversation(ctx, conversationID)
	if err != nil {
		return storage.Job{}, err
	}
	if ended(c, st) {
		return storage.Job{}, errEnded
	}
	if c.QuestionCount >= questionLimit {
		return storage.Job{}, domain.Errorf(domain.KindConflict, "Start a new conversation.", "This conversation has %d questions, the most that one conversation can have.", questionLimit)
	}
	if strings.TrimSpace(req.Question) == "" {
		return storage.Job{}, invalid("Write a question.", "The question is empty.")
	}
	has, err := s.engine.HasData(ctx)
	if err != nil {
		return storage.Job{}, err
	}
	if !has {
		return storage.Job{}, errNoData
	}
	if req.FindingKey != "" {
		if _, err := s.findings.Get(ctx, req.FindingKey); err != nil {
			return storage.Job{}, err
		}
	}
	if err := s.checkConsent(ctx, st.AssistantSettings, req.AcceptProvider); err != nil {
		return storage.Job{}, err
	}
	if err := s.claim(ctx, conversationID); err != nil {
		return storage.Job{}, err
	}
	q := question{text: req.Question, findingKey: req.FindingKey, conversationID: conversationID, turn: c.QuestionCount + 1, source: LogAsk}
	job, err := s.queue.Submit(ctx, domain.JobAIAnswer, "", func(ctx context.Context, run *jobs.Run) error {
		defer s.release(conversationID)
		return s.runQuestion(ctx, run, q)
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		delete(s.running, conversationID)
		return storage.Job{}, err
	}
	if _, ok := s.running[conversationID]; ok {
		s.running[conversationID] = job.ID
	}
	return job, nil
}

// claim marks a conversation as busy. Only one question at a time runs in a
// conversation. It reads the conversation again under the lock, so that a
// question never starts in a conversation that a delete of the AI log removed.
func (s *Service) claim(ctx context.Context, conversationID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busyLocked(ctx, conversationID) {
		return domain.Errorf(domain.KindConflict, "Wait for the answer, or stop the question.", "A question of this conversation runs now.")
	}
	if _, err := s.conversation(ctx, conversationID); err != nil {
		return err
	}
	s.running[conversationID] = ""
	return nil
}

func (s *Service) release(conversationID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.running, conversationID)
}

// runQuestion is the work of an ai_answer job. It reads the settings again,
// so that a change while the job waited cannot send data to another endpoint.
func (s *Service) runQuestion(ctx context.Context, run *jobs.Run, q question) error {
	ctx, cancel := context.WithTimeout(ctx, questionTimeout)
	defer cancel()
	st, err := s.ready(ctx)
	if err != nil {
		return err
	}
	c, err := s.conversation(ctx, q.conversationID)
	if err != nil {
		return err
	}
	if ended(c, st) {
		return errEnded
	}
	if err := s.checkConsent(ctx, st.AssistantSettings, false); err != nil {
		return err
	}
	if q.history, err = s.store.ConversationLog(ctx, q.conversationID); err != nil {
		return err
	}
	q.turn = len(q.history) + 1
	out, err := s.answer(ctx, st, q, run.Progress)
	if out.log.ID != "" {
		if serr := run.SetResult(out.result); serr != nil {
			return serr
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && err != nil {
		return domain.Errorf(domain.KindUpstream, "Try again, or ask about a shorter period.", "The question took longer than 5 minutes.")
	}
	return err
}

// Log returns the AI log, newest first, with no bodies.
func (s *Service) Log(ctx context.Context, limit int) (LogList, error) {
	rows, count, size, err := s.store.AILogs(ctx, limit)
	if err != nil {
		return LogList{}, err
	}
	out := LogList{Entries: make([]LogSummary, len(rows)), Count: count, SizeBytes: size}
	for i, l := range rows {
		out.Entries[i] = logSummary(l)
	}
	return out, nil
}

func logSummary(l storage.AILog) LogSummary {
	return LogSummary{
		ID: l.ID, ConversationID: l.ConversationID, Source: LogSource(l.Source), Turn: l.Turn, At: l.At, Question: l.Question,
		Status: AnswerStatus(l.Status), PromptVersion: l.PromptVersion, DurationMS: l.DurationMS,
		EndpointHost: endpointHost(l.Endpoint), Local: isLocal(hostname(l.Endpoint)),
	}
}

// LogEntry returns one AI log row with its exact bodies.
func (s *Service) LogEntry(ctx context.Context, id string) (LogEntry, error) {
	l, err := s.store.GetAILog(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return LogEntry{}, domain.Errorf(domain.KindNotFound, "Open the AI log to see the rows that exist.", "This AI log row does not exist.")
	}
	if err != nil {
		return LogEntry{}, err
	}
	row, err := decodeLog(l)
	if err != nil {
		return LogEntry{}, err
	}
	red, err := s.reverser(ctx)
	if err != nil {
		return LogEntry{}, err
	}
	titles, err := s.findingTitles(ctx)
	if err != nil {
		return LogEntry{}, err
	}
	shown := resultOf(row, "", red, titles)
	out := LogEntry{LogSummary: logSummary(l), Answer: row.answer, Evidence: row.evidence, ShownAnswer: shown.Answer, ShownEvidence: shown.Evidence,
		ValidationResult: &row.val}
	if err := errors.Join(json.Unmarshal(l.Requests, &out.Requests), json.Unmarshal(l.Responses, &out.Responses)); err != nil {
		return LogEntry{}, fmt.Errorf("read AI log row %s: %w", id, err)
	}
	return out, nil
}

// DeleteLog deletes the AI log and all conversations. RestoreLog undoes it
// until the next delete or the next server start. With permanent, it deletes
// the rows permanently at once. The pseudonym map stays. The delete holds the
// lock, so that no question starts during the delete.
func (s *Service) DeleteLog(ctx context.Context, permanent bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	busy := domain.Errorf(domain.KindConflict, "Wait for the answer, or stop the question, and then delete the AI log.", "A question runs now.")
	for c := range s.running {
		if s.busyLocked(ctx, c) {
			return busy
		}
	}
	// A job can still save its answer after it released its conversation, so each live ai_answer job counts.
	live, err := s.queue.List(ctx, []domain.JobStatus{domain.JobQueued, domain.JobRunning}, 1000)
	if err != nil {
		return err
	}
	for _, j := range live {
		if j.Kind == domain.JobAIAnswer {
			return busy
		}
	}
	if err := s.store.DeleteAILog(ctx, s.now()); err != nil || !permanent {
		return err
	}
	return s.store.PurgeAILog(ctx)
}

// RestoreLog undoes the latest delete of the AI log.
func (s *Service) RestoreLog(ctx context.Context) (LogList, error) {
	restored, err := s.store.RestoreAILog(ctx)
	if err != nil {
		return LogList{}, err
	}
	if !restored {
		return LogList{}, domain.Errorf(domain.KindConflict, "Nothing to do.", "The AI log has no delete to undo.")
	}
	return s.Log(ctx, 100)
}
