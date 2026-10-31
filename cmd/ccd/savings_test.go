package main

import (
	"context"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/api"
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
		!strings.Contains(out, "Potential savings: 458.30–1,148.60 USD a month.") || !strings.Contains(out, "Potential savings: 76.71–153.42 EUR a month.") {
		t.Fatalf("got %v: %s", err, out)
	}
	// The expected savings of the GPU findings are 321.45 USD. An anomaly never matches a savings condition.
	if _, err := cli("findings", "--fail-on", "savings>=300"); exitCode(err) != exitFailOn {
		t.Fatalf("--fail-on savings: got %v", err)
	}
	if _, err := cli("findings", "--fail-on", "savings>=400"); err != nil {
		t.Fatalf("--fail-on savings with no match: got %v", err)
	}
	list := decodeJSON[api.FindingList](t, must(t)(cli("findings", "--json")))
	key := ""
	for _, f := range list.Findings {
		if f.RuleID == "optimize.log_retention" {
			key = f.Key
		}
	}
	out, err = cli("findings", "show", key)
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
	if _, err := cli("prices", "delete", "1"); err == nil || !strings.Contains(err.Error(), `Run "ccd prices list" to see the IDs`) {
		t.Fatalf("an unknown ID: got %v", err)
	}
}
