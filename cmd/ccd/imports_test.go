package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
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

func TestImportTextsOfAFetch(t *testing.T) {
	sep := domain.MustDate("2026-09-01")
	started := time.Date(2026, 11, 14, 9, 0, 0, 0, time.UTC)
	d := api.ImportDetail{}
	d.ConnectionID, d.ConnectionName, d.FetchStartedAt = "c1", "AWS billing", &started
	d.Partitions = []api.SourcePartition{{Provider: "AWS", BillingAccountID: "111122223333", BillingPeriodStart: sep, Replaced: true}}
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Connection: AWS billing", "Fetch: 2026-11-14 10:00 CET", "Month: September 2026"}
	if got := originLines(d, zone); !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	if got := partitionText(d.Partitions[0]); got != "AWS, account 111122223333, September 2026, replaced" {
		t.Fatalf("got %q", got)
	}

	d.RecordCount, d.SupersededRecords = 3, 2
	if got := nextFetchNote(d, connectors.GroupBilling); got != "The next fetch reads September 2026 again only when the export of that month changes." {
		t.Fatalf("restored month: %q", got)
	}
	if got := nextFetchNote(d, connectors.GroupQuickStart); got != "The next fetch reads September 2026 again only when it is the current month or the month before it." {
		t.Fatalf("quick start: %q", got)
	}
	if got := nextFetchNote(d, connectors.GroupUsage); got != "The next fetch does not read these days again." {
		t.Fatalf("usage: %q", got)
	}

	d.State = domain.ImportDeleted
	d.Events = []api.ImportEvent{{ToState: domain.ImportCommitted}, {ToState: domain.ImportDeleted, Note: "Replaced by a later fetch"}}
	if got := stateText(d); got != "deleted. Replaced by a later fetch." {
		t.Fatalf("got %q", got)
	}
	d.Events[1].Note = userDeleteNote
	if got := stateText(d); got != "deleted. You deleted it." {
		t.Fatalf("got %q", got)
	}
}

func TestImportsListOfAConnection(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	isolateCloud(t)
	ws := t.TempDir()
	ctx := context.Background()
	cli := func(args ...string) (string, error) { return run(t, ctx, append(args, "--workspace", ws)...) }
	file := filepath.Join(t.TempDir(), "billing.csv")
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n2026-09-01,1.25,USD,Compute,aws,a1\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cli("import", file); err != nil {
		t.Fatal(err)
	}
	out, err := cli("imports", "list")
	if err != nil || !regexp.MustCompile(`\d\d:\d\d [A-Za-z0-9+-]+ +committed`).MatchString(out) {
		t.Fatalf("the time has no zone: %v: %s", err, out)
	}
	if _, err := cli("connections", "add", "aws_export", "--name", "AWS billing"); exitCode(err) != exitConnection {
		t.Fatalf("got %v", err)
	}
	if out, err := cli("imports", "list", "--connection", "aws billing"); err != nil || out != "The connection AWS billing has no imports yet. Run \"ccd fetch 'AWS billing'\".\n" {
		t.Fatalf("got %v: %q", err, out)
	}
	if _, err := cli("imports", "--connection", "Nope"); err == nil || !strings.Contains(err.Error(), `No connection has the name "Nope"`) {
		t.Fatalf("got %v", err)
	}
}

func TestImportsListShowsAReplacedImport(t *testing.T) {
	i := api.ImportSummary{State: domain.ImportCommitted}
	if got := listState(i); got != "committed" {
		t.Fatalf("got %q", got)
	}
	i.Replaced = true
	if got := listState(i); got != "replaced" {
		t.Fatalf("got %q", got)
	}
}

// The fetch writes the files of its imports, so the example rows name the month, not a file and a row number.
func TestProblemRowsOfAFetchNameTheMonth(t *testing.T) {
	p := api.ValidationProblem{Level: domain.LevelError, Message: "The cost is not a number.", RowCount: 2,
		Examples: []api.ProblemExample{{SourceFile: "part-1.csv", SourceRow: 7, ChargeDate: "2026-09-03", Service: "EC2", Cost: "x"}}}
	var out bytes.Buffer
	if err := printProblem(&out, domain.KindBilling, p, "September 2026"); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "a row of September 2026  2026-09-03") || strings.Contains(got, "part-1.csv") || strings.Contains(got, " 7 ") {
		t.Fatalf("got:\n%s", got)
	}
	out.Reset()
	if err := printProblem(&out, domain.KindBilling, p, ""); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "part-1.csv  7") {
		t.Fatalf("a file of the user keeps its row numbers, got:\n%s", got)
	}
}

// A format that no profile reads fails at once, before the questions about --provider and --account.
func TestImportOfAnUnknownFormatSaysSoFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oci.csv")
	text := "lineItem/intervalUsageStart,product/service,cost/myCost,cost/currencyCode\n2023-11-13T10:00Z,DATABASE,0.0122,USD\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, context.Background(), "import", path, "--workspace", t.TempDir())
	if exitCode(err) != exitData || !strings.Contains(err.Error(), "The mapping cannot read this file: field ChargePeriodStart has no mapping") ||
		!strings.Contains(err.Error(), "--mapping") || strings.Contains(err.Error(), "--provider") {
		t.Fatalf("got %v", err)
	}
}

// An import with more rows with errors than valid rows does not commit the valid rows silently.
func TestImportWithMostRowsRejectedImportsNothing(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bill.csv")
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n" +
		"2026-09-01,1,USD,Compute,aws,a1\n09/02/2026,2,USD,Compute,aws,a1\n09/03/2026,3,USD,Compute,aws,a1\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, ctx, "import", path, "--workspace", ws)
	if exitCode(err) != exitData || !strings.Contains(err.Error(), "2 of 3 rows have errors, so the tool imported nothing.") {
		t.Fatalf("got %v", err)
	}
	out, err := run(t, ctx, "imports", "--workspace", ws, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var list api.ImportList
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Imports) != 1 || list.Imports[0].State != domain.ImportCancelled {
		t.Fatalf("got %+v", list.Imports)
	}
}

func TestImportsShowNamesTheProfileAndTheNotesOfTheFile(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bill.csv")
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,SubAccountId\n" +
		"2026-09-01,1,USD,Compute,aws,a1,\n2026-09-02,2,USD,Compute,aws,a1,\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, ctx, "import", path, "--workspace", ws, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var d api.ImportDetail
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, ctx, "imports", "show", d.ID, "--workspace", ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Mapping profile: Generic FOCUS\n",
		"  Charge category is not in the file. The tool treats positive amounts as usage and negative amounts as adjustments.\n",
		"  Sub-account is empty in this file.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "rows have a warning") {
		t.Errorf("a note of the file has no rows:\n%s", out)
	}
}
