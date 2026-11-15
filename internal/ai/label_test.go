package ai

import (
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/ai/aitest"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// A service name before the word "account" names an account, so it is no service filter.
func TestServiceNameBeforeAccountIsNoFilter(t *testing.T) {
	services := []string{"Storage", "Object Storage"}
	ref := domain.MustDate("2026-10-31")
	for q, want := range map[string]string{
		"Why did the storage account cost rise in October?":     "",
		"Why did our Storage accounts cost more?":               "",
		"Why did Storage cost rise in October?":                 "Storage",
		"Did Object Storage and the storage account cost more?": "Object Storage",
	} {
		p := params(q, ref, services, nil, DefaultSettings(), nil)
		var got []string
		for _, f := range p.filters {
			if f.Dimension == string(domain.DimensionService) {
				got = append(got, f.Values...)
			}
		}
		if strings.Join(got, ",") != want {
			t.Errorf("%q: got service filter %v, want %q", q, got, want)
		}
	}
}

// A total of a scope names the scope in its evidence label, so the label does not look like the total of all cost.
func TestEvidenceLabelNamesTheScope(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	fake.Push(aitest.Step{Reply: func([]byte) aitest.Step { return aitest.Text(aitest.Answer("Object Storage cost changed.", "E1")) }})
	res, _ := w.ask(t, AskRequest{Question: "Why did Object Storage cost increase?"})
	if res.Status != AnswerAnswered || len(res.Evidence) == 0 {
		t.Fatalf("got %+v", res)
	}
	if label := res.Evidence[0].Label; !strings.HasPrefix(label, "Object Storage cost, ") {
		t.Fatalf("got label %q, want the name of the scope", label)
	}
	for _, e := range res.Evidence {
		if strings.HasPrefix(e.Label, "Total cost") {
			t.Fatalf("a total of the scope has the label %q", e.Label)
		}
	}
}
