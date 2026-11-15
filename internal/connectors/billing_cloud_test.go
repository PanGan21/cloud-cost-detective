//go:build fakecloud

package connectors_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awscostapi"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/awsexport"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// These tests run the real AWS connectors through the service, the ingest, and the storage (section 10.4, item 14).
// The build tag fakecloud makes the connectors send their requests to CCD_FAKE_CLOUD_URL.

var (
	cloudAug = time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	cloudSep = time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	cloudOct = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
)

const (
	payer      = "111122223333"
	focusPath  = "billing/ccd-focus/"
	sepData1   = focusPath + "data/BILLING_PERIOD=2026-09/ccd-focus-00001.csv.gz"
	sepData2   = focusPath + "data/BILLING_PERIOD=2026-09/ccd-focus-00002.csv.gz"
	sepPeriod  = focusPath + "metadata/BILLING_PERIOD=2026-09/"
	sepMetaKey = sepPeriod + "ccd-focus-Manifest.json"
)

// cloudEnv is a workspace with the AWS billing export and the AWS cost totals, and one fake cloud for both: the
// fake S3 answers GET and the fake Cost Explorer answers POST.
type cloudEnv struct {
	workspace
	s   *connectors.Service
	s3  *fakes.S3
	ce  *fakes.CostExplorer
	now time.Time
	// edits counts the restatements, so that each one gets a later LastModified.
	edits int
}

func newCloudEnv(t *testing.T) *cloudEnv {
	t.Helper()
	fakes.AWSHome(t, "", "")
	t.Setenv(secrets.StoreEnvVar, "file")
	e := &cloudEnv{workspace: openWorkspace(t), s3: fakes.NewS3(t), ce: fakes.NewCostExplorer(t), now: time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)}
	s3URL, err := url.Parse(e.s3.Server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ceURL, err := url.Parse(e.ce.Server.URL)
	if err != nil {
		t.Fatal(err)
	}
	toS3, toCE := httputil.NewSingleHostReverseProxy(s3URL), httputil.NewSingleHostReverseProxy(ceURL)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			toCE.ServeHTTP(w, r)
			return
		}
		toS3.ServeHTTP(w, r)
	}))
	t.Cleanup(cloud.Close)
	t.Setenv("CCD_FAKE_CLOUD_URL", cloud.URL)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	e.s, err = connectors.New(connectors.Options{
		Store: e.store, Ingest: e.in, Jobs: e.queue, Secrets: secrets.New(e.store.Dir()),
		Connectors: []connectors.Connector{awsexport.New(log), awscostapi.New(log)},
		Analyze:    func(context.Context, *jobs.Run) error { return nil }, Local: true, Log: log,
		Now: func() time.Time { return e.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// connect adds a connection with an access key and stores the secret.
func (e *cloudEnv) connect(t *testing.T, connector, name string, config map[string]any) string {
	t.Helper()
	ctx := context.Background()
	config["auth"], config["access_key_id"] = "access_key", "AKIDEXAMPLE"
	v, err := e.s.Create(ctx, connectors.Input{Connector: connector, Name: &name, Config: config})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.SetSecret(ctx, v.ID, "SECRETMARKERwJalrXUtnFEMI"); err != nil {
		t.Fatal(err)
	}
	return v.ID
}

func (e *cloudEnv) export(t *testing.T, name, export string) string {
	t.Helper()
	return e.connect(t, awsexport.ID, name, map[string]any{"bucket": fakes.S3Bucket, "prefix": "billing", "export": export})
}

// fetch runs a fetch to its end and returns its fetch_run row. Each fetch starts one minute later.
func (e *cloudEnv) fetch(t *testing.T, id string) storage.FetchRun {
	t.Helper()
	ctx := context.Background()
	e.now = e.now.Add(time.Minute)
	j, err := e.s.Fetch(ctx, id, connectors.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.queue.Wait(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	runs, err := e.store.ListFetchRuns(ctx, id, 1)
	if err != nil || len(runs) != 1 {
		t.Fatalf("got %+v, %v", runs, err)
	}
	return runs[0]
}

func (e *cloudEnv) mustFetch(t *testing.T, id string) storage.FetchRun {
	t.Helper()
	f := e.fetch(t, id)
	if f.Status != domain.JobSucceeded {
		t.Fatalf("the fetch did not succeed: %+v %+v", f, f.Error)
	}
	return f
}

// total is the effective cost of the active records of the payer account in a month.
func (e *cloudEnv) total(t *testing.T, month time.Time) string {
	t.Helper()
	totals, err := e.store.PartitionTotals(context.Background(), []storage.PartitionKey{{Provider: "AWS", BillingAccountID: payer,
		BillingPeriodStart: domain.DateOf(month)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(totals) == 0 {
		return "none"
	}
	return totals[0].Amount.Round(2).String()
}

func (e *cloudEnv) importOf(t *testing.T, id string) storage.Import {
	t.Helper()
	imp, err := e.store.GetImport(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return imp
}

// restate rewrites the rows of a data file of September and then the manifest, as AWS does in overwrite mode.
func (e *cloudEnv) restate(t *testing.T, key string, edit func(header []string, rows [][]string) [][]string) {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(e.s3.Object(key)))
	if err != nil {
		t.Fatal(err)
	}
	records, err := csv.NewReader(gz).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	cw := csv.NewWriter(w)
	if err := cw.WriteAll(append(records[:1], edit(records[0], records[1:])...)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	e.edits++
	modified := fakes.S3Modified.Add(time.Duration(e.edits) * time.Hour)
	e.s3.SetObject(key, buf.Bytes(), modified)
	e.s3.Touch(sepMetaKey, modified.Add(5*time.Minute))
}

// without drops the rows whose column has the value.
func without(column, value string) func([]string, [][]string) [][]string {
	return func(header []string, rows [][]string) [][]string {
		i := slices.Index(header, column)
		return slices.DeleteFunc(rows, func(r []string) bool { return r[i] == value })
	}
}

func TestAWSExportReplacesARestatedMonthAndKeepsTwoVersions(t *testing.T) {
	e := newCloudEnv(t)
	ctx := context.Background()
	id := e.export(t, "AWS billing", "ccd-focus")
	f := e.mustFetch(t, id)
	// July is not a watched month on November 14.
	if len(f.ImportIDs) != 3 || f.Rows[domain.KindBilling] != 12 || len(f.Notes) != 0 {
		t.Fatalf("first fetch: %+v, notes %q", f, f.Notes)
	}
	for i, month := range []string{"August 2026", "September 2026", "October 2026"} {
		imp := e.importOf(t, f.ImportIDs[i])
		if imp.SourceName != "AWS billing, "+month || imp.MappingProfileID != mappings.IDGeneric || imp.ConflictChoice != domain.ConflictReplaceAll ||
			imp.State != domain.ImportCommitted {
			t.Errorf("import of %s: %+v", month, imp)
		}
	}
	first := f.ImportIDs[1]
	if got := e.total(t, cloudSep); got != "180.35" {
		t.Fatalf("September: %s", got)
	}

	// AWS removes the tax row of September. The replacement drops it.
	e.restate(t, sepData2, without("ChargeCategory", "Tax"))
	f = e.mustFetch(t, id)
	if len(f.ImportIDs) != 1 || f.Rows[domain.KindBilling] != 3 {
		t.Fatalf("restated: %+v, notes %q", f, f.Notes)
	}
	second := f.ImportIDs[0]
	if got := e.total(t, cloudSep); got != "172.35" {
		t.Fatalf("September after the restatement: %s", got)
	}
	if got := e.total(t, cloudOct); got != "190.35" {
		t.Fatalf("October must not change: %s", got)
	}

	// A second restatement keeps two versions: the oldest one goes.
	e.restate(t, sepData1, without("ResourceId", "arn:aws:ec2:eu-west-1:444455556666:instance/i-0def1234567890abc"))
	f = e.mustFetch(t, id)
	if len(f.ImportIDs) != 1 {
		t.Fatalf("second restatement: %+v", f)
	}
	third := f.ImportIDs[0]
	if got := e.total(t, cloudSep); got != "122.10" {
		t.Fatalf("September after the second restatement: %s", got)
	}
	states := []domain.ImportState{e.importOf(t, first).State, e.importOf(t, second).State, e.importOf(t, third).State}
	if !slices.Equal(states, []domain.ImportState{domain.ImportDeleted, domain.ImportCommitted, domain.ImportCommitted}) {
		t.Fatalf("states %v", states)
	}

	// The deletion of the newest version restores the version before it.
	if _, err := e.in.Delete(ctx, third, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := e.total(t, cloudSep); got != "172.35" {
		t.Fatalf("September after the deletion: %s", got)
	}
}

func TestAWSExportNotesAMemberAccount(t *testing.T) {
	e := newCloudEnv(t)
	id := e.export(t, "AWS billing", "ccd-focus")
	e.mustFetch(t, id)
	e.restate(t, sepData1, without("SubAccountId", payer))
	e.restate(t, sepData2, without("SubAccountId", payer))
	f := e.mustFetch(t, id)
	want := "September 2026 has the cost of the account 444455556666 only. If the export is in a member account, create it in the management account."
	if len(f.ImportIDs) != 1 || !slices.Equal(f.Notes, []string{want}) {
		t.Fatalf("got %+v, notes %q", f, f.Notes)
	}
}

func TestAWSExportFailsForChargesOfAnotherPeriod(t *testing.T) {
	e := newCloudEnv(t)
	id := e.export(t, "AWS billing", "ccd-focus")
	e.mustFetch(t, id)
	e.restate(t, sepData2, func(header []string, rows [][]string) [][]string {
		i := slices.Index(header, "BillingPeriodStart")
		rows[0][i] = "2026-10-01T00:00:00Z"
		return rows
	})
	f := e.fetch(t, id)
	if f.Status != domain.JobFailed || f.Error.Detail != "September 2026 has charges of another billing period." || f.Error.Fix != "Import this month as a file." {
		t.Fatalf("got %+v %+v", f, f.Error)
	}
	if got := e.total(t, cloudSep); got != "180.35" {
		t.Fatalf("September must not change: %s", got)
	}
}

func TestAWSExportFailsForAMonthOfAnotherConnection(t *testing.T) {
	e := newCloudEnv(t)
	e.mustFetch(t, e.export(t, "AWS billing", "ccd-focus"))
	second := e.export(t, "AWS billing 2", "ccd-focus")

	r, err := e.s.Test(context.Background(), second)
	if err != nil {
		t.Fatal(err)
	}
	want := connectors.TestLine{State: connectors.TestWarning, Text: "Another connection reads the same export: AWS billing.", Fix: "Delete one of the two connections."}
	if r.Lines[len(r.Lines)-1] != want {
		t.Fatalf("test lines %+v", r.Lines)
	}
	f := e.fetch(t, second)
	if f.Status != domain.JobFailed || f.Error.Detail != "August 2026 of account 111122223333 comes from the connection AWS billing." ||
		f.Error.Fix != "Delete one of the two connections." || len(f.ImportIDs) != 0 {
		t.Fatalf("got %+v %+v", f, f.Error)
	}
}

func TestAWSExportReplacesTheMonthsOfAQuickStart(t *testing.T) {
	e := newCloudEnv(t)
	ctx := context.Background()
	quick := e.connect(t, awscostapi.ID, "AWS cost totals", map[string]any{"payer_account_id": payer})
	f := e.mustFetch(t, quick)
	if len(f.ImportIDs) != 4 {
		t.Fatalf("quick start: %+v, notes %q", f, f.Notes)
	}
	if imp := e.importOf(t, f.ImportIDs[0]); imp.SourceName != "AWS cost totals, August 2026" {
		t.Errorf("import name %q", imp.SourceName)
	}
	augTotals, sepTotals := e.total(t, cloudAug), e.total(t, cloudSep)

	// The export replaces the totals of each month that it has.
	export := e.export(t, "AWS billing", "ccd-focus")
	f = e.mustFetch(t, export)
	if len(f.ImportIDs) != 3 || len(f.Notes) != 3 {
		t.Fatalf("export: %+v, notes %q", f, f.Notes)
	}
	for i, month := range []string{"August", "September", "October"} {
		if !strings.HasPrefix(f.Notes[i], "The fetch replaced "+month+" 2026 of the quick start AWS cost totals. Totals changed by ") {
			t.Errorf("note %d: %q", i, f.Notes[i])
		}
	}
	if got := e.total(t, cloudSep); got != "180.35" || got == sepTotals {
		t.Fatalf("September: %s, the totals were %s", got, sepTotals)
	}
	// The quick start has the account of the export, so its test passes.
	r, err := e.s.Test(ctx, quick)
	if err != nil || !r.Ready() {
		t.Fatalf("the quick start of the same account: %+v, %v", r, err)
	}

	// The next fetch of the quick start reads October and November. It skips October, the month of the export.
	f = e.mustFetch(t, quick)
	if len(f.ImportIDs) != 0 || !slices.Contains(f.Notes, "The quick start skips October 2026, because the connection AWS billing has it.") {
		t.Errorf("got %+v, notes %q", f, f.Notes)
	}

	// The deletion of the export import of August makes the totals of the quick start active again.
	list, err := e.store.ListFetchRuns(ctx, export, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.in.Delete(ctx, list[0].ImportIDs[0], func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := e.total(t, cloudAug); got != augTotals {
		t.Fatalf("August after the deletion: %s, want the totals %s", got, augTotals)
	}
}

func TestQuickStartFailsForAnExportOfAnotherAccount(t *testing.T) {
	e := newCloudEnv(t)
	e.mustFetch(t, e.export(t, "AWS billing", "ccd-focus"))
	quick := e.connect(t, awscostapi.ID, "AWS cost totals", map[string]any{"payer_account_id": "222233334444"})
	r, err := e.s.Test(context.Background(), quick)
	if err != nil {
		t.Fatal(err)
	}
	want := "The export AWS billing has the account 111122223333, and this quick start has 222233334444."
	if r.Ready() || r.Lines[len(r.Lines)-1].Text != want {
		t.Fatalf("got %+v", r.Lines)
	}
}

// The golden Parquet export has Tags as MAP(VARCHAR, VARCHAR). The import keeps the tags of each row.
func TestAWSExportImportsParquetWithTagsAsMap(t *testing.T) {
	e := newCloudEnv(t)
	ctx := context.Background()
	f := e.mustFetch(t, e.export(t, "AWS billing", "ccd-focus-parquet"))
	if len(f.ImportIDs) != 1 || f.Rows[domain.KindBilling] == 0 {
		t.Fatalf("got %+v, notes %q", f, f.Notes)
	}
	var tagged int
	err := e.store.DB().QueryRowContext(ctx, `SELECT count(*) FROM cost_record WHERE import_id = ? AND cardinality(tags) > 0`, f.ImportIDs[0]).Scan(&tagged)
	if err != nil || tagged == 0 {
		t.Fatalf("no row has tags: %d, %v", tagged, err)
	}
}
