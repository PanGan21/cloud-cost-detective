//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/ai/aitest"
)

// TestAIAssistantFlow runs the whole flow of the AI assistant with the fake
// AI provider: configure, test, consent, ask, answer, and the AI log.
func TestAIAssistantFlow(t *testing.T) {
	// The server and the CLI never touch the keychain of the computer.
	t.Setenv("CCD_SECRET_STORE", "file")
	s := startServer(t)
	importSample(t, s)
	s.waitAnalysis()

	status := s.call(http.MethodGet, "/ai/status", nil, http.StatusOK)
	if status.bool("ready") || status.str("mode") != "not_tested" {
		t.Fatalf("a new workspace has a ready assistant: %s", mustJSON(status))
	}

	fake := aitest.New(t, aitest.GuidedTest()...)
	settings := s.call(http.MethodGet, "/ai/settings", nil, http.StatusOK)
	settings["endpoint"], settings["model"] = fake.Endpoint(), "fake-model"
	// PUT ignores the read-only fields of GET, so the client sends the whole body again.
	s.call(http.MethodPut, "/ai/settings", settings, http.StatusOK)
	test := s.call(http.MethodPost, "/ai/provider/test", nil, http.StatusOK)
	if test.str("mode") != "guided" || !test.obj("json_test").bool("passed") {
		t.Fatalf("got test %s", mustJSON(test))
	}
	settings["enabled"] = true
	s.call(http.MethodPut, "/ai/settings", settings, http.StatusOK)
	status = s.call(http.MethodGet, "/ai/status", nil, http.StatusOK)
	if !status.bool("ready") || !status.bool("local") || status.bool("consent_needed") {
		t.Fatalf("got status %s", mustJSON(status))
	}

	question := "Why did spending increase this month?"
	preview := s.call(http.MethodPost, "/ai/preview", map[string]any{"question": question}, http.StatusOK)
	if preview.str("question_type") != "increase" || !strings.Contains(preview.str("evidence"), `"compare_periods"`) {
		t.Fatalf("got preview %s", mustJSON(preview))
	}
	conv := s.call(http.MethodPost, "/ai/conversations", map[string]any{}, http.StatusCreated)
	fake.Push(aitest.Text(aitest.Answer("Cost changed, see the total.", "E1")))
	job := s.startJob(http.MethodPost, "/ai/conversations/"+conv.str("id")+"/ask", map[string]any{"question": question, "accept_provider": true})
	if job.str("kind") != "ai_answer" {
		t.Fatalf("got job %s", mustJSON(job))
	}
	answer := job.obj("ai_answer")
	if answer.str("status") != "answered" || len(answer.obj("answer").list("facts")) != 1 || len(answer.list("evidence")) == 0 {
		t.Fatalf("got answer %s", mustJSON(answer))
	}
	if e := answer.list("evidence")[0]; e.str("id") != "E1" || !e.has("query_ref") {
		t.Fatalf("got evidence %s", mustJSON(e))
	}
	got := s.call(http.MethodGet, "/ai/conversations/"+conv.str("id"), nil, http.StatusOK)
	if len(got.list("turns")) != 1 || got.int("question_count") != 1 {
		t.Fatalf("got conversation %s", mustJSON(got))
	}

	log := s.call(http.MethodGet, "/ai/log", nil, http.StatusOK)
	if log.int("count") != 1 {
		t.Fatalf("got log %s", mustJSON(log))
	}
	entry := s.call(http.MethodGet, "/ai/log/"+answer.str("log_id"), nil, http.StatusOK)
	if entry.str("question") != question || len(entry.list("requests")) != 1 || entry.str("source") != "ask" {
		t.Fatalf("got log row %s", mustJSON(entry))
	}

	// The CLI sends its question through the running server.
	fake.Push(aitest.Text(aitest.Answer("Compute is the largest cost.", "E1")))
	out := cliOK(t, "ask", "Where does the money go?", "--yes", "--workspace", s.dir)
	if !strings.Contains(out, "From your data") || !strings.Contains(out, "Evidence") {
		t.Fatalf("ccd ask printed:\n%s", out)
	}
	if _, _, code := cli(t, "ask", "Where does the money go?", "--conversation", "nothing", "--workspace", s.dir); code == 0 {
		t.Fatal("a question in an unknown conversation succeeded")
	}

	// Delete and undo of the AI log.
	if r := s.api(http.MethodDelete, "/ai/log", nil); r.status != http.StatusNoContent {
		t.Fatalf("delete of the AI log: status %d: %s", r.status, r.body)
	}
	if n := s.call(http.MethodGet, "/ai/log", nil, http.StatusOK).int("count"); n != 0 {
		t.Fatalf("the deleted log has %d rows", n)
	}
	if n := s.call(http.MethodPost, "/ai/log/restore", nil, http.StatusOK).int("count"); n != 2 {
		t.Fatalf("the restored log has %d rows", n)
	}

	// The model fails: the job fails with the fix, and the CLI exits with code 4.
	fake.Push(aitest.Status(401))
	if _, stderr, code := cli(t, "ask", "Where does the money go?", "--workspace", s.dir); code != 4 || !strings.Contains(stderr, "Add the API key") {
		t.Fatalf("ccd ask with a refused key: exit %d\n%s", code, stderr)
	}
}
