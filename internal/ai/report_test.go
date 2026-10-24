package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/ai/aitest"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func (w *workspace) reports() *reports.Service {
	return reports.New(w.store, w.engine, w.findings, w.ai)
}

func download(t *testing.T, rs *reports.Service, id string) string {
	t.Helper()
	f, err := rs.Download(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return string(f.Body)
}

func reportCount(t *testing.T, rs *reports.Service) int {
	t.Helper()
	list, err := rs.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// aiParagraph answers each report question with a fact that names a stand-in name and has HTML in it.
var aiParagraph = aitest.Step{Reply: func(body []byte) aitest.Step {
	return aitest.Text(aitest.Answer(`account-1 changed <script>alert(1)</script> [x](http://evil.example)`, "E1"))
}}

func TestReportWithAIText(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	if _, err := w.store.Pseudonyms(ctx, storage.PseudonymAccount, []string{"prod-main"}, true); err != nil {
		t.Fatal(err)
	}
	fake := aitest.New(t)
	w.configure(t, fake, aitest.PassingTest(), nil)
	fake.Repeat = &aiParagraph
	rs := w.reports()
	before := len(fake.Requests())
	_, html, err := rs.Preview(ctx, reports.Options{AI: true})
	if err != nil || !strings.Contains(string(html), "AI explanations are made at export.") || len(fake.Requests()) != before {
		t.Fatalf("the preview called the model or has no note: %v", err)
	}
	r, err := rs.Create(ctx, reports.Options{AI: true, Format: domain.ReportHTML})
	if err != nil {
		t.Fatal(err)
	}
	if !r.AIText {
		t.Fatal("the report has no ai_text flag")
	}
	var snap reports.Snapshot
	if err := json.Unmarshal(r.Snapshot, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.AI) != 2 || snap.AI[0].Label != "AI explanation (model fake-model, not checked by a person)" {
		t.Fatalf("got paragraphs %+v", snap.AI)
	}
	if !strings.HasPrefix(snap.AI[0].Text, "prod-main changed") {
		t.Fatalf("a report that is not redacted keeps the stand-in name: %q", snap.AI[0].Text)
	}
	body := download(t, rs, r.ID)
	if strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;") {
		t.Fatal("the HTML report does not escape the AI text")
	}
	// Each paragraph is a guided question with the AI log source report.
	reqs := fake.Requests()
	var last chatRequest
	if err := json.Unmarshal(reqs[len(reqs)-1].Body, &last); err != nil {
		t.Fatal(err)
	}
	if len(last.Tools) != 0 || last.Messages[0].Content != systemPrompt(ModeGuided) {
		t.Fatal("a report paragraph is not a guided question")
	}
	log, err := w.ai.Log(ctx, 10)
	if err != nil || log.Count != 2 || log.Entries[0].Source != LogReport || log.Entries[0].ConversationID != "" {
		t.Fatalf("got %+v, %v", log, err)
	}
	// A redacted report keeps the stand-in names, in each format.
	red, err := rs.Create(ctx, reports.Options{AI: true, Redact: true, Format: domain.ReportMarkdown})
	if err != nil {
		t.Fatal(err)
	}
	md := download(t, rs, red.ID)
	if !strings.Contains(md, "account-1 changed") || strings.Contains(md, "prod-main") {
		t.Fatal("the redacted report lost the stand-in name")
	}
	if !strings.Contains(md, `\<script\>`) || !strings.Contains(md, `\[x\]`) || !strings.Contains(md, `http\://evil`) {
		t.Fatal("the Markdown report does not escape the AI text")
	}
	js, err := rs.Create(ctx, reports.Options{AI: true, Format: domain.ReportJSON})
	if err != nil {
		t.Fatal(err)
	}
	if out := download(t, rs, js.ID); !strings.Contains(out, `"ai": [`) {
		t.Fatal("the JSON report has no AI text")
	}
	if _, err := rs.Create(ctx, reports.Options{AI: true, Format: domain.ReportCSV}); !isKind(err, domain.KindInvalid) {
		t.Fatalf("a CSV report with AI text: got %v", err)
	}
}

func TestReportAIProviderFailureStoresNothing(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	fake.Push(aitest.Status(500))
	rs := w.reports()
	_, err := rs.Create(ctx, reports.Options{AI: true})
	e, ok := domain.AsError(err)
	if !ok || e.Kind != domain.KindUpstream || e.Fix != "Export without AI explanations, or test the model in Settings." {
		t.Fatalf("got %v", err)
	}
	if reportCount(t, rs) != 0 {
		t.Fatal("a failed export stored a report")
	}
	// An answer that is not valid leaves the paragraph out and says why.
	fake.Repeat = &aitest.Step{Content: "not json"}
	r, err := rs.Create(ctx, reports.Options{AI: true})
	if err != nil {
		t.Fatal(err)
	}
	var snap reports.Snapshot
	if err := json.Unmarshal(r.Snapshot, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.AI[0].Text != "" || !strings.Contains(snap.AI[0].LeftOut, "did not return a valid answer") {
		t.Fatalf("got %+v", snap.AI[0])
	}
	if !strings.Contains(download(t, rs, r.ID), "did not return a valid answer") {
		t.Fatal("the report does not say why it has no AI explanation")
	}
}

func TestReportAINeedsReadyAssistantAndConsent(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	rs := w.reports()
	if _, err := rs.Create(ctx, reports.Options{AI: true}); !isKind(err, domain.KindConflict) {
		t.Fatalf("AI off: got %v", err)
	}
	if _, err := rs.Create(ctx, reports.Options{}); err != nil {
		t.Fatalf("AI off breaks a report with no AI text: %v", err)
	}
	fake, endpoint := hostedFake(t, w)
	w.configure(t, fake, aitest.GuidedTest(), func(s *AssistantSettings) { s.Endpoint = endpoint })
	_, err := rs.Create(ctx, reports.Options{AI: true})
	if e, ok := domain.AsError(err); !ok || e.Type != "consent-required" {
		t.Fatalf("got %v", err)
	}
	fake.Repeat = &aiParagraph
	if _, err := rs.Create(ctx, reports.Options{AI: true, AcceptProvider: true}); err != nil {
		t.Fatal(err)
	}
}
