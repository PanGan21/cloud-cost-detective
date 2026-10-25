package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/ai/aitest"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// A change to the privacy settings ends the conversation, so that the history never goes with other settings.
func TestPrivacyChangeEndsTheConversation(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), func(s *AssistantSettings) { s.ShareAccountIDs = true })
	ctx := context.Background()
	c, err := w.ai.CreateConversation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fake.Push(aitest.Text(aitest.Answer("prod-main costs the most.", "E1")))
	w.askIn(t, c.ID, AskRequest{Question: "Which account costs the most?"})
	set, err := w.ai.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	set.ShareAccountIDs = false
	if _, err := w.ai.UpdateSettings(ctx, set.AssistantSettings); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ai.Ask(ctx, c.ID, AskRequest{Question: "And why?"}); err != errEnded {
		t.Fatalf("a question after a privacy change: got %v", err)
	}
	conv, err := w.ai.Conversation(ctx, c.ID)
	if err != nil || conv.EndedAt == nil {
		t.Fatalf("got %+v, %v", conv, err)
	}
}

// The history goes through redaction again, as a second defense.
func TestHistoryIsRedactedAgain(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	red, err := newRedaction(ctx, w.store, DefaultSettings(), true)
	if err != nil {
		t.Fatal(err)
	}
	r := &runner{red: red}
	answer := Answer{Facts: []AnswerFact{{AnswerText: AnswerText{Text: "prod-main grew."}, Evidence: []string{"E1"}}}}
	row := logRow{
		log:      storage.AILog{Status: string(AnswerAnswered)},
		val:      Validation{SentQuestion: "Why did prod-main grow?"},
		answer:   &answer,
		evidence: []Evidence{{ID: "E1", Label: "Net cost of prod-main", Value: "1.00 USD"}},
	}
	msgs, err := r.historyMessages(ctx, []logRow{row}, 100000)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(msgs)
	if strings.Contains(string(b), "prod-main") || !strings.Contains(string(b), "account-") {
		t.Fatalf("the history keeps the real ID: %s", b)
	}
}

// A delete of the AI log also hides the answers in the ai_answer jobs, the restore shows them again, and the purge removes them.
func TestDeleteOfTheLogHidesTheJobAnswers(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	ctx := context.Background()
	fake.Push(aitest.Text(aitest.Answer("Compute costs the most.", "E1")))
	_, job := w.ask(t, AskRequest{Question: "Where does the money go?"})
	answerOf := func() json.RawMessage {
		j, err := w.store.GetJob(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		return j.Result
	}
	if len(answerOf()) == 0 {
		t.Fatal("the job has no answer")
	}
	if err := w.ai.DeleteLog(ctx, false); err != nil {
		t.Fatal(err)
	}
	if len(answerOf()) != 0 {
		t.Fatal("the job shows the answer of a deleted log row")
	}
	if _, err := w.ai.RestoreLog(ctx); err != nil {
		t.Fatal(err)
	}
	if len(answerOf()) == 0 {
		t.Fatal("the restore did not bring the answer back")
	}
	if err := w.ai.DeleteLog(ctx, true); err != nil {
		t.Fatal(err)
	}
	var text string
	if err := w.store.DB().QueryRowContext(ctx, "SELECT COALESCE(CAST(result AS VARCHAR), '') FROM job WHERE id = ?", job.ID).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "Compute") || strings.Contains(text, "money") {
		t.Fatalf("the job row keeps the answer after the purge: %s", text)
	}
}

// Numbers that the model typed in its arguments or its tool names never count as evidence.
func TestModelInputIsNotEvidence(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.PassingTest(), nil)
	fake.Push(
		aitest.Calls(
			aitest.ToolCall{Name: "get_coverage", Arguments: `{}`},
			aitest.ToolCall{Name: "get_summary", Arguments: `{"period":{"from":"2026-09-01","to":"2026-09-30"},"note":"999.99 USD"}`},
			aitest.ToolCall{Name: "show_999.99_USD", Arguments: `{}`},
			aitest.ToolCall{Name: "get_finding", Arguments: `{"finding":"888.88 USD"}`},
		),
		aitest.Text(aitest.Answer("It is 999.99 USD and 888.88 USD.", "E1")),
	)
	res, _ := w.ask(t, AskRequest{Question: "What is the total?"})
	if res.Answer == nil || !partMarked(res.Answer.Facts[0].Parts, "999.99") || !partMarked(res.Answer.Facts[0].Parts, "888.88") {
		t.Fatalf("a number of the model counts as evidence: %+v", res.Answer)
	}
	for _, r := range fake.Requests() {
		for _, m := range r.Messages() {
			if m.Role == "tool" && (strings.Contains(m.Content, "999.99") || strings.Contains(m.Content, "888.88")) {
				t.Fatalf("a tool error repeats the input of the model: %s", m.Content)
			}
		}
	}
}

// A stored API key goes only to the host that the user stored it for.
func TestKeyIsBoundToItsHost(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	first := aitest.New(t)
	w.configure(t, first, aitest.GuidedTest(), nil)
	if _, err := w.ai.SetKey(ctx, "sk-first"); err != nil {
		t.Fatal(err)
	}
	other := aitest.New(t)
	set, _ := w.ai.Settings(ctx)
	set.Endpoint = strings.Replace(other.Endpoint(), "127.0.0.1", "localhost", 1)
	if _, err := w.ai.UpdateSettings(ctx, set.AssistantSettings); err != nil {
		t.Fatal(err)
	}
	_, err := w.ai.Test(ctx)
	if e, ok := domain.AsError(err); !ok || !strings.Contains(e.Detail, "The stored API key is for http://127.0.0.1") {
		t.Fatalf("got %v", err)
	}
	if len(other.Requests()) != 0 {
		t.Fatal("the key went to another host")
	}
	st, err := w.ai.Status(ctx)
	if err != nil || st.Ready || !st.APIKeyOtherHost || !strings.Contains(st.Reason, "The stored API key is for") {
		t.Fatalf("got %+v, %v", st, err)
	}
	if got, err := w.ai.Settings(ctx); err != nil || !got.APIKeyOtherHost {
		t.Fatalf("got %+v, %v", got, err)
	}
	// A new key for the new host works.
	if _, err := w.ai.SetKey(ctx, "sk-other"); err != nil {
		t.Fatal(err)
	}
	other.Push(aitest.GuidedTest()...)
	if _, err := w.ai.Test(ctx); err != nil {
		t.Fatal(err)
	}
	if h := other.Requests()[0].Header.Get("Authorization"); h != "Bearer sk-other" {
		t.Fatalf("got %q", h)
	}
	if st, _ := w.ai.Status(ctx); st.APIKeyOtherHost {
		t.Fatal("a key for this host is marked as for another host")
	}
	// A change of the path alone also blocks the key.
	set.Endpoint = strings.TrimSuffix(set.Endpoint, "/v1") + "/tenant-b/v1"
	if _, err := w.ai.UpdateSettings(ctx, set.AssistantSettings); err != nil {
		t.Fatal(err)
	}
	if st, _ := w.ai.Status(ctx); !st.APIKeyOtherHost {
		t.Fatal("a key for another path is sent")
	}
	t.Setenv("CCD_SECRET_AI_API_KEY", "from-env")
	set.Endpoint = first.Endpoint()
	if _, err := w.ai.UpdateSettings(ctx, set.AssistantSettings); err != nil {
		t.Fatal(err)
	}
	if got, _ := w.ai.Settings(ctx); got.APIKeyOtherHost {
		t.Fatal("a key from the environment is marked as for another host")
	}
}

// Redaction removes control characters before it replaces, so a control character cannot hide an ID.
func TestControlCharacterCannotHideAnID(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	red, err := newRedaction(ctx, w.store, DefaultSettings(), false)
	if err != nil {
		t.Fatal(err)
	}
	out, err := red.value(ctx, map[string]string{"key": "prod\x00-main"})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(out); strings.Contains(string(b), "prod-main") {
		t.Fatalf("got %s", b)
	}
}

func TestEvidenceOfUnsharedTagsIsHidden(t *testing.T) {
	env := &toolEnv{set: DefaultSettings()}
	ref := func(dim string) *domain.QueryRef {
		r, err := domain.NewQueryRef(domain.QueryCompare, map[string]any{"dimension": dim})
		if err != nil {
			t.Fatal(err)
		}
		return &r
	}
	if !env.unsharedTag(ref("tag:cost_center")) || env.unsharedTag(ref("tag:env")) || env.unsharedTag(ref("service")) || env.unsharedTag(nil) {
		t.Fatal("the check of the tag keys is wrong")
	}
	all, err := domain.NewQueryRef(domain.QueryContributors, map[string]any{"limit": 1})
	if err != nil {
		t.Fatal(err)
	}
	if !env.unsharedTag(&all) {
		t.Fatal("a contributors query over all dimensions is shown")
	}
}

// A question that the user stops after a request went to the AI provider leaves a log row with the status cancelled.
func TestStoppedQuestionIsLogged(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	ctx := context.Background()
	c, err := w.ai.CreateConversation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fake.Push(aitest.Slow(5*time.Second, aitest.Text("late")))
	before := len(fake.Requests())
	j, err := w.ai.Ask(ctx, c.ID, AskRequest{Question: "Where does the money go?"})
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); len(fake.Requests()) == before; {
		if time.Now().After(deadline) {
			t.Fatal("the question sent no request")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := w.queue.Cancel(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.queue.Wait(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	log, err := w.ai.Log(ctx, 10)
	if err != nil || log.Count != 1 || log.Entries[0].Status != AnswerCancelled {
		t.Fatalf("got %+v, %v", log, err)
	}
}

// A question to a conversation that a delete of the AI log removed does not start.
func TestNoQuestionInADeletedConversation(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	ctx := context.Background()
	c, err := w.ai.CreateConversation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.ai.DeleteLog(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := w.ai.claim(ctx, c.ID); !isKind(err, domain.KindNotFound) {
		t.Fatalf("got %v", err)
	}
}

// The preview shows exactly the evidence that the question sends.
func TestPreviewEqualsTheSentEvidence(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	ctx := context.Background()
	q := "Why did spending increase in prod-main by resource?"
	preview, err := w.ai.Preview(ctx, QuestionPreviewRequest{Question: q})
	if err != nil {
		t.Fatal(err)
	}
	fake.Push(aitest.Text(aitest.Answer("See E1.", "E1")))
	w.ask(t, AskRequest{Question: q})
	reqs := fake.Requests()
	sent := aitest.Evidence(reqs[len(reqs)-1].Body)["evidence"]
	var shown any
	if err := json.Unmarshal([]byte(preview.Evidence), &shown); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(shown, sent) {
		t.Fatalf("the preview differs from the sent evidence:\npreview %v\nsent    %v", shown, sent)
	}
}

// A real ID with an escape sequence never reaches the answer, and a format character cannot hide an ID in the question.
func TestEscapeInAnIDAndHiddenCharacters(t *testing.T) {
	w := newWorkspace(t)
	csv := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n"
	for day := 1; day <= 30; day++ {
		csv += fmt.Sprintf("2026-09-%02d,10,USD,Compute,Sample Cloud,\"acct\x1b[31m-1\"\n", day)
	}
	importCSV(t, w, "billing.csv", csv)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	fake.Push(aitest.Text(aitest.Answer("account-1 costs the most.", "E1")))
	res, _ := w.ask(t, AskRequest{Question: "Which account costs the most?"})
	// The query references keep the exact value, so that they select the records.
	for _, e := range res.Evidence {
		if strings.ContainsAny(e.Label+e.Value, "\x1b") {
			t.Fatalf("an evidence label has an escape character: %q", e.Label)
		}
	}
	if b, _ := json.Marshal(res.Answer); strings.Contains(string(b), `\u001b`) || !strings.Contains(string(b), "acct[31m-1 costs") {
		t.Fatalf("got answer %s", b)
	}
	if strings.Contains(allRequests(fake), "acct") {
		t.Fatal("a request has the real account ID")
	}
	ctx := context.Background()
	red, err := newRedaction(ctx, w.store, DefaultSettings(), false)
	if err != nil {
		t.Fatal(err)
	}
	q, err := red.question(ctx, "Why did acct\x1b[31m​-1 grow?")
	if err != nil || strings.Contains(q, "acct") {
		t.Fatalf("got %q, %v", q, err)
	}
}

// A delete of the AI log waits for each live ai_answer job, also one that released its conversation.
func TestDeleteWaitsForLiveAnswerJobs(t *testing.T) {
	w := newWorkspace(t)
	ctx := context.Background()
	release := make(chan struct{})
	j, err := w.queue.Submit(ctx, domain.JobAIAnswer, "", func(context.Context, *jobs.Run) error {
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.ai.DeleteLog(ctx, true); !isKind(err, domain.KindConflict) {
		t.Fatalf("got %v", err)
	}
	close(release)
	if _, err := w.queue.Wait(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.ai.DeleteLog(ctx, true); err != nil {
		t.Fatal(err)
	}
}
