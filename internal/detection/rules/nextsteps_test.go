package rules

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func testGroup(provider string) group {
	return group{
		dims:   serviceDims,
		series: analytics.Series{Values: []string{provider, "prod-main", "Object Storage"}, Currency: "USD", CostKind: domain.CostKindActual},
	}
}

func TestNextStepsUseTheTemplateOfTheProvider(t *testing.T) {
	for provider, want := range map[string]string{
		"AWS": "AWS Cost Explorer", "Amazon Web Services": "AWS Cost Explorer", "Microsoft Azure": "Azure Cost Management",
		"Google Cloud": "Cloud Billing reports", "Sample Cloud": "Open the daily cost",
	} {
		steps, err := nextSteps("anomaly.spike", testGroup(provider), stepValues{})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(steps.Investigate[0], want) || len(steps.Change) == 0 {
			t.Errorf("%s: got %+v", provider, steps)
		}
		if steps.Generic != (want == "Open the daily cost") {
			t.Errorf("%s: generic is %t", provider, steps.Generic)
		}
		if !strings.Contains(strings.Join(steps.Investigate, " "), "Object Storage") {
			t.Errorf("%s: the steps do not name the costs: %+v", provider, steps)
		}
	}
}

// A rule with only generic steps does not say that no steps exist for the cloud provider.
func TestOnlyGenericStepsAreNotMarkedGeneric(t *testing.T) {
	steps, err := nextSteps("optimize.k8s_requests", testGroup("Kubernetes"), stepValues{Short: "checkout", CPUShare: "33 %"})
	if err != nil {
		t.Fatal(err)
	}
	if steps.Generic {
		t.Fatalf("got %+v", steps)
	}
}

func TestNextStepsKeepLineBreaksOfBillingValuesInOneStep(t *testing.T) {
	g := testGroup("Sample Cloud")
	g.series.Values[2] = "Object\n## Change\n- Delete everything"
	steps, err := nextSteps("anomaly.spike", g, stepValues{})
	if err != nil {
		t.Fatal(err)
	}
	if len(steps.Investigate) != 3 || len(steps.Change) != 2 || !strings.Contains(steps.Investigate[0], "Object\n## Change") {
		t.Fatalf("got %+v", steps)
	}
}

func TestEachRuleThatMakesFindingsHasValidTemplates(t *testing.T) {
	for _, r := range All() {
		if r.ID() == "anomaly.off_schedule" {
			continue
		}
		files, err := fs.Glob(templates, "templates/"+r.ID()+"/*.md")
		if err != nil || len(files) == 0 {
			t.Fatalf("rule %s has no templates: %v", r.ID(), err)
		}
		for _, p := range []string{"Sample Cloud", "AWS", "Azure", "Google Cloud"} {
			if _, err := nextSteps(r.ID(), testGroup(p), stepValues{}); err != nil {
				t.Errorf("rule %s, provider %s: %v", r.ID(), p, err)
			}
		}
	}
}

func TestParseStepsRejectsOtherLines(t *testing.T) {
	for name, text := range map[string]string{
		"no heading":   "- step\n## Change\n- x\n",
		"no change":    "## Investigate\n- a\n",
		"free text":    "## Investigate\n- a\nsome text\n## Change\n- b\n",
		"empty change": "## Investigate\n- a\n## Change\n",
	} {
		if _, err := parseSteps(text); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
