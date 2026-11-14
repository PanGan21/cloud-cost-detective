package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/spf13/cobra"
)

func TestImportOfAMetricsFileAsABillSuggestsTheKind(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "prom.csv")
	text := "instance,timestamp,metric,value\ni-1,2026-09-01T00:00:00Z,cpu_utilization_pct,5\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, ctx, "import", path, "--workspace", ws)
	if exitCode(err) != exitData || !strings.Contains(err.Error(), "Run the command again with --kind metrics") {
		t.Fatalf("got %v", err)
	}
	// The next run continues the same import, so no cancelled attempt stays.
	if _, err := run(t, ctx, "import", path, "--workspace", ws, "--kind", "metrics"); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "imports", "--workspace", ws, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var list api.ImportList
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Imports) != 1 || list.Imports[0].State != domain.ImportCommitted || list.Imports[0].Kind != domain.KindMetrics {
		t.Fatalf("got %+v", list.Imports)
	}
}

func TestImportsShowGivesTheSamplesAndTheProblemRows(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m.csv")
	text := "ResourceId,Timestamp,MetricName,Value,Unit\n" +
		"i-1,2026-09-01T00:00:00Z,cpu_utilization_pct,5,percent\ni-1,2026-09-01T01:00:00Z,cpu_utilization_pct,2e15,percent\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "import", path, "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "imports", "--workspace", ws, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var list api.ImportList
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "imports", "show", list.Imports[0].ID, "--workspace", ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Samples: 1 new, 0 already in the workspace, 1 rejected",
		"Samples for each metric:",
		"1 sample has an error. The value is too large.",
		"The import skips it.",
		"ROW  RESOURCE  TIME",
		"2e15",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output has no %q:\n%s", want, out)
		}
	}
}

func TestImportWithTheWrongKindSuggestsTheRightOne(t *testing.T) {
	ws := t.TempDir()
	path := filepath.Join(t.TempDir(), "m.csv")
	if err := os.WriteFile(path, []byte("ResourceId,Timestamp,MetricName,Value,Unit\ni-1,2026-09-01T00:00:00Z,cpu_utilization_pct,5,percent\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, context.Background(), "import", path, "--workspace", ws, "--kind", "billing")
	if exitCode(err) != exitData || !strings.Contains(err.Error(), "Run the command again with --kind metrics") || strings.Contains(err.Error(), "metrics format") {
		t.Fatalf("got %v", err)
	}
}

func TestMissingImportNamesTheListOfIDs(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	for _, args := range [][]string{{"imports", "show", "1"}, {"imports", "delete", "1"}} {
		_, err := run(t, ctx, append(args, "--workspace", ws)...)
		if exitCode(err) != exitData || !strings.HasSuffix(err.Error(), `Run "ccd imports" to see the IDs.`) || strings.Contains(err.Error(), "address") {
			t.Errorf("%v: got %v", args, err)
		}
	}
}

func TestImportTextsOfConnectionMonths(t *testing.T) {
	sep := domain.MustDate("2026-09-01")
	d := api.ImportDetail{}
	d.Partitions = []api.SourcePartition{
		{Provider: "AWS", BillingAccountID: "111122223333", BillingPeriodStart: sep, RowsNew: 3, ConnectionName: "AWS billing", ConnectionKind: storage.HolderBillingConnection},
		{Provider: "AWS", BillingAccountID: "222233334444", BillingPeriodStart: sep, RowsNew: 1, ConnectionName: "AWS cost totals", ConnectionKind: storage.HolderQuickStart},
		{Provider: "AWS", BillingAccountID: "333344445555", BillingPeriodStart: sep, RowsNew: 1, ConnectionName: "AWS cost totals", ConnectionKind: storage.HolderQuickStart},
	}
	err := choiceNeeded(d)
	want := "September 2026 of account 111122223333 comes from the connection AWS billing. Run the command again with --on-conflict replace, skip, or cancel"
	if exitCode(err) != exitData || err.Error() != want {
		t.Fatalf("got %v", err)
	}
	if got := totalsLines(d); len(got) != 1 || got[0] != "September 2026 replaces the totals of the quick start AWS cost totals." {
		t.Fatalf("got %q", got)
	}
	if err := choiceNeeded(api.ImportDetail{}); err != nil {
		t.Fatalf("no choice needed: %v", err)
	}
}

func TestSkipResultSaysWhatTheImportWrote(t *testing.T) {
	sep := domain.MustDate("2026-09-01")
	d := api.ImportDetail{}
	d.SourceName, d.State, d.Kind = "billing-sep.csv", domain.ImportCommitted, domain.KindBilling
	d.ConflictChoice, d.RowsNew, d.RowsDuplicate, d.RowsConflict, d.RowsSkipped = api.StoredConflictChoice(domain.ConflictSkip), 1, 2, 1, 4
	d.Partitions = []api.SourcePartition{
		{Provider: "AWS", BillingAccountID: "111122223333", BillingPeriodStart: sep, RowsNew: 1, RowsDuplicate: 2, RowsConflict: 1,
			ConnectionName: "AWS billing", ConnectionKind: storage.HolderBillingConnection},
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	printImportResult(cmd, d, true)
	want := "Imported billing-sep.csv: 0 rows, 4 skipped, 0 rejected.\n" +
		"The tool kept the data of the connection AWS billing for September 2026 of account 111122223333.\n"
	if out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}

func TestImportAgainAfterASkipAndDeleteTexts(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "billing.csv")
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n2026-09-01,1.25,USD,Compute,aws,a1\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, ctx, "import", file, "--workspace", ws); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(text, "1.25", "2.00", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "import", file, "--workspace", ws, "--on-conflict", "skip", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var skipped api.ImportDetail
	if err := json.Unmarshal([]byte(out), &skipped); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "import", file, "--workspace", ws, "--on-conflict", "replace", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var replaced api.ImportDetail
	if err := json.Unmarshal([]byte(out), &replaced); err != nil {
		t.Fatal(err)
	}
	if replaced.ID == skipped.ID || replaced.SupersededRecords != 1 {
		t.Fatalf("the import after the skip: got %+v", replaced.ImportSummary)
	}
	if out, err := run(t, ctx, "imports", "delete", skipped.ID, "--workspace", ws); err != nil || out != "Deleted import "+skipped.ID+".\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	if out, err := run(t, ctx, "imports", "delete", replaced.ID, "--workspace", ws); err != nil || !strings.HasSuffix(out, "Records that it replaced are active again.\n") {
		t.Fatalf("got %v: %q", err, out)
	}
}
