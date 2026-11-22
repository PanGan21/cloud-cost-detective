package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func decodeJSON[T any](t *testing.T, out string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return v
}

func TestFindingsCommandsInDirectMode(t *testing.T) {
	pluginHome(t) // the plugins of the user's own home would add rules
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }
	if _, err := cli("findings"); err != nil {
		t.Fatalf("an empty workspace has no findings, not an error: %v", err)
	}
	if _, err := cli("analyze"); exitCode(err) != exitData {
		t.Fatalf("analyze of an empty workspace: got %v, want a data error", err)
	}
	if _, err := cli("sample"); err != nil {
		t.Fatal(err)
	}

	// The sample import starts an analysis run, and the command waits for it.
	out, err := cli("findings", "--json")
	if err != nil {
		t.Fatal(err)
	}
	list := decodeJSON[api.FindingList](t, out)
	// 4 anomaly findings and 8 optimization findings (section 7.1).
	if list.Total != 12 {
		t.Fatalf("got %d findings, want 12", list.Total)
	}
	out, err = cli("findings")
	if err != nil || !strings.Contains(out, "Data Transfer cost in prod-main spiked on Aug 26") || !strings.Contains(out, "one-time") ||
		!strings.Contains(out, "a month if it continues") || !strings.Contains(out, "more each month than 6 weeks ago") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := cli("findings", "--fail-on", "confidence>=high and impact>=100"); exitCode(err) != exitFailOn {
		t.Fatalf("--fail-on: got %v, want exit code 10", err)
	}
	if _, err := cli("findings", "--fail-on", "impact>=100000"); err != nil {
		t.Fatalf("--fail-on with no match: got %v", err)
	}
	if _, err := cli("findings", "--status", "closed"); exitCode(err) != exitUsage {
		t.Fatalf("unknown status: got %v", err)
	}

	key := list.Findings[0].Key
	out, err = cli("findings", "show", key)
	if err != nil || !strings.Contains(out, list.Findings[0].Title) || !strings.Contains(out, "\nEvidence\nE1") || !strings.Contains(out, "\nHistory\n") {
		t.Fatalf("findings show: got %v: %s", err, out)
	}
	if _, err := cli("review", key); exitCode(err) != exitUsage || !strings.Contains(err.Error(), "Name a finding key and an action") {
		t.Fatalf("review with no action: got %v", err)
	}
	if _, err := cli("review", key, "dismiss", "not_relevant", "--suppress", "30_days"); exitCode(err) != exitUsage ||
		!strings.Contains(err.Error(), "--suppress works only with the reason expected") {
		t.Fatalf("--suppress with not_relevant: got %v", err)
	}
	out, err = cli("review", key, "dismiss", "expected", "--suppress", "30_days")
	if err != nil || !strings.Contains(out, "stay hidden until 20") {
		t.Fatalf("dismissal as expected must say until when: got %v: %s", err, out)
	}
	if out, err := cli("review", key, "reopen"); err != nil || !strings.Contains(out, "open again") {
		t.Fatalf("reopen: got %v: %s", err, out)
	}
	out, err = cli("review", key, "dismiss", "expected", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if res := decodeJSON[api.ReviewResult](t, out); res.Event.SuppressionID == "" || res.Finding.Status != domain.ReviewDismissed {
		t.Fatalf("got %+v", res)
	}
	if _, err := cli("review", key, "dismiss", "expected"); exitCode(err) != exitData {
		t.Fatalf("second dismissal: got %v, want a data error", err)
	}
	if _, err := cli("review", key, "dismiss"); exitCode(err) != exitUsage {
		t.Fatalf("dismissal with no reason: got %v", err)
	}
	out, err = cli("findings", "--status", "dismissed", "--json")
	if err != nil || decodeJSON[api.FindingList](t, out).Total != 1 {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = cli("review", key, "undo")
	if err != nil || !strings.Contains(out, "open again") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := cli("review", key, "undo"); exitCode(err) != exitData {
		t.Fatalf("undo with nothing to undo: got %v", err)
	}

	if _, err := cli("rules", "set", "anomaly.spike", "min_z", "4"); err != nil {
		t.Fatal(err)
	}
	// A value out of range and an unknown parameter are both mistakes in the command.
	if _, err := cli("rules", "set", "anomaly.spike", "min_z", "0.1"); exitCode(err) != exitUsage {
		t.Fatalf("value out of range: got %v", err)
	}
	if _, err := cli("rules", "set", "anomaly.spike", "min_z", "lots"); exitCode(err) != exitUsage {
		t.Fatalf("value that is not a number: got %v", err)
	}
	// A negative value is a value, not a flag, so the rule gives its range.
	if _, err := cli("rules", "set", "anomaly.spike", "min_z", "-1"); exitCode(err) != exitUsage || strings.Contains(err.Error(), "flag") {
		t.Fatalf("negative value: got %v", err)
	}
	if _, err := cli("rules", "set", "anomaly.spike", "nope", "1"); exitCode(err) != exitUsage {
		t.Fatalf("unknown parameter: got %v", err)
	}
	out, err = cli("rules", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	rules := decodeJSON[api.RuleList](t, out)
	if rules.Rules[3].ID != "anomaly.spike" || rules.Rules[3].Params[0].Value.String() != "4" || rules.Rules[3].LastRun == nil {
		t.Fatalf("got %+v", rules.Rules[3])
	}
	out, err = cli("analyze", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if run := decodeJSON[api.AnalysisRun](t, out); run.ID != 3 || len(run.Rules) != 14 {
		t.Fatalf("got run %+v", run)
	}
	// The sample has 120 days of data, and the rules examine the 90 days of the lookback window.
	out, err = cli("analyze")
	if err != nil || !strings.Contains(out, "examined the 90 days from ") || !strings.Contains(out, "with 120 days of data in all") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = cli("rules", "set", "anomaly.spike", "min_z", "default")
	if err != nil || !strings.Contains(out, "Changed min_z of anomaly.spike to its default, 3.5.") {
		t.Fatalf("got %v: %s", err, out)
	}
	out, err = cli("rules")
	if err != nil || !strings.Contains(out, "anomaly.off_schedule (Spending outside working hours, on)") {
		t.Fatalf("got %v: %s", err, out)
	}
}

// --fail-on reads all pages of the list, not only the first page.
func TestFailOnChecksAllPages(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }
	if _, err := cli("sample"); err != nil {
		t.Fatal(err)
	}
	out, err := cli("findings", "--json")
	if err != nil {
		t.Fatal(err)
	}
	list := decodeJSON[api.FindingList](t, out)
	first, last := list.Findings[0], list.Findings[len(list.Findings)-1]
	if len(list.Findings) < 2 || first.Priority.CmpTo(last.Priority) <= 0 {
		t.Fatalf("the sample needs findings with different priorities: %+v", list.Findings)
	}
	page := findingsPage
	findingsPage = 1
	t.Cleanup(func() { findingsPage = page })
	if _, err := cli("findings", "--fail-on", "priority<="+last.Priority.String()); exitCode(err) != exitFailOn {
		t.Fatalf("got %v, want exit code 10", err)
	}
}

func TestParseFailOn(t *testing.T) {
	f := api.FindingSummary{
		Confidence: domain.ConfidenceMedium, Risk: domain.RiskLow,
		Impact: domain.MustMoney("150", "USD"), Priority: domain.MustDecimal("90"),
	}
	for text, want := range map[string]bool{
		"confidence>=medium":               true,
		"confidence>=high":                 false,
		"confidence>=high and impact>=100": false,
		"confidence>=low AND impact>=100":  true,
		"impact > 150":                     false,
		"impact<=150 and risk=low":         true,
		"priority>=90 and risk!=high":      true,
		"risk==medium":                     false,
	} {
		conds, err := parseFailOn(text)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		err = failOnError(conds, text, []api.FindingSummary{f})
		if got := err != nil; got != want {
			t.Errorf("%s: got match %t, want %t", text, got, want)
		}
		if err != nil && exitCode(err) != exitFailOn {
			t.Errorf("%s: got exit code %d", text, exitCode(err))
		}
	}
	for _, bad := range []string{"cost>=1", "confidence>=very", "impact>=lots", "impact", "savings>=100", "savings>=100 dollars", "impact>=100 USD"} {
		if _, err := parseFailOn(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestPrintReviewWhenTheSuppressionLookupFails(t *testing.T) {
	failing := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	c := &client{base: "http://" + directHost, host: directHost, http: &http.Client{Transport: handlerTransport{failing}}}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	var out bytes.Buffer
	cmd.SetOut(&out)
	res := api.ReviewResult{
		Event:   api.ReviewEvent{Action: domain.ActionDismiss, SuppressionID: "s1"},
		Finding: api.FindingDetail{FindingSummary: api.FindingSummary{Key: "F-1", Title: "A spike"}},
	}
	printReview(cmd, c, res)
	if got := out.String(); !strings.Contains(got, "Dismissed: A spike\nFuture findings of this rule for these costs stay hidden. ") || !strings.Contains(got, "ccd review F-1 undo") {
		t.Fatalf("got %s", got)
	}
}

func TestFindingTextsLoseTerminalEscapes(t *testing.T) {
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	summary := api.FindingSummary{Key: "F-1", Title: "Cost\x1b]0;owned\x07 of nat-1​"}
	printFinding(cmd, api.FindingDetail{FindingSummary: summary})
	if err := printFindings(cmd, api.FindingList{Findings: []api.FindingSummary{summary}}, domain.TabOpen, 0); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.ContainsAny(got, "\x1b\x07​") || !strings.Contains(got, "Cost]0;owned of nat-1") {
		t.Fatalf("got %q", got)
	}
}

func TestPrintRunNamesThePluginOfAFailedRule(t *testing.T) {
	answers := map[string]any{
		api.Prefix + "/rules": api.RuleList{Rules: []api.Rule{
			{ID: "custom.daily", Name: "Service daily cost", Plugin: "daily", PluginState: api.PluginOn},
			{ID: "custom.nat", Name: "NAT cost", Plugin: "nat", PluginState: api.PluginChanged},
		}},
		api.Prefix + "/findings": api.FindingList{},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(answers[r.URL.Path])
	})
	c := &client{base: "http://" + directHost, host: directHost, http: &http.Client{Transport: handlerTransport{handler}}}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	var out bytes.Buffer
	cmd.SetOut(&out)
	day := domain.Date{}
	run := api.AnalysisRun{ID: 3, ReferenceDate: &day, Rules: []api.RuleRun{
		{RuleID: "custom.daily", Status: domain.RuleFailed, Reason: "The rule stopped with an error."},
		{RuleID: "custom.nat", Status: domain.RuleTurnedOff, Reason: "The plugin files changed. Enable the plugin again in Settings > Plugins."},
	}}
	if err := printRun(cmd, c, run); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "\nFailed: Service daily cost (plugin daily). The rule stopped with an error.\n") ||
		!strings.Contains(got, "\nDid not run: NAT cost (plugin nat). The plugin files changed. Run ccd plugins enable nat.\n") {
		t.Fatalf("got:\n%s", got)
	}
}

func TestFindingScopeNamesAMissingValue(t *testing.T) {
	s := domain.Scope{Filters: []domain.Filter{
		{Dimension: domain.DimensionResource, Values: []string{""}},
		{Dimension: domain.Dimension("tag:env"), Missing: true},
	}, Currencies: []domain.Currency{"USD"}}
	if got := findingScopeText(s); got != "resource is (no resource ID), tag env is (no tag), currency is USD" {
		t.Fatalf("got %q", got)
	}
}

func TestFindingsListSaysHowToSeeTheNextPage(t *testing.T) {
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	list := api.FindingList{Findings: []api.FindingSummary{{Key: "F-1", Title: "A spike"}}, Total: 3}
	if err := printFindings(cmd, list, domain.TabOpen, 1); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !regexpLine(got, `^2\s+A spike`) || !strings.Contains(got, "The list shows findings 2 to 2 of 3. To see the next findings, add --offset 2.") {
		t.Fatalf("got %s", got)
	}
}
