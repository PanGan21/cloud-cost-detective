package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/ai/aitest"
	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

func TestMain(m *testing.M) {
	// The tests never touch the keychain of the computer.
	if err := os.Setenv(secrets.StoreEnvVar, "file"); err != nil {
		panic(err)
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
	fake.Push(aitest.Text(aitest.Answer("Compute is the largest cost.", "E1")))
	out, err = run(t, ctx, "ask", "Where does the money go?", "--workspace", ws)
	if err != nil || !strings.Contains(out, "From your data\n- Compute is the largest cost.  [E1]") || !strings.Contains(out, "\nEvidence\nE1") {
		t.Fatalf("got %v: %s", err, out)
	}
	fake.Push(aitest.Text("no"), aitest.Text("still no"))
	out, err = run(t, ctx, "ask", "Where does the money go?", "--workspace", ws, "--json")
	if exitCode(err) != exitAI {
		t.Fatalf("an answer that is not valid: got %v (exit %d)", err, exitCode(err))
	}
	var res ai.AnswerResult
	if json.Unmarshal([]byte(out), &res) != nil || res.Status != ai.AnswerInvalid || len(res.Evidence) == 0 {
		t.Fatalf("got %s", out)
	}
	fake.Push(aitest.Status(503))
	if _, err := run(t, ctx, "ask", "Where does the money go?", "--workspace", ws); exitCode(err) != exitAI {
		t.Fatalf("a failed AI provider: got %v (exit %d)", err, exitCode(err))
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
