package main

import (
	"context"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestSavingsInTheCLI(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }
	if _, err := cli("sample"); err != nil {
		t.Fatal(err)
	}
	out, err := cli("findings")
	if err != nil || !strings.Contains(out, "160.72–401.81 USD a month, potential") ||
		!strings.Contains(out, "Potential savings: 506.51–1,258.18 USD a month. Node and workload savings can overlap.") || !strings.Contains(out, "Potential savings: 76.71–153.42 EUR a month.") {
		t.Fatalf("got %v: %s", err, out)
	}
	// The expected savings of the GPU findings are 321.45 USD when rounded. An anomaly never matches a savings condition.
	for _, cond := range []string{"savings>=300 USD", "savings>=321.45 usd", "savings<=321.45 USD", "savings>321.44 USD"} {
		if _, err := cli("findings", "--fail-on", cond); exitCode(err) != exitFailOn {
			t.Fatalf("--fail-on %q: got %v", cond, err)
		}
	}
	// The EUR finding saves less than 300 EUR, and the USD findings do not count for EUR.
	for _, cond := range []string{"savings>=400 USD", "savings>=300 EUR"} {
		if _, err := cli("findings", "--fail-on", cond); err != nil {
			t.Fatalf("--fail-on %q with no match: got %v", cond, err)
		}
	}
	if _, err := cli("findings", "--fail-on", "savings>=300"); exitCode(err) != exitUsage {
		t.Fatalf("--fail-on savings with no currency: got %v", err)
	}
	if _, err := cli("findings", "--fail-on", "savings>=1 UDS"); exitCode(err) != exitUsage || !strings.Contains(err.Error(), "No finding is in UDS. The findings use USD, EUR") {
		t.Fatalf("--fail-on savings in a currency that no finding uses: got %v", err)
	}
	// One match says "matches".
	if _, err := cli("findings", "--fail-on", "savings>=100 EUR"); exitCode(err) != exitFailOn || !strings.HasPrefix(err.Error(), "1 finding matches") {
		t.Fatalf("--fail-on with one match: got %v", err)
	}
	list := decodeJSON[api.FindingList](t, must(t)(cli("findings", "--json")))
	key := ""
	for _, f := range list.Findings {
		if f.RuleID == "optimize.log_retention" {
			key = f.Key
		}
	}
	if _, err := cli("findings", "show", "3"); exitCode(err) != exitUsage || !strings.Contains(err.Error(), "Use the key from the KEY column") {
		t.Fatalf("a number of the list: got %v", err)
	}
	out, err = cli("findings", "show", key)
	if err != nil || !strings.Contains(out, "Scope: cloud provider is ") || !strings.Contains(out, ", account is ") {
		t.Fatalf("the scope does not use the words of the page: %v\n%s", err, out)
	}
	for _, want := range []string{"Potential savings: 39.77–167.62 USD a month, expected 79.54 USD", "How we estimated this",
		"avoidable_expected =", "Keep logs for", "90 days", "Default", "Observed", "Price: from your bill"} {
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("findings show has no %q: %v\n%s", want, err, out)
		}
	}

	if out, err := cli("prices"); err != nil || !strings.Contains(out, "No prices yet.") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := cli("prices", "add", "--provider", "Sample Cloud", "--sku", "vm-standard-2", "--unit", "Hours", "--amount", "0", "--currency", "USD"); exitCode(err) != exitUsage {
		t.Fatalf("an amount of 0: got %v", err)
	}
	out, err = cli("prices", "add", "--provider", "Sample Cloud", "--sku", "vm-standard-2", "--unit", "Hours", "--amount", "0.1150", "--currency", "USD")
	if err != nil || !strings.HasPrefix(out, "Added the price ") {
		t.Fatalf("got %v: %s", err, out)
	}
	id := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(out), "Added the price "), ".")
	if out, err := cli("prices", "list"); err != nil || !strings.Contains(out, "vm-standard-2") || !strings.Contains(out, "0.1150 USD") {
		t.Fatalf("got %v: %s", err, out)
	}
	if out, err := cli("prices", "delete", id); err != nil || !strings.Contains(out, "Deleted the price.") {
		t.Fatalf("got %v: %s", err, out)
	}
}

func must(t *testing.T) func(string, error) string {
	return func(out string, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
}

// A value with more lines keeps its lines in the evidence table of "ccd ask".
func TestAskEvidenceKeepsTheLinesOfAFormula(t *testing.T) {
	var b strings.Builder
	printAnswer(&b, api.AnswerResult{Evidence: []ai.Evidence{{ID: "E1", Label: "Savings formula", Value: "baseline_cost = 1.00 USD\navoidable_expected = 1.00 USD"}}})
	if !strings.Contains(b.String(), "baseline_cost = 1.00 USD\n") || !strings.Contains(b.String(), "avoidable_expected = 1.00 USD") {
		t.Fatalf("got %q", b.String())
	}
}

func TestPriceCommandErrorsAndFormat(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }
	if _, err := cli("sample"); err != nil {
		t.Fatal(err)
	}
	add := []string{"prices", "add", "--provider", "Sample Cloud", "--sku", "vm-standard-2", "--unit", "Hours", "--currency", "USD"}
	_, err := cli(append(add, "--amount", "abc")...)
	if exitCode(err) != exitUsage || !strings.HasPrefix(err.Error(), "--amount must be") {
		t.Fatalf("a bad amount: got %v", err)
	}
	_, err = cli("prices", "add", "--provider", "Sample Cloud", "--sku", "vm-standard-2", "--unit", "Hours", "--amount", "1", "--currency", "us")
	if exitCode(err) != exitUsage || !strings.HasPrefix(err.Error(), "--currency must be") {
		t.Fatalf("a bad currency: got %v", err)
	}
	if _, err := cli(append(add, "--amount", "0.115")...); err != nil {
		t.Fatal(err)
	}
	if out, err := cli("prices", "list"); err != nil || !strings.Contains(out, "0.1150 USD") {
		t.Fatalf("got %v: %s", err, out)
	}
	if _, err := cli("prices", "delete", "1"); exitCode(err) != exitUsage || !strings.Contains(err.Error(), `Run "ccd prices list" to see the IDs`) {
		t.Fatalf("an unknown ID: got %v", err)
	}
	// A second price with the same key names the price that exists and the commands that replace it.
	list := decodeJSON[api.PriceList](t, must(t)(cli("prices", "--json")))
	_, err = cli(append(add, "--amount", "0.2")...)
	if exitCode(err) != exitUsage || !strings.Contains(err.Error(), `Delete it with "ccd prices delete `+list.Prices[0].ID+`", then add it again`) {
		t.Fatalf("a second price: got %v", err)
	}
}

func TestRulesShowTheStateOfTheKubernetesRule(t *testing.T) {
	ws := t.TempDir()
	out, err := run(t, context.Background(), "rules", "--workspace", ws)
	if err != nil || !strings.Contains(out, "optimize.k8s_requests (Kubernetes requests, on): ") || !strings.Contains(out, "optimize.oversized (Oversized instances, on): ") {
		t.Fatalf("got %v: %s", err, out)
	}
}

func TestFindingTextsUseTheWordsOfThePage(t *testing.T) {
	n := func(v string) *domain.Decimal { d := domain.MustDecimal(v); return &d }
	for _, c := range []struct {
		value domain.ObservedValue
		want  string
	}{
		{domain.ObservedValue{Number: n("5100000000000"), Unit: "bytes"}, "5.1 TB"},
		{domain.ObservedValue{Number: n("1234567.0000000000"), Unit: "tokens"}, "1,234,567 tokens"},
		{domain.ObservedValue{Number: n("0.23"), Unit: "USD per hour"}, "0.2300 USD per hour"},
		{domain.ObservedValue{Number: n("18.5"), Unit: "%"}, "18.5 %"},
		{domain.ObservedValue{Text: "22 points below the limit"}, "22 points below the limit"},
		// Tags are pairs, so a comma inside a value shows with no escape characters.
		{domain.ObservedValue{Tags: []domain.Tag{{Key: "env", Value: "prod"}, {Key: "owner", Value: "x, team=evil"}}}, "env=prod, owner=x, team=evil"},
	} {
		if got := observedText(c.value); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	for _, c := range []struct {
		entry api.FindingHistoryEntry
		want  string
	}{
		{api.FindingHistoryEntry{Run: &api.FindingRunChange{RunID: 14, Kind: domain.EventFound}}, "Found by analysis run 14"},
		{api.FindingHistoryEntry{Run: &api.FindingRunChange{RunID: 17, Kind: domain.EventNoLongerDetected}}, "No longer detected by analysis run 17"},
		{api.FindingHistoryEntry{Run: &api.FindingRunChange{RunID: 18, Kind: domain.EventDetectedAgain}}, "Detected again by analysis run 18"},
		{api.FindingHistoryEntry{Run: &api.FindingRunChange{RunID: 21, Kind: domain.EventMeasured, Note: "Measured savings: 12.00 USD a month."}},
			"Analysis run 21: Measured savings: 12.00 USD a month."},
		{api.FindingHistoryEntry{Review: &api.ReviewEvent{Action: domain.ActionDismiss, Reason: domain.DismissNotRelevant}}, "Dismissed: not relevant"},
	} {
		if got := historyText(c.entry); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}
