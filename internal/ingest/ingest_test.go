package ingest

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func noProgress(int, string) {}

func newTestIngester(t testing.TB) (*Ingester, *storage.Store) {
	t.Helper()
	store, err := storage.OpenWorkspace(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return New(store), store
}

// receiveCSV receives a CSV file and accepts the proposed mapping with the time zone.
func receiveCSV(t *testing.T, in *Ingester, name, text, zone string) storage.Import {
	t.Helper()
	ctx := context.Background()
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, name, map[string][]byte{name: []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	if got.AlreadyImported {
		return got.Import
	}
	m := *got.Import.Mapping
	m.SourceTimeZone = zone
	if _, err := in.SetMapping(ctx, got.Import.ID, m, got.Import.MappingProfileID, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, noProgress); err != nil {
		t.Fatal(err)
	}
	imp, err := in.store.GetImport(ctx, got.Import.ID)
	if err != nil {
		t.Fatal(err)
	}
	return imp
}

// importCSV receives, validates, and commits a CSV file.
func importCSV(t *testing.T, in *Ingester, name, text string, choice domain.ConflictChoice) storage.Import {
	t.Helper()
	imp := receiveCSV(t, in, name, text, "UTC")
	if err := in.Commit(context.Background(), imp.ID, choice, noProgress); err != nil {
		t.Fatal(err)
	}
	imp, err := in.store.GetImport(context.Background(), imp.ID)
	if err != nil {
		t.Fatal(err)
	}
	return imp
}

func summary(t *testing.T, store *storage.Store, from, to string, m domain.Measure) map[string]string {
	t.Helper()
	period, err := domain.NewPeriod(domain.MustDate(from), domain.MustDate(to))
	if err != nil {
		t.Fatal(err)
	}
	res, err := analytics.New(store.DB()).Summary(context.Background(), analytics.SummaryRequest{
		QueryOptions: analytics.QueryOptions{Measure: m}, Period: period,
	})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, g := range res.Groups {
		out[string(g.Currency)+"/"+string(g.CostKind)] = g.Net.Amount.String()
	}
	return out
}

const header = "ChargePeriodStart,BilledCost,EffectiveCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ChargeCategory,SkuId,ConsumedQuantity,ConsumedUnit,Tags\n"

func TestImportGoldenTotals(t *testing.T) {
	in, store := newTestIngester(t)
	text := header +
		"2026-09-01,10.50,10.50,USD,Compute,aws,acct-1,usage,sku-a,10,Hrs,env=prod\n" +
		"2026-09-01,0.25,0.25,USD,DNS,aws,acct-1,usage,sku-b,1,Zones,\n" +
		"2026-09-02,-1.00,-1.00,USD,Compute,aws,acct-1,credit,sku-a,,,\n" +
		"2026-09-02,7.00,7.00,EUR,Compute,aws,acct-2,usage,sku-a,5,Hrs,env=dev\n" +
		"2026-09-03,not-a-number,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n"
	imp := importCSV(t, in, "golden.csv", text, "")
	if imp.State != domain.ImportCommitted || imp.RowsNew != 4 || imp.RowsRejected != 1 {
		t.Fatalf("got state %s, %d new, %d rejected", imp.State, imp.RowsNew, imp.RowsRejected)
	}
	got := summary(t, store, "2026-09-01", "2026-09-30", domain.MeasureEffective)
	want := map[string]string{"USD/actual": "9.7500000000", "EUR/actual": "7.0000000000"}
	if len(got) != len(want) || got["USD/actual"] != want["USD/actual"] || got["EUR/actual"] != want["EUR/actual"] {
		t.Fatalf("got %v, want %v", got, want)
	}
	rejected, err := os.ReadFile(in.RejectedRowsPath(imp.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rejected), "Cost is not a number") || !strings.Contains(string(rejected), ",6,") {
		t.Fatalf("rejected rows file: %s", rejected)
	}
	var example storage.ProblemExample
	for _, p := range imp.Validation.Problems {
		if p.Code == domain.ProblemAmountInvalid {
			example = p.Examples[0]
		}
	}
	wantExample := storage.ProblemExample{SourceFile: "golden.csv", SourceRow: 6, Value: "not-a-number", ChargeDate: "2026-09-03", Service: "Compute", Cost: "not-a-number"}
	if example != wantExample {
		t.Errorf("got example %+v, want %+v", example, wantExample)
	}
}

func TestPurchaseWithNoEffectiveCostStaysOnItsChargeDate(t *testing.T) {
	in, store := newTestIngester(t)
	text := "ChargePeriodStart,ChargePeriodEnd,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ChargeCategory\n" +
		"2026-09-01,2026-09-02,10,USD,Compute,aws,acc1,usage\n" +
		"2026-09-01,2026-10-01,300,USD,Compute,aws,acc1,purchase\n"
	importCSV(t, in, "purchase.csv", text, "")
	for _, m := range []domain.Measure{domain.MeasureEffective, domain.MeasureBilled} {
		if got := summary(t, store, "2026-09-01", "2026-09-01", m); got["USD/actual"] != "310.0000000000" {
			t.Errorf("%s on the charge date: got %v", m, got)
		}
		if got := summary(t, store, "2026-09-02", "2026-09-30", m); len(got) != 0 {
			t.Errorf("%s after the charge date: got %v, want no cost", m, got)
		}
	}
}

// receiveWithAccount receives a CSV file with no provider and account
// columns and sets one value of each for the import.
func receiveWithAccount(t *testing.T, in *Ingester, name, text, account string) storage.Import {
	t.Helper()
	ctx := context.Background()
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, name, map[string][]byte{name: []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	m := *got.Import.Mapping
	if _, err := in.SetMapping(ctx, got.Import.ID, m, "", ""); err == nil {
		t.Fatal("a mapping with no provider and no account was accepted")
	}
	m.Fields = append(slices.Clone(m.Fields),
		domain.FieldMapping{Field: domain.FieldProviderName, Constant: "aws"},
		domain.FieldMapping{Field: domain.FieldBillingAccountID, Constant: account})
	if _, err := in.SetMapping(ctx, got.Import.ID, m, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, noProgress); err != nil {
		t.Fatal(err)
	}
	return got.Import
}

func TestFilesOfTwoAccountsDoNotShareAPartition(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	x := receiveWithAccount(t, in, "account-x.csv", "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName\n"+
		"2026-09-01,10,USD,Compute\n2026-09-02,20,USD,Storage\n", "x")
	if err := in.Commit(ctx, x.ID, "", noProgress); err != nil {
		t.Fatal(err)
	}
	y := receiveWithAccount(t, in, "account-y.csv", "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName\n2026-09-01,11,USD,Compute\n", "y")
	if err := in.Commit(ctx, y.ID, domain.ConflictReplace, noProgress); err != nil {
		t.Fatal(err)
	}
	imp, err := store.GetImport(ctx, y.ID)
	if err != nil {
		t.Fatal(err)
	}
	if imp.RowsNew != 1 || imp.RowsConflict != 0 {
		t.Fatalf("got %d new, %d conflicts", imp.RowsNew, imp.RowsConflict)
	}
	if got := summary(t, store, "2026-09-01", "2026-09-30", domain.MeasureEffective); got["USD/actual"] != "41.0000000000" {
		t.Fatalf("got %v", got)
	}
}

func TestRowWithNoAccountIsRejected(t *testing.T) {
	in, _ := newTestIngester(t)
	text := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId\n" +
		"2026-09-01,1,USD,Compute,aws,acct-1\n2026-09-01,2,USD,Compute,aws,\n2026-09-01,3,USD,Compute,,acct-1\n"
	imp := receiveCSV(t, in, "accounts.csv", text, "UTC")
	if imp.RowsNew != 1 || imp.RowsRejected != 2 {
		t.Fatalf("got %d new, %d rejected", imp.RowsNew, imp.RowsRejected)
	}
}

func TestReimportOfSameFileIsAlreadyImported(t *testing.T) {
	in, _ := newTestIngester(t)
	text := header + "2026-09-01,1,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n"
	first := importCSV(t, in, "a.csv", text, "")
	got, err := in.ReceiveFiles(context.Background(), domain.InputUpload, "a.csv", map[string][]byte{"a.csv": []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	if !got.AlreadyImported || got.Import.ID != first.ID {
		t.Fatalf("got %+v, want the earlier import %s", got, first.ID)
	}
}

func TestReimportAfterASkipChoiceIsANewImport(t *testing.T) {
	in, _ := newTestIngester(t)
	ctx := context.Background()
	importCSV(t, in, "a.csv", header+"2026-09-01,1,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n", "")
	restated := header + "2026-09-01,2,2,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n"
	skipped := importCSV(t, in, "b.csv", restated, domain.ConflictSkip)
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, "b.csv", map[string][]byte{"b.csv": []byte(restated)})
	if err != nil {
		t.Fatal(err)
	}
	if got.AlreadyImported || got.Import.ID == skipped.ID {
		t.Fatalf("got %+v, want a new import after the skip choice", got)
	}
}

func TestReceivePathReadsAFolder(t *testing.T) {
	in, _ := newTestIngester(t)
	dir := t.TempDir()
	for name, text := range map[string]string{
		"sep/part-1.csv":   header + "2026-09-01,1,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n",
		"sep/part-2.csv":   header + "2026-09-02,2,2,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n",
		".hidden/skip.csv": header,
		"notes.txt":        "not billing data",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := in.ReceivePath(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	files := got.Import.Files
	if len(files) != 2 || files[0].Name != "sep/part-1.csv" || files[1].Name != "sep/part-2.csv" {
		t.Fatalf("got files %+v", files)
	}
	if len(got.Import.PreviewRows) != 2 {
		t.Fatalf("got %d preview rows, want 2", len(got.Import.PreviewRows))
	}
}

func TestReceivePathRejectsRelativeAndMissingPaths(t *testing.T) {
	in, _ := newTestIngester(t)
	for p, kind := range map[string]domain.ErrorKind{
		"billing.csv": domain.KindInvalid,
		filepath.Join(t.TempDir(), "missing.csv"): domain.KindNotFound,
	} {
		_, err := in.ReceivePath(context.Background(), p)
		e, ok := domain.AsError(err)
		if !ok || e.Kind != kind {
			t.Errorf("%s: got %v, want kind %d", p, err, kind)
		}
	}
}

func TestUploadOverTheLimitFails(t *testing.T) {
	in, _ := newTestIngester(t)
	body := strings.NewReader(header + strings.Repeat("2026-09-01,1,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n", 100))
	_, err := in.ReceiveUpload(context.Background(), "big.csv", body, 1000)
	if e, ok := domain.AsError(err); !ok || e.Kind != domain.KindTooLarge {
		t.Fatalf("got %v, want a too-large error", err)
	}
}

func TestReceiveRejectsFilesThatHoldNoBill(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string][]byte
		want  string
	}{
		"header only":   {map[string][]byte{"h.csv": []byte(header)}, "x has a header row but no data rows."},
		"binary":        {map[string][]byte{"b.csv": []byte("\x00\x01\x02not csv\xff\xfe\n1,2\n")}, "b.csv is not a text CSV file."},
		"control bytes": {map[string][]byte{"b.csv": []byte("\x01\x02\x7f\x1b,\x03x\n\x05,\x06\n")}, "b.csv is not a text CSV file."},
		"bad file in a folder": {
			map[string][]byte{"good.csv": []byte(header + "2026-09-01,1,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n"), "sep/bad.csv": {}},
			"sep/bad.csv is empty.",
		},
	} {
		in, _ := newTestIngester(t)
		_, err := in.ReceiveFiles(context.Background(), domain.InputPath, "x", c.files)
		if e, ok := domain.AsError(err); !ok || e.Detail != c.want {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}

func TestTheFlowUpdatesTheProfileThatItSaved(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	text := header + "2026-09-01,1,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n"
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, "a.csv", map[string][]byte{"a.csv": []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	m := *got.Import.Mapping
	first, err := in.SetMapping(ctx, got.Import.ID, m, "", "My export")
	if err != nil {
		t.Fatal(err)
	}
	// The same name alone does not update a profile.
	if _, err := in.SetMapping(ctx, got.Import.ID, m, first.MappingProfileID, "my EXPORT"); err == nil {
		t.Fatal("a second profile with the same name, in other case, was saved")
	}
	m.SourceTimeZone = "Europe/Berlin"
	second, err := in.SetMappingAndUpdateProfile(ctx, got.Import.ID, m, first.MappingProfileID, "My export")
	if err != nil {
		t.Fatal(err)
	}
	if second.MappingProfileID != first.MappingProfileID {
		t.Fatalf("got a new profile %s, want an update of %s", second.MappingProfileID, first.MappingProfileID)
	}
	p, err := store.GetProfile(ctx, first.MappingProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Mapping.SourceTimeZone != "Europe/Berlin" || p.Version != 2 {
		t.Fatalf("got time zone %q and version %d, want the update", p.Mapping.SourceTimeZone, p.Version)
	}
}

func TestCommitOfARunningImportSaysToWait(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	imp := receiveCSV(t, in, "a.csv", header+"2026-09-01,1,1,USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n", "UTC")
	if err := store.StartCommit(ctx, imp.ID); err != nil {
		t.Fatal(err)
	}
	e, ok := domain.AsError(in.CheckCommit(ctx, imp.ID, ""))
	if !ok || e.Kind != domain.KindConflict || e.Fix != "Wait until the import ends." {
		t.Fatalf("got %+v", e)
	}
}

func TestDeleteChangeMatchesTheDeletionAfterALaterReplacement(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	row := func(date, cost string) string {
		return date + "," + cost + "," + cost + ",USD,Compute,aws,acct-1,usage,sku-a,1,Hrs,\n"
	}
	importCSV(t, in, "a.csv", header+row("2026-08-01", "10")+row("2026-09-01", "20"), "")
	b := importCSV(t, in, "b.csv", header+row("2026-08-01", "11")+row("2026-09-01", "22"), domain.ConflictReplace)
	// C replaces B only in September.
	importCSV(t, in, "c.csv", header+row("2026-09-01", "25"), domain.ConflictReplace)

	before := summary(t, store, "2026-08-01", "2026-09-30", domain.MeasureEffective)["USD/actual"]
	change, err := store.DeleteChange(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.Delete(ctx, b.ID, noProgress); err != nil {
		t.Fatal(err)
	}
	after := summary(t, store, "2026-08-01", "2026-09-30", domain.MeasureEffective)["USD/actual"]
	// August returns to A (11 becomes 10). September stays with C, so A's 20 stays replaced.
	if before != "36.0000000000" || after != "35.0000000000" || len(change) != 1 || change[0].Amount.String() != "-1.0000000000" {
		t.Fatalf("before %s, after %s, change %+v", before, after, change)
	}
}
