package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/ai/aitest"
	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

func TestMain(m *testing.M) {
	// The tests never touch the keychain of the computer.
	if err := os.Setenv(secrets.StoreEnvVar, "file"); err != nil {
		panic(err)
	}
	// Some tests change HOME and then build a program. The Go caches stay in their place, so the build does not
	// write read-only module files into a test folder that the test must then delete.
	for _, name := range []string{"GOMODCACHE", "GOCACHE"} {
		out, err := exec.Command("go", "env", name).Output()
		if err != nil {
			panic(err)
		}
		if err := os.Setenv(name, strings.TrimSpace(string(out))); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

// runIn executes ccd with standard input.
func runIn(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := newRootCommand()
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

func TestAskAndAICommands(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	if _, err := run(t, ctx, "ask", "Why?", "--workspace", ws); exitCode(err) != exitData {
		t.Fatalf("no data: got %v (exit %d)", err, exitCode(err))
	}
	if _, err := run(t, ctx, "sample", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "ask", "Why?", "--workspace", ws); exitCode(err) != exitAI || !strings.Contains(err.Error(), "off") || !strings.Contains(err.Error(), `Run "ccd ai set model NAME", then "ccd ai test", then "ccd ai set enabled true"`) {
		t.Fatalf("AI off: got %v (exit %d)", err, exitCode(err))
	}
	// An attempt to enable the assistant before a test gives the CLI step only, with exit code 4.
	if _, err := run(t, ctx, "ai", "set", "enabled", "true", "--workspace", ws); exitCode(err) != exitAI ||
		err.Error() != `You can enable the assistant only after the model test passes. Run "ccd ai test" first` {
		t.Fatalf("got %v (exit %d)", err, exitCode(err))
	}
	// An endpoint error never repeats the address, which can hold a key.
	for _, endpoint := range []string{"api.example.com/v1?api_key=sk-LEAK1", "ftp://u:sk-LEAK2@h/v1"} {
		out, err := run(t, ctx, "ai", "set", "endpoint", endpoint, "--workspace", ws)
		if err == nil || strings.Contains(err.Error()+out, "LEAK") {
			t.Fatalf("%s: got %v: %s", endpoint, err, out)
		}
	}
	fake := aitest.New(t, aitest.GuidedTest()...)
	for _, args := range [][]string{{"set", "endpoint", fake.Endpoint()}, {"set", "model", "fake-model"}, {"set", "tag_keys", "env,team"}, {"test"}, {"set", "enabled", "true"}} {
		if out, err := run(t, ctx, append(append([]string{"ai"}, args...), "--workspace", ws)...); err != nil {
			t.Fatalf("ccd ai %v: %v: %s", args, err, out)
		}
	}
	out, err := run(t, ctx, "ai", "status", "--workspace", ws)
	if err != nil || !strings.Contains(out, "Ready           yes") || !strings.Contains(out, "guided") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := run(t, ctx, "ai", "set", "context_tokens", "many", "--workspace", ws); err == nil {
		t.Fatal("a wrong value is accepted")
	}
	if _, err := run(t, ctx, "ai", "set", "model", "", "--workspace", ws); err == nil || !strings.Contains(err.Error(), "model needs a value") {
		t.Fatalf("an empty model: got %v", err)
	}
	// A value that the API rejects names the field and the reason.
	if _, err := run(t, ctx, "ai", "set", "request_timeout_seconds", "1", "--workspace", ws); exitCode(err) != exitData ||
		!strings.HasPrefix(err.Error(), "request_timeout_seconds must be 5 or more.") || strings.Contains(err.Error(), "validation failed") {
		t.Fatalf("got %v", err)
	}
	// A test of an assistant that is on does not tell the user to enable it.
	fake.Push(aitest.GuidedTest()...)
	if out, err := run(t, ctx, "ai", "test", "--workspace", ws); err != nil || !strings.Contains(out, "Mode: guided.") || strings.Contains(out, "set enabled true") {
		t.Fatalf("got %v: %s", err, out)
	}
	fake.Push(aitest.Text(aitest.Answer("Compute is the largest cost.", "E1")))
	out, err = run(t, ctx, "ask", "Where does the money go?", "--workspace", ws)
	if err != nil || !strings.Contains(out, "From your data\n- Compute is the largest cost.  [E1]") || !strings.Contains(out, "\nEvidence\nE1") {
		t.Fatalf("got %v: %s", err, out)
	}
	// The evidence has short labels, and the queries show only with --json. The first line names the period.
	if strings.Contains(out, `{"`) || !strings.HasPrefix(out, "Data used: September 2026") {
		t.Fatalf("got %s", out)
	}
	// The amounts of the evidence have groups of thousands, as in the UI.
	if !regexp.MustCompile(`\d,\d{3}\.\d{2} USD`).MatchString(out) {
		t.Fatalf("the evidence has no grouped amount: %s", out)
	}
	fake.Push(aitest.Text("no"), aitest.Text("still no"))
	out, err = run(t, ctx, "ask", "Where does the money go?", "--workspace", ws, "--json")
	if exitCode(err) != exitAI ||
		err.Error() != "The model did not return a valid answer. Try again, or rephrase the question. If it happens often, test the model in Settings." {
		t.Fatalf("an answer that is not valid: got %v (exit %d)", err, exitCode(err))
	}
	var res ai.AnswerResult
	if json.Unmarshal([]byte(out), &res) != nil || res.Status != ai.AnswerInvalid || len(res.Evidence) == 0 {
		t.Fatalf("got %s", out)
	}
	// An answer with no statements is not valid either.
	empty := `{"facts":[],"possible_causes":[],"unknowns":[],"next_steps":[]}`
	fake.Push(aitest.Text(empty), aitest.Text(empty))
	if _, err := run(t, ctx, "ask", "Where does the money go?", "--workspace", ws); exitCode(err) != exitAI ||
		!strings.HasPrefix(err.Error(), "The model did not return a valid answer.") {
		t.Fatalf("an answer with no statements: got %v (exit %d)", err, exitCode(err))
	}
	fake.Push(aitest.Status(503))
	out, err = run(t, ctx, "ask", "Where does the money go?", "--workspace", ws)
	if exitCode(err) != exitAI || err.Error() != "The AI provider had an error (503). Try again later." {
		t.Fatalf("a failed AI provider: got %v (exit %d)", err, exitCode(err))
	}
	// The error shows once, on standard error.
	if strings.Contains(out, "had an error") {
		t.Fatalf("the error shows twice: %s", out)
	}
	fake.Repeat = &aitest.Step{Content: aitest.Answer("Costs changed.", "E1")}
	file := filepath.Join(t.TempDir(), "r.md")
	if _, err := run(t, ctx, "report", "--ai", "--format", "md", "--out", file, "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); !strings.Contains(string(data), "AI explanation (model fake-model, not checked by a person)") {
		t.Fatalf("the report has no AI text: %s", data)
	}
	out, err = run(t, ctx, "ai", "log", "--workspace", ws)
	if err != nil || !strings.Contains(out, "report") || !strings.Contains(out, "ask") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := runIn(t, "sk-from-stdin\n", "ai", "set-key", "--workspace", ws); err != nil || !strings.Contains(out, "file store") {
		t.Fatalf("got %v: %s", err, out)
	}
	if data, _ := os.ReadFile(filepath.Join(ws, secrets.FileName)); !strings.Contains(string(data), "sk-from-stdin") {
		t.Fatal("the key is not in secrets.yaml")
	}
	if out, err = run(t, ctx, "ai", "--workspace", ws, "--json"); err != nil || strings.Contains(out, "sk-from-stdin") {
		t.Fatalf("got %v: %s", err, out)
	}
	// A key for another endpoint: the API fix names no command, and the CLI adds it.
	if _, err := run(t, ctx, "ai", "set", "endpoint", strings.Replace(fake.Endpoint(), "127.0.0.1", "localhost", 1), "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "ai", "test", "--workspace", ws); err == nil || !strings.Contains(err.Error(), "ccd ai set-key") {
		t.Fatalf("got %v", err)
	}
	var st ai.AssistantStatus
	out, err = run(t, ctx, "ai", "status", "--workspace", ws, "--json")
	if err != nil || json.Unmarshal([]byte(out), &st) != nil || !st.APIKeyOtherHost || strings.Contains(st.Fix, "ccd") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := run(t, ctx, "ai", "delete-key", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "ai", "delete-log", "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	if out, _ := run(t, ctx, "ai", "log", "--workspace", ws); !strings.Contains(out, "empty") {
		t.Fatalf("got %s", out)
	}
}

// A model that fails the tests gives the exit code 4, also with --json.
func TestAITestOfModelThatIsNotAvailable(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	fake := aitest.New(t)
	for _, args := range [][]string{{"set", "endpoint", fake.Endpoint()}, {"set", "model", "fake-model"}} {
		if out, err := run(t, ctx, append(append([]string{"ai"}, args...), "--workspace", ws)...); err != nil {
			t.Fatalf("ccd ai %v: %v: %s", args, err, out)
		}
	}
	fake.Push(aitest.Text("no"))
	out, err := run(t, ctx, "ai", "test", "--workspace", ws)
	if exitCode(err) != exitAI || !strings.Contains(out, "Mode: not_available.") || !strings.Contains(out, "JSON test: failed.") ||
		!strings.Contains(err.Error(), `run "ccd ai test" again`) {
		t.Fatalf("got %v (exit %d): %s", err, exitCode(err), out)
	}
	fake.Push(aitest.Text("no"))
	out, err = run(t, ctx, "ai", "test", "--workspace", ws, "--json")
	var r api.ModelTest
	if exitCode(err) != exitAI || json.Unmarshal([]byte(out), &r) != nil || r.Mode != ai.ModeNotAvailable {
		t.Fatalf("got %v (exit %d): %s", err, exitCode(err), out)
	}
}

func TestPrintAnswerDropsEscapeSequences(t *testing.T) {
	esc := "\x1b[2J\x1b]0;owned\x07"
	text := ai.AnswerText{Text: "a" + esc, Parts: []ai.TextPart{{Text: "a" + esc}}}
	r := ai.AnswerResult{
		Status: ai.AnswerAnswered, Turn: 1,
		Answer:   &ai.Answer{Facts: []ai.AnswerFact{{AnswerText: text, Evidence: []string{"E1"}}}, NextSteps: []ai.AnswerText{text}},
		Evidence: []ai.Evidence{{ID: "E1", Label: "label" + esc, Value: "value" + esc}},
	}
	var b bytes.Buffer
	printAnswer(&b, r)
	r.Status, r.Answer, r.Error = ai.AnswerInvalid, nil, "error"+esc
	printAnswer(&b, r)
	if strings.ContainsAny(b.String(), "\x1b\x07") || !strings.Contains(b.String(), "From your data\n") {
		t.Fatalf("got %q", b.String())
	}
}

func TestOffHintFollowsTheState(t *testing.T) {
	cases := []struct {
		status ai.AssistantStatus
		want   string
	}{
		{ai.AssistantStatus{Mode: ai.ModeNotTested}, ` Run "ccd ai set model NAME", then "ccd ai test", then "ccd ai set enabled true"`},
		{ai.AssistantStatus{Model: "m", Mode: ai.ModeNotTested}, ` Run "ccd ai test", then "ccd ai set enabled true"`},
		{ai.AssistantStatus{Model: "m", Mode: ai.ModeNotAvailable}, ` Run "ccd ai test", then "ccd ai set enabled true"`},
		{ai.AssistantStatus{Model: "m", Mode: ai.ModeGuided}, ` Run "ccd ai set enabled true"`},
	}
	for _, c := range cases {
		got := cliHint("The AI assistant is off.", func() (api.AssistantStatus, error) { return c.status, nil })
		if got != c.want {
			t.Errorf("%+v: got %q", c.status, got)
		}
	}
}

func TestPeriodsText(t *testing.T) {
	p := func(from, to string) domain.Period {
		a, errA := domain.ParseDate(from)
		b, errB := domain.ParseDate(to)
		if errA != nil || errB != nil {
			t.Fatal(errA, errB)
		}
		return domain.Period{From: a, To: b}
	}
	sep, aug := p("2026-09-01", "2026-09-30"), p("2026-08-01", "2026-08-31")
	list := []ai.DataPeriod{{Period: sep, ComparedWith: &aug}, {Period: aug}, {Period: p("2026-07-01", "2026-07-31")}}
	want := "September 2026 compared with August 2026, August 2026, and July 2026"
	if got := periodsText(list); got != want {
		t.Fatalf("got %q", got)
	}
	if got := periodsText([]ai.DataPeriod{{Period: p("2026-10-04", "2026-10-10")}}); got != "Oct 4 to Oct 10, 2026" {
		t.Fatalf("got %q", got)
	}
}

func TestGroupedEvidenceValues(t *testing.T) {
	for in, want := range map[string]string{
		"5447.45 USD":                       "5,447.45 USD",
		"4291.00 → 12413.20 USD (+42.0 %)":  "4,291.00 → 12,413.20 USD (+42.0 %)",
		"Sep 1 to 30, 2026, 2 days missing": "Sep 1 to 30, 2026, 2 days missing",
		"version 1234.5.6, v1234.5, 1.5":    "version 1234.5.6, v1234.5, 1.5",
		"-1234.50 EUR":                      "-1,234.50 EUR",
		"release=1234.56, team=a":           "release=1234.56, team=a",
	} {
		if got := grouped(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
