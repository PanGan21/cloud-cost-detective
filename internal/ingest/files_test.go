package ingest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// receiveFolder receives files as one folder import and validates them with the proposed mapping.
func receiveFolder(t *testing.T, in *Ingester, files map[string]string) storage.Import {
	t.Helper()
	ctx := context.Background()
	data := map[string][]byte{}
	for name, text := range files {
		data[name] = []byte(text)
	}
	got, err := in.ReceiveFiles(ctx, domain.InputPath, "folder", data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.SetMapping(ctx, got.Import.ID, *got.Import.Mapping, got.Import.MappingProfileID, ""); err != nil {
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

func TestFolderFileWithOtherColumnsIsRejectedAsAWhole(t *testing.T) {
	in, _ := newTestIngester(t)
	imp := receiveFolder(t, in, map[string]string{
		"sample-a.csv": "ResourceId,Timestamp,MetricName,Value\ni-1,2026-09-01T00:00:00Z,cpu_utilization_pct,5\n",
		"sample-b.csv": "ResourceId,MetricName,Reading\ni-2,cpu_utilization_pct,6\ni-3,cpu_utilization_pct,7\n",
		"sample-c.csv": "ResourceId,Timestamp,MetricName,Value\n",
	})
	if imp.RowsNew != 1 || imp.RowsRejected != 2 {
		t.Fatalf("got %d new and %d rejected rows, want 1 and 2", imp.RowsNew, imp.RowsRejected)
	}
	columns := problemOf(imp, domain.ProblemFileColumnsMissing)
	if columns == nil || columns.RowCount != 2 || columns.Message != "sample-b.csv does not have the columns of this mapping: Timestamp, Value." ||
		columns.Examples[0].SourceFile != "sample-b.csv" || columns.Examples[0].SourceRow != 2 {
		t.Fatalf("got %+v", columns)
	}
	if problemOf(imp, domain.ProblemRequiredFieldEmpty) != nil {
		t.Error("the rows of the rejected file also have a problem of their own")
	}
	empty := problemOf(imp, domain.ProblemFileNoRows)
	if empty == nil || empty.Message != "sample-c.csv has a header row but no data rows." || empty.Level != domain.LevelInfo {
		t.Fatalf("got %+v", empty)
	}
}

func TestMetricExamplesHaveTheColumnsOfASample(t *testing.T) {
	in, _ := newTestIngester(t)
	imp := receiveCSV(t, in, "m.csv", "ResourceId,Timestamp,MetricName,Value,Unit\ni-1,2026-09-01T00:00:00Z,storage_used_bytes,2e15,bytes\n", "UTC")
	p := problemOf(imp, domain.ProblemValueTooLarge)
	want := storage.ProblemExample{SourceFile: "m.csv", SourceRow: 2, Value: "2e15", Resource: "i-1", Time: "2026-09-01T00:00:00Z",
		Metric: "storage_used_bytes", MetricValue: "2e15", Unit: "bytes"}
	if p == nil || p.Examples[0] != want {
		t.Fatalf("got %+v, want the example %+v", p, want)
	}
	inv := receiveCSV(t, in, "i.csv", "ResourceId,ResourceType,ObservedAt,State\nvol-1,volume,someday,available\n", "UTC")
	p = problemOf(inv, domain.ProblemDateInvalid)
	wantInv := storage.ProblemExample{SourceFile: "i.csv", SourceRow: 2, Value: "someday", Resource: "vol-1", ResourceType: "volume",
		State: "available", ObservedAt: "someday"}
	if p == nil || p.Examples[0] != wantInv {
		t.Fatalf("got %+v, want the example %+v", p, wantInv)
	}
}

func TestSparseNoteUsesTheUsualStep(t *testing.T) {
	in, _ := newTestIngester(t)
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	var b strings.Builder
	b.WriteString("ResourceId,Timestamp,MetricName,Value\n")
	// An hourly series with a gap of one day is not sparse. A series with a sample each 6 hours is.
	for h := range 48 {
		if h < 10 || h > 34 {
			fmt.Fprintf(&b, "i-1,%s,cpu_utilization_pct,5\n", start.Add(time.Duration(h)*time.Hour).Format(time.RFC3339))
		}
	}
	for h := 0; h < 48; h += 6 {
		fmt.Fprintf(&b, "i-2,%s,cpu_utilization_pct,5\n", start.Add(time.Duration(h)*time.Hour).Format(time.RFC3339))
	}
	imp := receiveCSV(t, in, "steps.csv", b.String(), "UTC")
	if p := problemOf(imp, domain.ProblemSamplesSparse); p == nil || p.RowCount != 8 {
		t.Fatalf("got %+v, want the 8 samples of i-2", p)
	}
}

func TestSavedProfileDecidesTheKind(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	text := "instance,timestamp,metric,value,pod\ni-1,2026-09-01T00:00:00Z,cpu_utilization_pct,5,web\n"
	first, err := in.ReceiveFiles(ctx, domain.InputUpload, "prom.csv", map[string][]byte{"prom.csv": []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	if first.Import.Kind != domain.KindBilling || SuggestKind(first.Import) != domain.KindMetrics {
		t.Fatalf("got the kind %s and the suggestion %q", first.Import.Kind, SuggestKind(first.Import))
	}
	profile := domain.Mapping{Kind: domain.KindMetrics, SourceTimeZone: "UTC", Fields: []domain.FieldMapping{
		{Field: domain.FieldResourceID, Columns: []string{"instance"}}, {Field: domain.FieldTimestamp, Columns: []string{"timestamp"}},
		{Field: domain.FieldMetricName, Columns: []string{"metric"}}, {Field: domain.FieldValue, Columns: []string{"value"}},
	}}
	if _, err := store.CreateProfile(ctx, mappings.Profile{Name: "Prometheus", Mapping: profile}); err != nil {
		t.Fatal(err)
	}
	second, err := in.ReceiveFiles(ctx, domain.InputUpload, "prom2.csv", map[string][]byte{"prom2.csv": []byte(text + "i-2,2026-09-01T00:00:00Z,cpu_utilization_pct,6,web\n")})
	if err != nil {
		t.Fatal(err)
	}
	if second.Import.Kind != domain.KindMetrics || second.Import.MappingProfileID == "" || SuggestKind(second.Import) != "" {
		t.Fatalf("got the kind %s with the profile %q", second.Import.Kind, second.Import.MappingProfileID)
	}
}

func TestHeaderOnlyMetricsFileSaysSamples(t *testing.T) {
	in, _ := newTestIngester(t)
	_, err := in.ReceiveFiles(context.Background(), domain.InputUpload, "m.csv", map[string][]byte{"m.csv": []byte("ResourceId,Timestamp,MetricName,Value\n")})
	if e, ok := domain.AsError(err); !ok || e.Fix != "Export a period that has samples." {
		t.Fatalf("got %v", err)
	}
}

func TestCoverageGivesTheNewestDatesThatAreNotInTheFuture(t *testing.T) {
	in, store := newTestIngester(t)
	future := time.Now().UTC().AddDate(1, 0, 0).Format(time.DateOnly)
	importCSV(t, in, "inv.csv", "ResourceId,ResourceType,ObservedAt\nvol-1,volume,2026-09-30\nvol-1,volume,"+future+"\n", "")
	importCSV(t, in, "m.csv", "ResourceId,Timestamp,MetricName,Value\ni-1,2026-09-01T00:00:00Z,cpu_utilization_pct,5\n"+
		"i-1,2026-09-02T00:00:00Z,cpu_utilization_pct,5\ni-1,"+future+"T00:00:00Z,cpu_utilization_pct,5\n", "")
	c, err := analytics.New(store.DB()).Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Metrics.NewestObservation; got == nil || got.Format(time.DateOnly) != "2026-09-30" {
		t.Fatalf("got %v, want 2026-09-30", got)
	}
	if last := c.Metrics.LastSample; last == nil || last.Format(time.DateOnly) != "2026-09-02" {
		t.Fatalf("got the last sample %v, want 2026-09-02", last)
	}
}

func TestSamplesGetTheOutsideBillingNoteOnlyWithABill(t *testing.T) {
	in, _ := newTestIngester(t)
	metrics := "ResourceId,Timestamp,MetricName,Value\ni-1,2026-10-05T00:00:00Z,cpu_utilization_pct,5\n"
	if p := problemOf(receiveCSV(t, in, "before.csv", metrics, "UTC"), domain.ProblemOutsideBillingDates); p != nil {
		t.Fatalf("with no bill, got %+v", p)
	}
	importCSV(t, in, "bill.csv", billingForMetrics, "")
	later := metrics + "i-1,2026-10-06T00:00:00Z,cpu_utilization_pct,5\n"
	if p := problemOf(receiveCSV(t, in, "after.csv", later, "UTC"), domain.ProblemOutsideBillingDates); p == nil || p.RowCount != 2 {
		t.Fatalf("with a bill of September, got %+v", p)
	}
}

func TestFolderFileWithOtherLetterCaseImports(t *testing.T) {
	in, _ := newTestIngester(t)
	imp := receiveFolder(t, in, map[string]string{
		"a.csv": "ResourceId,Timestamp,MetricName,Value\ni-1,2026-09-01T00:00:00Z,cpu_utilization_pct,5\n",
		"b.csv": "resourceid,timestamp,metricname,value\ni-2,2026-09-01T00:00:00Z,cpu_utilization_pct,6\n",
	})
	if imp.RowsNew != 2 || imp.RowsRejected != 0 || len(imp.Columns) != 4 {
		t.Fatalf("got %d new and %d rejected rows and the columns %+v", imp.RowsNew, imp.RowsRejected, imp.Columns)
	}
}
