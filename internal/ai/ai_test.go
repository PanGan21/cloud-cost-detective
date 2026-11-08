package ai

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/ai/aitest"
	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection/rules"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/sample"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func TestMain(m *testing.M) {
	// The tests never touch the keychain of the computer.
	if err := os.Setenv(secrets.StoreEnvVar, "file"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

type workspace struct {
	store    *storage.Store
	ingest   *ingest.Ingester
	engine   *analytics.Engine
	findings *findings.Service
	queue    *jobs.Queue
	ai       *Service
}

type noReporter struct{}

func (noReporter) Progress(int, string) {}
func (noReporter) SetImport(string)     {}

func newWorkspace(t *testing.T) *workspace {
	t.Helper()
	store, err := storage.OpenWorkspace(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	queue := jobs.New(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() {
		queue.Close()
		_ = store.Close()
	})
	engine := analytics.New(store.DB())
	f := findings.New(store, engine, rules.All(), "test")
	return &workspace{store: store, ingest: ingest.New(store), engine: engine, findings: f, queue: queue, ai: New(store, engine, f, queue)}
}

// sampleWorkspace returns a workspace with the sample data and its findings.
func sampleWorkspace(t *testing.T) *workspace {
	t.Helper()
	w := newWorkspace(t)
	ctx := context.Background()
	if err := sample.Import(ctx, w.ingest, w.store, noReporter{}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.findings.Analyze(ctx, "", func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	return w
}

// configure sets the endpoint of the assistant to the fake and runs the capability
// test with the script of test. It enables the assistant when the test passed.
func (w *workspace) configure(t *testing.T, fake *aitest.Server, test []aitest.Step, change func(*AssistantSettings)) ModelTest {
	t.Helper()
	ctx := context.Background()
	set := DefaultSettings()
	set.Endpoint, set.Model = fake.Endpoint(), "fake-model"
	if change != nil {
		change(&set)
	}
	if _, err := w.ai.UpdateSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	fake.Push(test...)
	result, err := w.ai.Test(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if result.Mode.ready() {
		set.Enabled = true
		if _, err := w.ai.UpdateSettings(ctx, set); err != nil {
			t.Fatal(err)
		}
	}
	return result
}

// ask asks a question in a new conversation and waits for the answer.
func (w *workspace) ask(t *testing.T, req AskRequest) (AnswerResult, storage.Job) {
	t.Helper()
	ctx := context.Background()
	c, err := w.ai.CreateConversation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return w.askIn(t, c.ID, req)
}

func (w *workspace) askIn(t *testing.T, conversationID string, req AskRequest) (AnswerResult, storage.Job) {
	t.Helper()
	ctx := context.Background()
	j, err := w.ai.Ask(ctx, conversationID, req)
	if err != nil {
		t.Fatal(err)
	}
	done, err := w.queue.Wait(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	var out AnswerResult
	if len(done.Result) > 0 {
		if err := json.Unmarshal(done.Result, &out); err != nil {
			t.Fatal(err)
		}
	}
	return out, done
}

func isKind(err error, kind domain.ErrorKind) bool {
	e, ok := domain.AsError(err)
	return ok && e.Kind == kind
}

func TestCapabilityTestSetsTheMode(t *testing.T) {
	cases := []struct {
		name   string
		script []aitest.Step
		mode   AssistantMode
		method JSONMethod
		reason string
	}{
		{"tool calls and JSON", aitest.PassingTest(), ModeTool, JSONResponseFormat, ""},
		{"only JSON", aitest.GuidedTest(), ModeGuided, JSONResponseFormat, ""},
		{"code fence", []aitest.Step{aitest.Text("```json\n" + aitest.Answer("It is 12.50 USD.", "E1") + "\n```"), aitest.Text("no")}, ModeGuided, JSONResponseFormat, ""},
		{"no JSON", []aitest.Step{aitest.Text("The value is 12.50 USD.")}, ModeNotAvailable, "", "required format"},
		{"wrong value", []aitest.Step{aitest.Text(aitest.Answer("It is 13.00 USD.", "E1"))}, ModeNotAvailable, "", "12.50"},
		{"response_format refused", append([]aitest.Step{aitest.Status(400)}, aitest.GuidedTest()...), ModeGuided, JSONPrompt, ""},
		{"key refused", []aitest.Step{aitest.Status(401)}, ModeNotAvailable, "", "needs an API key (401)"},
		{"server error", []aitest.Step{aitest.Status(500)}, ModeNotAvailable, "", "The AI provider had an error (500)."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorkspace(t)
			fake := aitest.New(t)
			got := w.configure(t, fake, c.script, nil)
			if got.Mode != c.mode || got.JSONMethod != c.method {
				t.Fatalf("got mode %s and method %q, want %s and %q: %+v", got.Mode, got.JSONMethod, c.mode, c.method, got)
			}
			if c.reason != "" && !strings.Contains(got.JSONTest.Reason, c.reason) {
				t.Fatalf("reason %q does not contain %q", got.JSONTest.Reason, c.reason)
			}
			if c.name == "key refused" && got.JSONTest.Fix != "Add the API key of this AI provider." {
				t.Fatalf("got fix %q", got.JSONTest.Fix)
			}
			if c.mode == ModeGuided && !strings.HasPrefix(got.ToolTest.Fix, "Guided mode works without tool calls, so you need to do nothing.") {
				t.Fatalf("a guided model: got tool test fix %q", got.ToolTest.Fix)
			}
			if fake.Left() != 0 {
				t.Fatalf("%d steps of the script were not used", fake.Left())
			}
			for _, r := range fake.Requests() {
				var body map[string]any
				if err := json.Unmarshal(r.Body, &body); err != nil {
					t.Fatal(err)
				}
				if body["temperature"] != float64(0) {
					t.Fatalf("temperature is %v, want 0", body["temperature"])
				}
			}
			st, err := w.ai.Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if st.Mode != c.mode || st.Ready != c.mode.ready() {
				t.Fatalf("status %+v", st)
			}
		})
	}
}

func TestSettingsRules(t *testing.T) {
	w := newWorkspace(t)
	ctx := context.Background()
	set := DefaultSettings()
	set.Endpoint = "http://api.example.com/v1"
	if _, err := w.ai.UpdateSettings(ctx, set); !isKind(err, domain.KindInvalid) || !strings.Contains(err.(*domain.Error).Fix, "SSH tunnel") {
		t.Fatalf("http for a hosted endpoint: got %v", err)
	}
	set.Endpoint = "https://user:secret@api.example.com/v1"
	if _, err := w.ai.UpdateSettings(ctx, set); !isKind(err, domain.KindInvalid) {
		t.Fatalf("a password in the endpoint: got %v", err)
	}
	set.Endpoint, set.Enabled = "http://localhost:11434/v1/", true
	if _, err := w.ai.UpdateSettings(ctx, set); !isKind(err, domain.KindConflict) {
		t.Fatalf("turn on before a test: got %v", err)
	}
	fake := aitest.New(t)
	w.configure(t, fake, aitest.PassingTest(), nil)
	got, err := w.ai.Settings(ctx)
	if err != nil || got.Test == nil || !got.Enabled {
		t.Fatalf("got %+v, %v", got, err)
	}
	// A new key clears the test result. The key is never returned.
	got, err = w.ai.SetKey(ctx, "sk-test-123")
	if err != nil || got.Test != nil || !got.APIKeySet || got.APIKeyStore != secrets.StoreFile {
		t.Fatalf("got %+v, %v", got, err)
	}
	if b, _ := json.Marshal(got); strings.Contains(string(b), "sk-test-123") {
		t.Fatal("the settings answer has the key")
	}
	info, err := os.Stat(w.store.Dir() + "/" + secrets.FileName)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("secrets.yaml: %v, %v", info, err)
	}
	st, err := w.ai.Status(ctx)
	if err != nil || st.Ready || st.Mode != ModeNotTested || st.Fix == "" {
		t.Fatalf("status after a new key: %+v, %v", st, err)
	}
	// The key goes in the Authorization header.
	fake.Push(aitest.PassingTest()...)
	if _, err := w.ai.Test(ctx); err != nil {
		t.Fatal(err)
	}
	reqs := fake.Requests()
	if h := reqs[len(reqs)-1].Header.Get("Authorization"); h != "Bearer sk-test-123" {
		t.Fatalf("got header %q", h)
	}
	if got, err = w.ai.DeleteKey(ctx); err != nil || got.APIKeySet || got.APIKeyStore != secrets.StoreNone {
		t.Fatalf("got %+v, %v", got, err)
	}
	// A key from the environment cannot change.
	t.Setenv("CCD_SECRET_AI_API_KEY", "from-env")
	if _, err := w.ai.SetKey(ctx, "other"); !isKind(err, domain.KindConflict) {
		t.Fatalf("got %v", err)
	}
	if got, _ := w.ai.Settings(ctx); got.APIKeyStore != secrets.StoreEnv {
		t.Fatalf("got store %s", got.APIKeyStore)
	}
}

func TestSecretsFileWithOpenPermissionIsRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/"+secrets.FileName, []byte("ai_api_key: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An open workspace sets the umask of the test process to 077.
	if err := os.Chmod(dir+"/"+secrets.FileName, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := secrets.New(dir).Get(secrets.AIKey); !isKind(err, domain.KindForbidden) {
		t.Fatalf("got %v", err)
	}
}

func TestAIOffBreaksNothing(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	st, err := w.ai.Status(ctx)
	if err != nil || st.Ready || st.Enabled || !st.Local {
		t.Fatalf("got %+v, %v", st, err)
	}
	// The reasons and fixes are for the UI, so they name no command.
	for _, set := range []stored{{}, {AssistantSettings: AssistantSettings{Enabled: true}}, {AssistantSettings: AssistantSettings{Enabled: true, Model: "m"}},
		{AssistantSettings: AssistantSettings{Enabled: true, Model: "m"}, Test: &ModelTest{Mode: ModeNotAvailable}}} {
		reason, fix := notReadyReason(set)
		if strings.Contains(reason+fix, "ccd") || fix == "" {
			t.Fatalf("got %q %q", reason, fix)
		}
	}
	if _, err := w.ai.CreateConversation(ctx); !isKind(err, domain.KindConflict) {
		t.Fatalf("got %v", err)
	}
	if _, err := w.ai.Preview(ctx, QuestionPreviewRequest{Question: "Why?"}); !isKind(err, domain.KindConflict) {
		t.Fatalf("got %v", err)
	}
}

func TestGuidedQuestion(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	fake.Push(aitest.Step{Reply: func(body []byte) aitest.Step {
		ev := aitest.Evidence(body)
		results := ev["evidence"].(map[string]any)["results"].([]any)
		total := results[0].(map[string]any)["result"].(map[string]any)["totals"].([]any)[0].(map[string]any)
		return aitest.Text(`{"facts":[{"text":"Cost changed from ` + total["a"].(string) + ` to ` + total["b"].(string) + ` (` + total["change_percent"].(string) + `).","evidence":["` + total["id"].(string) + `"]},` +
			`{"text":"This has no evidence.","evidence":["E999"]}],` +
			`"possible_causes":[{"text":"Maybe 999.99 USD of new storage.","evidence":["E2"],"test":"Compare stored bytes."}],` +
			`"unknowns":["The retention setting."],"next_steps":["Open finding F1."]}`)
	}})
	res, job := w.ask(t, AskRequest{Question: "Why did spending increase this month?"})
	if job.Status != domain.JobSucceeded || res.Status != AnswerAnswered || res.Answer == nil {
		t.Fatalf("job %+v result %+v", job, res)
	}
	if res.QuestionType != QuestionIncrease || res.Mode != ModeGuided {
		t.Fatalf("got type %s mode %s", res.QuestionType, res.Mode)
	}
	if len(res.Answer.Facts) != 1 || res.LeftOut != 1 {
		t.Fatalf("got facts %+v, left out %d", res.Answer.Facts, res.LeftOut)
	}
	for _, p := range res.Answer.Facts[0].Parts {
		if p.NotInEvidence {
			t.Fatalf("a number of the evidence is marked: %+v", res.Answer.Facts[0].Parts)
		}
	}
	cause := res.Answer.PossibleCauses[0]
	if !partMarked(cause.Parts, "999.99") {
		t.Fatalf("a number that is not in the evidence is not marked: %+v", cause.Parts)
	}
	if len(res.Evidence) == 0 || res.Evidence[0].ID != "E1" || res.Evidence[0].QueryRef == nil {
		t.Fatalf("got evidence %+v", res.Evidence)
	}
	// The answer says which months it compares: the last full month and the month before.
	if len(res.Periods) != 1 || res.Periods[0].ComparedWith == nil || res.Periods[0].Period.From.Time().Day() != 1 ||
		res.Periods[0].ComparedWith.To.AddDays(1).Compare(res.Periods[0].Period.From) != 0 {
		t.Fatalf("got periods %+v", res.Periods)
	}
	// The job messages are the three steps.
	reqs := fake.Requests()
	last := reqs[len(reqs)-1]
	var body chatRequest
	if err := json.Unmarshal(last.Body, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Tools) != 0 || body.Messages[0].Content != systemPrompt(ModeGuided) || body.ResponseFormat == nil {
		t.Fatalf("guided request: %+v", body)
	}
	// The log row has the question, the requests, and the validated answer.
	entry, err := w.ai.LogEntry(context.Background(), res.LogID)
	if err != nil || entry.Question != "Why did spending increase this month?" || len(entry.Requests) != 1 || entry.Answer == nil || entry.PromptVersion != PromptVersion {
		t.Fatalf("got %+v, %v", entry, err)
	}
	if !strings.Contains(string(entry.Requests[0]), `"question`) || strings.Contains(string(entry.Requests[0]), "Authorization") {
		t.Fatalf("got request %s", entry.Requests[0])
	}
}

// "What should I look at first?" gets the top open findings with the summary, not a breakdown.
func TestPriorityQuestionGetsFindings(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	var tools []string
	fake.Push(aitest.Step{Reply: func(body []byte) aitest.Step {
		for _, r := range aitest.Evidence(body)["evidence"].(map[string]any)["results"].([]any) {
			tools = append(tools, r.(map[string]any)["tool"].(string))
		}
		return aitest.Text(aitest.Answer("Look at the findings.", "F1"))
	}})
	res, _ := w.ask(t, AskRequest{Question: "What should I look at first?"})
	if res.QuestionType != QuestionPriority || strings.Join(tools, ",") != "get_summary,list_findings" {
		t.Fatalf("got type %s with tools %v", res.QuestionType, tools)
	}
	if !slices.ContainsFunc(res.Evidence, func(e Evidence) bool { return e.FindingKey != "" }) {
		t.Fatalf("the evidence has no finding: %+v", res.Evidence)
	}
	if len(res.Periods) != 1 || res.Periods[0].ComparedWith != nil {
		t.Fatalf("got periods %+v", res.Periods)
	}
}

// compare_periods and get_top_contributors read the same totals and rows, so their rows share the E-IDs.
func TestIncreaseEvidenceDoesNotRepeat(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	var compared, contributors []string
	fake.Push(aitest.Step{Reply: func(body []byte) aitest.Step {
		for _, r := range aitest.Evidence(body)["evidence"].(map[string]any)["results"].([]any) {
			call := r.(map[string]any)
			result := call["result"].(map[string]any)
			ids := func(field string) (out []string) {
				for _, row := range result[field].([]any) {
					out = append(out, row.(map[string]any)["id"].(string))
				}
				return out
			}
			switch call["tool"] {
			case "compare_periods":
				compared = append(ids("totals"), ids("rows")...)
			case "get_top_contributors":
				contributors = append(ids("totals"), ids("contributors")...)
			}
		}
		return aitest.Text(aitest.Answer("Cost changed.", "E1"))
	}})
	res, _ := w.ask(t, AskRequest{Question: "Why did costs change last month?"})
	if res.QuestionType != QuestionIncrease || len(contributors) == 0 {
		t.Fatalf("got type %s with contributors %v", res.QuestionType, contributors)
	}
	for _, id := range contributors {
		if !slices.Contains(compared, id) {
			t.Fatalf("the contributor %s repeats a row of compare_periods with a new ID: %v and %v", id, compared, contributors)
		}
	}
	labels := map[string]bool{}
	for _, e := range res.Evidence {
		if labels[e.Label] {
			t.Fatalf("the evidence repeats %q", e.Label)
		}
		labels[e.Label] = true
	}
}

// After a 401 with a stored key, the fix names the key. With no key, the fix asks for one.
func TestRefusedKeyFix(t *testing.T) {
	w := newWorkspace(t)
	ctx := context.Background()
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	if _, err := w.ai.SetKey(ctx, "sk-wrong"); err != nil {
		t.Fatal(err)
	}
	fake.Push(aitest.Status(401))
	got, err := w.ai.Test(ctx)
	if err != nil || got.JSONTest.Reason != "The AI provider refused the API key (401)." || !strings.HasPrefix(got.JSONTest.Fix, "Check the API key") {
		t.Fatalf("got %+v, %v", got.JSONTest, err)
	}
}

func TestEndpointAndTagKeyErrors(t *testing.T) {
	w := newWorkspace(t)
	ctx := context.Background()
	set := DefaultSettings()
	for _, endpoint := range []string{"http://user:pw@127.0.0.1:11434/v1", "http://127.0.0.1:11434/v1?key=1", "http://127.0.0.1:11434/v1#x"} {
		set.Endpoint = endpoint
		_, err := w.ai.UpdateSettings(ctx, set)
		e, ok := domain.AsError(err)
		if !ok || e.Type != ProblemEndpoint || e.Fix != "Remove the user name, password, and anything after ? or # from the address. Type the API key in its own field." ||
			strings.Contains(e.Detail, "pw") {
			t.Fatalf("%s: got %v", endpoint, err)
		}
	}
	set.Endpoint = "http://127.0.0.1:11434/v1"
	for _, keys := range [][]string{{"cost center"}, {strings.Repeat("k", 129)}} {
		set.TagKeys = keys
		if _, err := w.ai.UpdateSettings(ctx, set); !isKind(err, domain.KindInvalid) {
			t.Fatalf("%q: got %v", keys, err)
		}
	}
	set.TagKeys = []string{"env; Team,app", strings.Repeat("k", 128)}
	got, err := w.ai.UpdateSettings(ctx, set)
	if err != nil || strings.Join(got.TagKeys, ",") != "env,team,app,"+strings.Repeat("k", 128) {
		t.Fatalf("got %v, %v", got.TagKeys, err)
	}
}

func partMarked(parts []TextPart, text string) bool {
	for _, p := range parts {
		if p.NotInEvidence && strings.Contains(p.Text, text) {
			return true
		}
	}
	return false
}

func TestInvalidAnswerRetriesOnce(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	fake.Push(aitest.Text("not json"), aitest.Text(`{"facts": "wrong"}`))
	res, job := w.ask(t, AskRequest{Question: "Where does the money go?"})
	if job.Status != domain.JobSucceeded || res.Status != AnswerInvalid || res.Error != invalidAnswerText || len(res.Evidence) == 0 {
		t.Fatalf("job %+v result %+v", job, res)
	}
	reqs := fake.Requests()
	retry := reqs[len(reqs)-1].Messages()
	if n := len(retry); retry[n-1].Role != "user" || !strings.Contains(retry[n-1].Content, "not valid") || retry[n-2].Content != "not json" {
		t.Fatalf("the retry has no parse error: %+v", retry)
	}
	if fake.Left() != 0 {
		t.Fatal("the assistant did not retry")
	}
	// A valid answer on the retry is an answer.
	fake.Push(aitest.Text("```\nnot json\n```"), aitest.Text(aitest.Answer("Look at the evidence.", "E1")))
	if res, _ := w.ask(t, AskRequest{Question: "Where does the money go?"}); res.Status != AnswerAnswered {
		t.Fatalf("got %+v", res)
	}
}

// An answer with no statements is not valid. Empty lists get the retry. An answer whose facts all cite evidence that
// does not exist has no statements after answer validation, so it is not valid either.
func TestAnswerWithNoStatementsIsInvalid(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	empty := `{"facts":[],"possible_causes":[],"unknowns":[],"next_steps":[]}`
	fake.Push(aitest.Text(empty), aitest.Text(empty))
	res, _ := w.ask(t, AskRequest{Question: "Where does the money go?"})
	if res.Status != AnswerInvalid || res.Error != invalidAnswerText || res.Fix != invalidAnswerFix || res.Answer != nil || fake.Left() != 0 {
		t.Fatalf("got %+v with %d steps left", res, fake.Left())
	}
	fake.Push(aitest.Text(aitest.Answer("The cost is 5 USD.", "E99")))
	res, _ = w.ask(t, AskRequest{Question: "Where does the money go?"})
	if res.Status != AnswerInvalid || res.LeftOut != 1 || res.Answer != nil || fake.Left() != 0 {
		t.Fatalf("got %+v", res)
	}
}

// A question with no answer does not use one of the questions of a conversation, so that "Try again" is free.
func TestQuestionWithNoAnswerDoesNotCount(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	ctx := context.Background()
	c, err := w.ai.CreateConversation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fake.Push(aitest.Text("not json"), aitest.Text("not json"), aitest.Text(aitest.Answer("See the evidence.", "E1")))
	if res, _ := w.askIn(t, c.ID, AskRequest{Question: "Where does the money go?"}); res.Status != AnswerInvalid {
		t.Fatalf("got %+v", res)
	}
	if res, _ := w.askIn(t, c.ID, AskRequest{Question: "Where does the money go?"}); res.Status != AnswerAnswered || res.Turn != 2 {
		t.Fatalf("got %+v", res)
	}
	conv, err := w.ai.Conversation(ctx, c.ID)
	if err != nil || len(conv.Turns) != 2 || conv.QuestionCount != 1 {
		t.Fatalf("got %d turns and %d questions, %v", len(conv.Turns), conv.QuestionCount, err)
	}
}

func TestProviderFailureFailsTheJob(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	fake.Push(aitest.Status(401))
	res, job := w.ask(t, AskRequest{Question: "Where does the money go?"})
	if job.Status != domain.JobFailed || job.Error == nil || job.Error.Fix != "Add the API key of this AI provider." {
		t.Fatalf("got job %+v", job)
	}
	if res.Status != AnswerFailed || res.LogID == "" {
		t.Fatalf("got result %+v", res)
	}
	log, err := w.ai.Log(context.Background(), 10)
	if err != nil || log.Count != 1 || log.Entries[0].Status != AnswerFailed || !log.Entries[0].Local ||
		log.Entries[0].EndpointHost != strings.TrimPrefix(fake.URL, "http://") {
		t.Fatalf("got %+v, %v", log, err)
	}
}

func TestSlowProviderTimesOut(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), func(s *AssistantSettings) { s.RequestTimeoutSeconds = 5 })
	ctx := context.Background()
	st, err := w.ai.load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The setting has a minimum of 5 seconds, so the test shortens the time limit directly.
	p, err := newProvider(st.AssistantSettings, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	p.timeout = 50 * time.Millisecond
	fake.Push(aitest.Slow(2*time.Second, aitest.Text("late")))
	_, _, err = p.chat(ctx, chatRequest{Messages: []message{{Role: "user", Content: "x"}}})
	var pe *providerError
	if err == nil || !errors.As(err, &pe) || !strings.Contains(pe.Detail, "did not answer") {
		t.Fatalf("got %v", err)
	}
}

func TestToolMode(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.PassingTest(), nil)
	cov, err := w.engine.Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ref := cov.ReferenceDate.String()
	from := cov.ReferenceDate.AddDays(-89).String()
	trend := `{"period":{"from":"` + from + `","to":"` + ref + `"},"grain":"day"}`
	fake.Push(
		aitest.Calls(aitest.ToolCall{Name: "get_trend", Arguments: trend}, aitest.ToolCall{Name: "list_findings", Arguments: `{"limit":3}`}),
		aitest.Calls(aitest.ToolCall{Name: "get_finding", Arguments: `{"finding":"F1"}`}, aitest.ToolCall{Name: "get_breakdown", Arguments: `{"period":{"from":"` + from + `","to":"` + ref + `"},"dimension":"tag:secret_key"}`}),
		// The 7th call is past the limit.
		aitest.Calls(aitest.ToolCall{Name: "delete_import", Arguments: `{"id":"x"}`}, aitest.ToolCall{Name: "get_summary", Arguments: `{"period":"last month"}`},
			aitest.ToolCall{Name: "get_coverage", Arguments: `{}`}),
		aitest.Text(aitest.Answer("The finding F1 is the largest.", "F1")),
	)
	res, job := w.ask(t, AskRequest{Question: "What should I look at first?"})
	if job.Status != domain.JobSucceeded || res.Status != AnswerAnswered || len(res.Answer.Facts) != 1 {
		t.Fatalf("job %+v result %+v", job, res)
	}
	reqs := fake.Requests()[len(fake.Requests())-4:]
	tool := func(i int, callID string) map[string]any {
		msgs := reqs[i].Messages()
		// The call IDs repeat in each response, so the last tool message with the ID is the newest.
		for j := len(msgs) - 1; j >= 0; j-- {
			if m := msgs[j]; m.Role == "tool" && m.ToolCallID == callID {
				var out map[string]any
				if err := json.Unmarshal([]byte(m.Content), &out); err != nil {
					t.Fatal(err)
				}
				return out
			}
		}
		t.Fatalf("request %d has no tool result %s", i, callID)
		return nil
	}
	if r := tool(1, "call_1"); r["truncated"] != true || r["rows_total"].(float64) <= maxRows || len(r["points"].([]any)) != maxRows {
		t.Fatalf("the trend of 90 days is not truncated: %v %v", r["truncated"], r["rows_total"])
	}
	if r := tool(1, "call_2"); len(r["findings"].([]any)) != 3 {
		t.Fatalf("got %v", r)
	}
	if r := tool(2, "call_1"); r["id"] != "F1" || len(r["evidence"].([]any)) == 0 {
		t.Fatalf("got %v", r)
	}
	if r := tool(2, "call_2"); r["error"] != "This tag key is not shared with the AI provider." {
		t.Fatalf("got %v", r)
	}
	if r := tool(3, "call_1"); !strings.Contains(r["error"].(string), "does not exist") {
		t.Fatalf("a write tool ran: %v", r)
	}
	if r := tool(3, "call_2"); !strings.Contains(r["error"].(string), "not valid") {
		t.Fatalf("got %v", r)
	}
	if r := tool(3, "call_3"); !strings.Contains(r["error"].(string), "limit of tool calls") {
		t.Fatalf("got %v", r)
	}
	var last chatRequest
	if err := json.Unmarshal(reqs[3].Body, &last); err != nil {
		t.Fatal(err)
	}
	if len(last.Tools) != 0 {
		t.Fatal("the request after 6 tool calls still offers tools")
	}
	var first chatRequest
	if err := json.Unmarshal(reqs[0].Body, &first); err != nil {
		t.Fatal(err)
	}
	if len(first.Tools) != len(tools) || len(tools) != 10 {
		t.Fatalf("got %d tools", len(first.Tools))
	}
	for _, d := range first.Tools {
		if !strings.HasPrefix(d.Function.Name, "get_") && !strings.HasPrefix(d.Function.Name, "list_") && d.Function.Name != "compare_periods" {
			t.Fatalf("the tool %s is not a read tool", d.Function.Name)
		}
	}
	if !strings.Contains(first.Messages[0].Content, "Call at most 6 tools") {
		t.Fatal("the tool mode prompt is missing")
	}
}

func TestResultTooLargeForBudget(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.PassingTest(), func(s *AssistantSettings) { s.ContextTokens, s.AnswerTokens = 2048, 256 })
	cov, err := w.engine.Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ref := cov.ReferenceDate.String()
	from := cov.ReferenceDate.AddDays(-89).String()
	fake.Push(
		aitest.Calls(aitest.ToolCall{Name: "get_trend", Arguments: `{"period":{"from":"` + from + `","to":"` + ref + `"},"grain":"day"}`}),
		aitest.Text(aitest.Answer("No data.", "E1")),
	)
	res, _ := w.ask(t, AskRequest{Question: "Show the daily cost."})
	reqs := fake.Requests()
	msgs := reqs[len(reqs)-1].Messages()
	if got := msgs[len(msgs)-1].Content; !strings.Contains(got, tooLargeText) {
		t.Fatalf("got tool result %q", got)
	}
	// The rows of the result that was too large have no IDs, so the answer omits the fact that cites E1.
	if res.LeftOut != 1 || len(res.Evidence) != 0 {
		t.Fatalf("got %+v", res)
	}
}

func TestConversationRules(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	ctx := context.Background()
	c, err := w.ai.CreateConversation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fake.Repeat = &aitest.Step{Reply: func(body []byte) aitest.Step { return aitest.Text(aitest.Answer("See the evidence.", "E1")) }}
	first, _ := w.askIn(t, c.ID, AskRequest{Question: "Where does the money go by account?"})
	second, _ := w.askIn(t, c.ID, AskRequest{Question: "And which region?"})
	if first.Turn != 1 || second.Turn != 2 || second.Evidence[0].ID == "E1" {
		t.Fatalf("the second question reuses the IDs: %+v", second.Evidence[0])
	}
	// The follow-up sends the earlier question and answer.
	reqs := fake.Requests()
	msgs := reqs[len(reqs)-1].Messages()
	if len(msgs) != 4 || msgs[2].Role != "assistant" || !strings.Contains(msgs[1].Content, "Where does the money go by account?") {
		t.Fatalf("got messages %+v", msgs)
	}
	conv, err := w.ai.Conversation(ctx, c.ID)
	if err != nil || len(conv.Turns) != 2 || conv.QuestionCount != 2 || conv.Turns[1].Answer == nil {
		t.Fatalf("got %+v, %v", conv, err)
	}
	for i := 3; i <= questionLimit; i++ {
		w.askIn(t, c.ID, AskRequest{Question: "Where does the money go?"})
	}
	if _, err := w.ai.Ask(ctx, c.ID, AskRequest{Question: "One more?"}); !isKind(err, domain.KindConflict) || !strings.Contains(err.(*domain.Error).Fix, "new conversation") {
		t.Fatalf("the 11th question: got %v", err)
	}
	// A new model ends the conversation.
	c2, err := w.ai.CreateConversation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	set, err := w.ai.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	set.Model = "other-model"
	if _, err := w.ai.UpdateSettings(ctx, set.AssistantSettings); err != nil {
		t.Fatal(err)
	}
	conv, err = w.ai.Conversation(ctx, c2.ID)
	if err != nil || conv.EndedAt == nil {
		t.Fatalf("got %+v, %v", conv, err)
	}
	if err := w.ai.DeleteLog(ctx, false); err != nil {
		t.Fatal(err)
	}
	if list, _ := w.ai.Conversations(ctx); len(list.Conversations) != 0 {
		t.Fatal("the conversations stay after the delete of the AI log")
	}
	if log, _ := w.ai.Log(ctx, 10); log.Count != 0 {
		t.Fatal("the AI log stays")
	}
	if _, err := w.ai.Conversation(ctx, c.ID); !isKind(err, domain.KindNotFound) {
		t.Fatalf("a deleted conversation: got %v", err)
	}
	if log, err := w.ai.RestoreLog(ctx); err != nil || log.Count != questionLimit {
		t.Fatalf("restore: got %+v, %v", log, err)
	}
	if _, err := w.ai.RestoreLog(ctx); !isKind(err, domain.KindConflict) {
		t.Fatalf("a second restore: got %v", err)
	}
	if err := w.ai.DeleteLog(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ai.RestoreLog(ctx); !isKind(err, domain.KindConflict) {
		t.Fatalf("restore after a permanent delete: got %v", err)
	}
	if table, _ := w.store.PseudonymTable(ctx); len(table) == 0 {
		t.Fatal("the delete of the AI log deleted the pseudonym map")
	}
}

func TestOneQuestionAtATime(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	ctx := context.Background()
	c, err := w.ai.CreateConversation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fake.Push(aitest.Slow(time.Second, aitest.Text(aitest.Answer("Slow.", "E1"))))
	j, err := w.ai.Ask(ctx, c.ID, AskRequest{Question: "Where does the money go?"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.ai.Ask(ctx, c.ID, AskRequest{Question: "Again?"}); !isKind(err, domain.KindConflict) {
		t.Fatalf("a second question: got %v", err)
	}
	if err := w.ai.DeleteLog(ctx, false); !isKind(err, domain.KindConflict) {
		t.Fatalf("delete of the AI log during a question: got %v", err)
	}
	if _, err := w.queue.Cancel(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	done, err := w.queue.Wait(ctx, j.ID)
	if err != nil || done.Status != domain.JobCancelled {
		t.Fatalf("got %+v, %v", done, err)
	}
	fake.Push(aitest.Text(aitest.Answer("Fast.", "E1")))
	if res, _ := w.askIn(t, c.ID, AskRequest{Question: "Where does the money go?"}); res.Status != AnswerAnswered {
		t.Fatalf("got %+v", res)
	}
}

// hostedFake starts a TLS fake and makes the assistant reach it as the hosted host ai.example.com.
func hostedFake(t *testing.T, w *workspace) (*aitest.Server, string) {
	t.Helper()
	fake := aitest.NewTLS(t)
	pool := x509.NewCertPool()
	pool.AddCert(fake.Certificate())
	addr := fake.Listener.Addr().String()
	w.ai.transport = &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}
	return fake, "https://example.com/v1"
}

func TestConsentForHostedEndpoint(t *testing.T) {
	w := sampleWorkspace(t)
	fake, endpoint := hostedFake(t, w)
	w.configure(t, fake, aitest.GuidedTest(), func(s *AssistantSettings) { s.Endpoint = endpoint })
	ctx := context.Background()
	st, err := w.ai.Status(ctx)
	if err != nil || !st.Ready || st.Local || !st.ConsentNeeded || st.EndpointHost != "example.com" {
		t.Fatalf("got %+v, %v", st, err)
	}
	preview, err := w.ai.Preview(ctx, QuestionPreviewRequest{Question: "Why did spending increase this month?"})
	if err != nil || !preview.ConsentNeeded || preview.Evidence == "" || len(preview.NotSent) == 0 || len(preview.Sends) < 2 {
		t.Fatalf("got %+v, %v", preview, err)
	}
	c, err := w.ai.CreateConversation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before := len(fake.Requests())
	_, err = w.ai.Ask(ctx, c.ID, AskRequest{Question: "Why?"})
	if e, ok := domain.AsError(err); !ok || e.Type != "consent-required" || e.Kind != domain.KindConflict {
		t.Fatalf("got %v", err)
	}
	if len(fake.Requests()) != before {
		t.Fatal("a question with no consent sent a request")
	}
	fake.Push(aitest.Text(aitest.Answer("See the evidence.", "E1")))
	if res, _ := w.askIn(t, c.ID, AskRequest{Question: "Why?", AcceptProvider: true}); res.Status != AnswerAnswered {
		t.Fatalf("got %+v", res)
	}
	if st, _ := w.ai.Status(ctx); st.ConsentNeeded {
		t.Fatal("the consent was not recorded")
	}
	// A new model on the same endpoint needs no new consent.
	set, _ := w.ai.Settings(ctx)
	set.Model = "other"
	if _, err := w.ai.UpdateSettings(ctx, set.AssistantSettings); err != nil {
		t.Fatal(err)
	}
	if st, _ := w.ai.Status(ctx); st.ConsentNeeded {
		t.Fatal("a new model needs consent again")
	}
}

func TestRedirectToAnotherHostIsRefused(t *testing.T) {
	w := newWorkspace(t)
	other := aitest.New(t, aitest.PassingTest()...)
	redirect := aitest.New(t)
	redirect.Config.Handler = http.RedirectHandler(strings.Replace(other.URL, "127.0.0.1", "localhost", 1)+"/v1/chat/completions", http.StatusTemporaryRedirect)
	got := w.configure(t, redirect, nil, nil)
	if got.Mode != ModeNotAvailable || !strings.Contains(got.JSONTest.Reason, "another host") {
		t.Fatalf("got %+v", got)
	}
	if len(other.Requests()) != 0 {
		t.Fatal("the client followed the redirect")
	}
}

// The AI log shows the answer and the evidence with the real names, as the panel does. The requests keep the stand-in names.
func TestLogEntryShowsRealNames(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	if _, err := w.store.Pseudonyms(ctx, storage.PseudonymAccount, []string{"prod-main"}, true); err != nil {
		t.Fatal(err)
	}
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	fake.Push(aitest.Text(aitest.Answer("account-1 costs the most.", "E1")))
	res, _ := w.ask(t, AskRequest{Question: "Which account costs the most?"})
	entry, err := w.ai.LogEntry(ctx, res.LogID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Answer == nil || entry.Answer.Facts[0].Text != "account-1 costs the most." {
		t.Fatalf("the stored answer lost the stand-in name: %+v", entry.Answer)
	}
	if entry.ShownAnswer == nil || entry.ShownAnswer.Facts[0].Text != "prod-main costs the most." {
		t.Fatalf("got shown answer %+v", entry.ShownAnswer)
	}
	var labels []string
	for _, e := range entry.ShownEvidence {
		labels = append(labels, e.Label)
	}
	shown := strings.Join(labels, "\n")
	stored, _ := json.Marshal(entry.Evidence)
	if !strings.Contains(shown, "prod-main") || strings.Contains(shown, "account-1") || !strings.Contains(string(stored), "account-1") {
		t.Fatalf("shown evidence %q, stored %s", shown, stored)
	}
	for _, r := range entry.Requests {
		if strings.Contains(string(r), "prod-main") || !strings.Contains(string(r), "account-1") {
			t.Fatalf("a request does not keep the stand-in name: %.300s", r)
		}
	}
}

func TestNotePeriods(t *testing.T) {
	arg := func(v map[string]any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	sep, aug, jul := periodArg(reports.MonthOf(domain.NewDate(2026, 9, 1))), periodArg(reports.MonthOf(domain.NewDate(2026, 8, 1))),
		periodArg(reports.MonthOf(domain.NewDate(2026, 7, 1)))
	env := &toolEnv{}
	env.notePeriods(arg(map[string]any{"period": sep}))
	env.notePeriods(arg(map[string]any{"period": jul}))
	// A comparison replaces the single period that is equal to its newer period.
	env.notePeriods(arg(map[string]any{"period_a": aug, "period_b": sep}))
	// The same comparison again adds nothing, and a single period that a comparison covers adds nothing.
	env.notePeriods(arg(map[string]any{"period_a": aug, "period_b": sep}))
	env.notePeriods(arg(map[string]any{"period": sep}))
	// The same period with another comparison is a new item.
	env.notePeriods(arg(map[string]any{"period_a": jul, "period_b": sep}))
	// A call with no period adds nothing.
	env.notePeriods(arg(map[string]any{"status": "open"}))
	var got []string
	for _, p := range env.periods {
		text := p.Period.From.String()
		if p.ComparedWith != nil {
			text += " vs " + p.ComparedWith.From.String()
		}
		got = append(got, text)
	}
	if want := "2026-09-01 vs 2026-08-01,2026-07-01,2026-09-01 vs 2026-07-01"; strings.Join(got, ",") != want {
		t.Fatalf("got %v, want %s", got, want)
	}
}
