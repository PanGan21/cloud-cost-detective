package ingest

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

const billingForMetrics = `ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId,ResourceName
2026-09-01,10,USD,Compute,Cloud,acct,i-web-2,i-web-2
2026-09-02,10,USD,Compute,Cloud,acct,arn:x:endpoint/chat-prod,chat endpoint
`

const metricsCSV = `ResourceId,Timestamp,MetricName,Value,Unit,Labels
i-web-2:9100,2026-09-01T00:00:00Z,cpu_utilization_pct,12.5,%,job=node
i-web-2:9100,2026-09-01T01:00:00Z,cpu_utilization_pct,14,percent,job=node
chat-prod,2026-09-01T00:00:00Z,inference_requests,100,requests,
10.0.3.4:9100,2026-09-01T00:00:00Z,cpu_utilization_pct,120,pct,
i-web-2:9100,2026-09-01T02:00:00Z,cpu_utilization_pct,10,bytes,
chat-prod,2026-09-01T01:00:00Z,inference_requests,-3,requests,
i-web-2:9100,2026-09-01,cpu_utilization_pct,10,%,
i-web-2:9100,2026-09-01T03:00:00Z,cpu_utilization_pct,ten,%,
,2026-09-01T03:00:00Z,cpu_utilization_pct,1,%,
i-web-2:9100,2026-09-01T00:00:00Z,disk_io,5,ops,
`

// The Kubernetes metric names have the units cores and bytes, and a negative value is an error (section 5.1.8).
func TestKubernetesMetricsAreValidated(t *testing.T) {
	in, _ := newTestIngester(t)
	imp := receiveCSV(t, in, "k.csv", `ResourceId,Timestamp,MetricName,Value,Unit,Labels
prod-eks/shop/deployment/checkout,2026-09-01T00:00:00Z,k8s_cpu_request_cores,4,cores,
prod-eks/shop/deployment/checkout,2026-09-01T00:00:00Z,k8s_cpu_usage_cores,0.5, Core ,
prod-eks/shop/deployment/checkout,2026-09-01T00:00:00Z,k8s_memory_request_bytes,10737418240,B,
prod-eks/shop/deployment/checkout,2026-09-01T00:00:00Z,k8s_memory_usage_bytes,4294967296,,
prod-eks/shop/deployment/checkout,2026-09-01T01:00:00Z,k8s_cpu_usage_cores,-0.5,cores,
prod-eks/shop/deployment/checkout,2026-09-01T01:00:00Z,k8s_memory_usage_bytes,4,GiB,
`, "UTC")
	if imp.RowsNew != 4 || imp.RowsRejected != 2 {
		t.Fatalf("got %d new, %d rejected", imp.RowsNew, imp.RowsRejected)
	}
	if p := problemOf(imp, domain.ProblemCountNegative); p == nil || p.RowCount != 1 || p.Message != "Value is below 0. Counts and Kubernetes requests and usage cannot be below 0." {
		t.Errorf("got %+v", p)
	}
	if p := problemOf(imp, domain.ProblemUnitInvalid); p == nil || p.Message != "Use bytes for k8s_memory_usage_bytes. The tool does not convert units." {
		t.Errorf("got %+v", p)
	}
	if p := problemOf(imp, domain.ProblemMetricNameUnknown); p != nil {
		t.Errorf("the Kubernetes names are known: %+v", p)
	}
}

func problemOf(imp storage.Import, code domain.ProblemCode) *storage.Problem {
	for i, p := range imp.Validation.Problems {
		if p.Code == code {
			return &imp.Validation.Problems[i]
		}
	}
	return nil
}

func TestMetricsFileIsDetectedAndValidated(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	importCSV(t, in, "bill.csv", billingForMetrics, "")
	imp := receiveCSV(t, in, "m.csv", metricsCSV, "UTC")
	if imp.Kind != domain.KindMetrics || imp.MappingProfileID != "generic-metrics" {
		t.Fatalf("got kind %s, profile %s", imp.Kind, imp.MappingProfileID)
	}
	if imp.RowsRejected != 5 || imp.RowsNew != 5 {
		t.Fatalf("got %d rejected, %d new", imp.RowsRejected, imp.RowsNew)
	}
	for code, rows := range map[domain.ProblemCode]int64{
		domain.ProblemUnitInvalid: 1, domain.ProblemCountNegative: 1, domain.ProblemDateInvalid: 1,
		domain.ProblemAmountInvalid: 1, domain.ProblemRequiredFieldEmpty: 1, domain.ProblemPercentOutOfRange: 1,
		domain.ProblemMetricNameUnknown: 1, domain.ProblemAliasUnlinked: 4,
	} {
		p := problemOf(imp, code)
		if p == nil || p.RowCount != rows {
			t.Errorf("%s: got %+v, want %d rows", code, p, rows)
		}
	}
	if p := problemOf(imp, domain.ProblemUnitInvalid); p.Message != "Use percent for cpu_utilization_pct. The tool does not convert units." {
		t.Errorf("got %q", p.Message)
	}
	if p := problemOf(imp, domain.ProblemDateInvalid); p.Message != "Metric samples need a time. Use ISO 8601 times, for example 2026-09-01T10:00:00Z." {
		t.Errorf("got %q", p.Message)
	}
	if p := problemOf(imp, domain.ProblemMetricNameUnknown); p.Message != "1 sample has metric names that no rule uses: disk_io." {
		t.Errorf("got %q", p.Message)
	}
	if p := problemOf(imp, domain.ProblemAliasUnlinked); !strings.HasPrefix(p.Message, "2 metric resources have no link to the bill.") {
		t.Errorf("got %q", p.Message)
	}
	if err := in.Commit(ctx, imp.ID, "", noProgress); err != nil {
		t.Fatal(err)
	}
	rows, err := store.IdentityRows(ctx, domain.SourceMetrics)
	if err != nil {
		t.Fatal(err)
	}
	methods := map[string]domain.MatchMethod{}
	for _, r := range rows {
		methods[r.Alias] = r.Method
	}
	want := map[string]domain.MatchMethod{"i-web-2:9100": domain.MatchNone, "chat-prod": domain.MatchSuffix, "10.0.3.4:9100": domain.MatchNone}
	for alias, m := range want {
		if methods[alias] != m {
			t.Errorf("%s: got %s, want %s", alias, methods[alias], m)
		}
	}
	if err := store.SetIdentityPatterns(ctx, []domain.IdentityPattern{{Source: domain.SourceMetrics, From: "*:9100", To: "*"}}); err != nil {
		t.Fatal(err)
	}
	rows, err = store.IdentityRows(ctx, domain.SourceMetrics)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.Alias == "i-web-2:9100" && (r.Method != domain.MatchPattern || r.BillingResourceID != "i-web-2" || r.Observations != 3) {
			t.Fatalf("got %+v", r)
		}
	}
}

func TestMetricDuplicatesKeepTheEarlierValues(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	first := "ResourceId,Timestamp,MetricName,Value\na,2026-09-01T00:00:00Z,cpu_utilization_pct,5\na,2026-09-01T01:00:00Z,cpu_utilization_pct,6\n"
	imp := importCSV(t, in, "a.csv", first, "")
	second := "ResourceId,Timestamp,MetricName,Value\na,2026-09-01T00:00:00Z,cpu_utilization_pct,5\na,2026-09-01T01:00:00Z,cpu_utilization_pct,7\n" +
		"a,2026-09-01T02:00:00Z,cpu_utilization_pct,8\na,2026-09-01T02:00:00Z,cpu_utilization_pct,9\n"
	next := receiveCSV(t, in, "b.csv", second, "UTC")
	if next.RowsNew != 1 || next.RowsDuplicate != 3 {
		t.Fatalf("got %d new, %d duplicate", next.RowsNew, next.RowsDuplicate)
	}
	if p := problemOf(next, domain.ProblemDiffersFromWorkspace); p == nil || p.RowCount != 2 ||
		p.Message != "2 samples differ from samples already in the workspace. The tool keeps the earlier values." {
		t.Fatalf("got %+v", p)
	}
	if err := in.Commit(ctx, next.ID, "", noProgress); err != nil {
		t.Fatal(err)
	}
	values := func() []float64 {
		rows, err := store.DB().QueryContext(ctx, `SELECT "value" FROM metric_sample ORDER BY ts`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []float64
		for rows.Next() {
			var v float64
			if err := rows.Scan(&v); err != nil {
				t.Fatal(err)
			}
			out = append(out, v)
		}
		return out
	}
	if got := values(); len(got) != 3 || got[1] != 6 || got[2] != 8 {
		t.Fatalf("got %v", got)
	}
	// The deletion of an import deletes only its own samples.
	if _, err := in.Delete(ctx, imp.ID, noProgress); err != nil {
		t.Fatal(err)
	}
	if got := values(); len(got) != 1 || got[0] != 8 {
		t.Fatalf("got %v", got)
	}
}

func TestInventoryFileIsValidated(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	text := `ResourceId,ResourceType,ObservedAt,State,AttachedTo,Size,SizeUnit,InstanceType,RetentionDays,Labels
vol-1,Volume,2026-09-24,Available,,200,GB,,,
vol-1,volume,2026-10-03T00:00:00Z,available,,200,GiB,,,
logs,bucket,2026-10-03,,,,,,,purpose=logs
x,queue,2026-10-03,,,,,,,
y,instance,2026-10-03,,,10,,,,
z,instance,2026-10-03,,,,,,-1,
`
	imp := receiveCSV(t, in, "inv.csv", text, "UTC")
	if imp.Kind != domain.KindInventory {
		t.Fatalf("got kind %s", imp.Kind)
	}
	if imp.RowsRejected != 2 || imp.RowsNew != 4 {
		t.Fatalf("got %d rejected, %d new: %+v", imp.RowsRejected, imp.RowsNew, imp.Validation)
	}
	if p := problemOf(imp, domain.ProblemResourceTypeUnknown); p == nil || p.RowCount != 1 {
		t.Fatalf("got %+v", p)
	}
	if err := in.Commit(ctx, imp.ID, "", noProgress); err != nil {
		t.Fatal(err)
	}
	var size float64
	var err error
	var typ, state string
	err = store.DB().QueryRowContext(ctx, `SELECT size_bytes, resource_type, state FROM inventory_record
		WHERE alias = 'vol-1' ORDER BY observed_at LIMIT 1`).Scan(&size, &typ, &state)
	if err != nil {
		t.Fatal(err)
	}
	if size != 200e9 || typ != "volume" || state != "available" {
		t.Fatalf("got %v %s %s", size, typ, state)
	}
}

func TestChangeKindGivesANewProposal(t *testing.T) {
	in, _ := newTestIngester(t)
	ctx := context.Background()
	text := "ResourceId,Time,Metric,Value\na,2026-09-01T00:00:00Z,cpu_utilization_pct,5\n"
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, "m.csv", map[string][]byte{"m.csv": []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	if got.Import.Kind != domain.KindBilling {
		t.Fatalf("got kind %s", got.Import.Kind)
	}
	imp, err := in.ChangeKind(ctx, got.Import.ID, domain.KindMetrics)
	if err != nil {
		t.Fatal(err)
	}
	if imp.Kind != domain.KindMetrics || imp.Mapping.ImportKind() != domain.KindMetrics || imp.State != domain.ImportReceived {
		t.Fatalf("got %+v", imp)
	}
	if err := imp.Mapping.Validate(); err != nil {
		t.Fatalf("the proposal must map the required fields: %v", err)
	}
	// The change is a real state change, and its note says what happened.
	events, err := in.store.ImportEvents(ctx, imp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[1].FromState != domain.ImportReceived || events[1].Note != "Changed the file type to metrics." {
		t.Fatalf("got events %+v", events)
	}
	// The same kind again is no change and writes no event.
	if _, err := in.ChangeKind(ctx, imp.ID, domain.KindMetrics); err != nil {
		t.Fatal(err)
	}
	if again, err := in.store.ImportEvents(ctx, imp.ID); err != nil || len(again) != 2 {
		t.Fatalf("got %v and events %+v", err, again)
	}
}

func links(t interface{ Fatal(...any) }, store *storage.Store) map[string]string {
	rows, err := store.IdentityRows(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		out[string(r.Source)+" "+r.Alias] = string(r.Method) + " " + r.BillingResourceID + " " + r.Reason
	}
	return out
}

// The order of the imports, metrics first or billing first, gives the same links (section 10.4, item 7).
func TestImportOrderGivesTheSameLinks(t *testing.T) {
	ids := []string{"i-1", "i-2", "arn:x:instance/i-3", "arn:x:volume/data", "arn:y:volume/data"}
	aliases := []string{"i-1", "i-2:9100", "i-3", "data", "nothing"}
	rapid.Check(t, func(t *rapid.T) {
		billing := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId\n"
		for _, id := range rapid.SliceOfNDistinct(rapid.SampledFrom(ids), 1, len(ids), rapid.ID[string]).Draw(t, "ids") {
			billing += "2026-09-01,1,USD,Compute,Cloud,acct," + id + "\n"
		}
		metrics := "ResourceId,Timestamp,MetricName,Value\n"
		for _, a := range rapid.SliceOfNDistinct(rapid.SampledFrom(aliases), 1, len(aliases), rapid.ID[string]).Draw(t, "aliases") {
			metrics += a + ",2026-09-01T00:00:00Z,cpu_utilization_pct,5\n"
		}
		pattern := []domain.IdentityPattern{{Source: domain.SourceMetrics, From: "*:9100", To: "*"}}
		results := make([]map[string]string, 2)
		for i, order := range [][2]string{{billing, metrics}, {metrics, billing}} {
			in, store := propWorkspace(t)
			if err := store.SetIdentityPatterns(context.Background(), pattern); err != nil {
				t.Fatal(err)
			}
			propImport(t, in, "a.csv", order[0], "")
			propImport(t, in, "b.csv", order[1], "")
			results[i] = links(t, store)
		}
		if !maps.Equal(results[0], results[1]) {
			t.Fatalf("billing first: %v\nmetrics first: %v", results[0], results[1])
		}
	})
}

func TestManualDecisionsAndUndo(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	importCSV(t, in, "bill.csv", billingForMetrics, "")
	importCSV(t, in, "m.csv", metricsCSV, "")
	change := storage.IdentityChange{Source: domain.SourceMetrics, Alias: "10.0.3.4:9100", Method: domain.MatchManual, BillingResourceID: "i-web-2"}
	earlier, err := store.SetIdentity(ctx, []storage.IdentityChange{change})
	if err != nil {
		t.Fatal(err)
	}
	if len(earlier) != 1 || earlier[0].Method != storage.MethodAutomatic {
		t.Fatalf("got earlier %+v", earlier)
	}
	if got := links(t, store)["metrics 10.0.3.4:9100"]; got != "manual i-web-2 " {
		t.Fatalf("got %q", got)
	}
	// A new import of the bill matches the aliases again. The manual decision stays.
	importCSV(t, in, "bill2.csv", strings.Replace(billingForMetrics, "2026-09-0", "2026-08-0", 2), "")
	if got := links(t, store)["metrics 10.0.3.4:9100"]; got != "manual i-web-2 " {
		t.Fatalf("after a new import: got %q", got)
	}
	// "No link" stops an automatic link.
	if _, err := store.SetIdentity(ctx, []storage.IdentityChange{{Source: domain.SourceMetrics, Alias: "chat-prod", Method: domain.MatchNoneManual}}); err != nil {
		t.Fatal(err)
	}
	if got := links(t, store)["metrics chat-prod"]; got != "none_manual  Not linked by you" {
		t.Fatalf("got %q", got)
	}
	// The undo sends the earlier state back.
	if _, err := store.SetIdentity(ctx, earlier); err != nil {
		t.Fatal(err)
	}
	if got := links(t, store)["metrics 10.0.3.4:9100"]; got != "none  No match" {
		t.Fatalf("after the undo: got %q", got)
	}
	for _, bad := range []storage.IdentityChange{
		{Source: domain.SourceMetrics, Alias: "10.0.3.4:9100", Method: domain.MatchManual, BillingResourceID: "i-unknown"},
		{Source: domain.SourceMetrics, Alias: "not-an-alias", Method: domain.MatchNoneManual},
		{Source: domain.SourceInventory, Alias: "10.0.3.4:9100", Method: domain.MatchNoneManual},
	} {
		var e *domain.Error
		if _, err := store.SetIdentity(ctx, []storage.IdentityChange{bad}); !errors.As(err, &e) || e.Kind != domain.KindInvalid {
			t.Errorf("%+v: got %v", bad, err)
		}
	}
	ids, err := store.Identifiers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ids.Resources, "10.0.3.4:9100") {
		t.Fatalf("redaction must know the aliases: %v", ids.Resources)
	}
}

func TestPatternPreviewLinksOnlyAliasesWithNoLink(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	importCSV(t, in, "bill.csv", billingForMetrics, "")
	importCSV(t, in, "m.csv", metricsCSV, "")
	got, kept, err := store.PreviewPattern(ctx, domain.IdentityPattern{Source: domain.SourceMetrics, From: "*:9100", To: "*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "i-web-2:9100" || got[0].BillingResourceID != "i-web-2" || kept != 0 {
		t.Fatalf("got %+v, %d kept", got, kept)
	}
	var e *domain.Error
	if err := store.SetIdentityPatterns(ctx, []domain.IdentityPattern{{Source: domain.SourceMetrics, From: "*:*", To: "*"}}); !errors.As(err, &e) ||
		e.Fix != "Use exactly one * in each text." {
		t.Fatalf("got %v", err)
	}

	// A manual decision stays, so the preview counts the alias but does not list it.
	if _, err := store.SetIdentity(ctx, []storage.IdentityChange{{Source: domain.SourceMetrics, Alias: "i-web-2:9100", Method: domain.MatchNoneManual}}); err != nil {
		t.Fatal(err)
	}
	if got, kept, err = store.PreviewPattern(ctx, domain.IdentityPattern{Source: domain.SourceMetrics, From: "*:9100", To: "*"}); err != nil || len(got) != 0 || kept != 1 {
		t.Fatalf("got %+v, %d kept, %v", got, kept, err)
	}
}

// summaryWorkspace has a resource in America/Los_Angeles and one in Asia/Kolkata, with samples of 3 aliases.
func summaryWorkspace(t *testing.T) (*Ingester, *storage.Store) {
	t.Helper()
	in, store := newTestIngester(t)
	ctx := context.Background()
	head := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId\n"
	for _, b := range []struct{ name, zone, resource string }{{"la.csv", "America/Los_Angeles", "r-la"}, {"in.csv", "Asia/Kolkata", "r-in"}} {
		imp := receiveCSV(t, in, b.name, head+"2026-09-10,1,USD,Compute,Cloud,acct,"+b.resource+"\n2026-11-01,1,USD,Compute,Cloud,acct,"+b.resource+"\n", b.zone)
		if err := in.Commit(ctx, imp.ID, "", noProgress); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetIdentityPatterns(ctx, []domain.IdentityPattern{{Source: domain.SourceMetrics, From: "*:9100", To: "*"}}); err != nil {
		t.Fatal(err)
	}
	var m strings.Builder
	m.WriteString("ResourceId,Timestamp,MetricName,Value,Labels\n")
	// Hourly samples around the end of daylight saving time in Los Angeles, with two sets of labels.
	for ts := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC); ts.Before(time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)); ts = ts.Add(time.Hour) {
		for _, alias := range []string{"r-la:9100", "r-la", "zzz"} {
			fmt.Fprintf(&m, "%s,%s,cpu_utilization_pct,10,core=0\n", alias, ts.Format(time.RFC3339))
		}
		fmt.Fprintf(&m, "r-la:9100,%s,cpu_utilization_pct,30,core=1\n", ts.Format(time.RFC3339))
	}
	// Samples each 5 minutes of a whole day in Asia/Kolkata, which has an offset of 5:30.
	for ts := time.Date(2026, 9, 9, 12, 0, 0, 0, time.UTC); ts.Before(time.Date(2026, 9, 11, 0, 0, 0, 0, time.UTC)); ts = ts.Add(5 * time.Minute) {
		fmt.Fprintf(&m, "r-in,%s,cpu_utilization_pct,10,\n", ts.Format(time.RFC3339))
	}
	importCSV(t, in, "m.csv", m.String(), "")
	if _, err := store.SetIdentity(ctx, []storage.IdentityChange{{Source: domain.SourceMetrics, Alias: "r-la", Method: domain.MatchNoneManual}}); err != nil {
		t.Fatal(err)
	}
	return in, store
}

// A day of a sample uses the time zone of its billing resource, also across a
// daylight saving change. The samples of all linked aliases and labels are one
// set, and aliases with no link do not count (sections 5.1.8 and 5.3.2).
func TestMetricSummaryAcrossDaylightSavingTime(t *testing.T) {
	_, store := summaryWorkspace(t)
	e := analytics.New(store.DB())
	ctx := context.Background()
	day := domain.Period{From: domain.MustDate("2026-11-01"), To: domain.MustDate("2026-11-01")}
	s, err := e.MetricSummary(ctx, analytics.MetricSummaryRequest{Resource: "r-la", Metric: domain.MetricCPU, Period: day})
	if err != nil {
		t.Fatal(err)
	}
	if s.Samples != 50 || s.Hours != 25 || s.HoursWithSamples != 25 || s.CoveragePct != 100 || s.DaysWithSamples != 1 ||
		*s.Average != 20 || *s.Max != 30 || !slices.Equal(s.Aliases, []string{"r-la:9100"}) {
		t.Fatalf("got %+v", s)
	}
	if !s.FirstSample.Equal(time.Date(2026, 11, 1, 7, 0, 0, 0, time.UTC)) || !s.LastSample.Equal(time.Date(2026, 11, 2, 7, 0, 0, 0, time.UTC)) {
		t.Fatalf("got samples from %s to %s", s.FirstSample, s.LastSample)
	}
	samples, err := e.MetricSamples(ctx, analytics.MetricSamplesRequest{Resource: "r-la", Metric: domain.MetricCPU, Period: day, Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if samples.TotalCount != 50 || len(samples.Samples) != 50 {
		t.Fatalf("got %d of %d samples", len(samples.Samples), samples.TotalCount)
	}
	for _, x := range samples.Samples {
		if x.Alias != "r-la:9100" {
			t.Fatalf("a sample of an alias with no link: %+v", x)
		}
	}
}

// A day in a time zone with a half-hour offset starts and ends inside a UTC hour.
// Coverage counts only the whole UTC hours inside the day.
func TestMetricCoverageWithAHalfHourOffset(t *testing.T) {
	_, store := summaryWorkspace(t)
	s, err := analytics.New(store.DB()).MetricSummary(context.Background(), analytics.MetricSummaryRequest{
		Resource: "r-in", Metric: domain.MetricCPU, Period: domain.Period{From: domain.MustDate("2026-09-10"), To: domain.MustDate("2026-09-10")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.Samples != 288 || s.Hours != 23 || s.HoursWithSamples != 23 || s.CoveragePct != 100 {
		t.Fatalf("got %d samples, %d of %d hours, %v %%", s.Samples, s.HoursWithSamples, s.Hours, s.CoveragePct)
	}
}

// The undo of a batch that names one alias two times restores the state before the batch.
func TestUndoOfABatchWithOneAliasTwoTimes(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	importCSV(t, in, "bill.csv", billingForMetrics, "")
	importCSV(t, in, "m.csv", metricsCSV, "")
	alias := "10.0.3.4:9100"
	earlier, err := store.SetIdentity(ctx, []storage.IdentityChange{
		{Source: domain.SourceMetrics, Alias: alias, Method: domain.MatchManual, BillingResourceID: "i-web-2"},
		{Source: domain.SourceMetrics, Alias: alias, Method: domain.MatchNoneManual},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(earlier) != 2 || earlier[0].Method != storage.MethodAutomatic || earlier[1].Method != storage.MethodAutomatic {
		t.Fatalf("got earlier %+v", earlier)
	}
	if _, err := store.SetIdentity(ctx, earlier); err != nil {
		t.Fatal(err)
	}
	if got := links(t, store)["metrics "+alias]; got != "none  No match" {
		t.Fatalf("after the undo: got %q", got)
	}
}

// Writes that match resources take turns: a change of the links during a commit
// waits for the commit and does not fail (section 5.1.10).
func TestLinkChangesDuringACommit(t *testing.T) {
	in, store := newTestIngester(t)
	ctx := context.Background()
	importCSV(t, in, "bill.csv", billingForMetrics, "")
	importCSV(t, in, "m.csv", metricsCSV, "")
	var m strings.Builder
	m.WriteString("ResourceId,Timestamp,MetricName,Value\n")
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	for i := range 200_000 {
		fmt.Fprintf(&m, "i-%d:9100,%s,cpu_utilization_pct,5\n", i%50, start.Add(time.Duration(i/50)*time.Minute).Format(time.RFC3339))
	}
	imp := receiveCSV(t, in, "big.csv", m.String(), "UTC")
	errs := make(chan error, 41)
	go func() { errs <- in.Commit(ctx, imp.ID, "", noProgress) }()
	pattern := []domain.IdentityPattern{{Source: domain.SourceMetrics, From: "*:9100", To: "*"}}
	for i := range 20 {
		go func() {
			_, err := store.SetIdentity(ctx, []storage.IdentityChange{{Source: domain.SourceMetrics, Alias: "chat-prod", Method: domain.MatchNoneManual}})
			errs <- err
		}()
		go func() {
			errs <- store.SetIdentityPatterns(ctx, pattern[:i%2])
		}()
	}
	for range 41 {
		if err := <-errs; err != nil {
			t.Errorf("a concurrent write failed: %v", err)
		}
	}
	got, err := store.GetImport(ctx, imp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.ImportCommitted {
		t.Fatalf("got state %s", got.State)
	}
}

func TestRejectedRowsCountOnlyTheirErrors(t *testing.T) {
	in, _ := newTestIngester(t)
	text := "ResourceId,Timestamp,MetricName,Value,Unit\na,2026-09-01T00:00:00Z,cpu_utilization_pct,150,bytes\nb,2026-09-01T00:00:00Z,cpu_utilization_pct,5,%\n"
	for i := range 12 {
		text += fmt.Sprintf("c,2026-09-01T00:00:00Z,other_%02d,1,ops\n", i)
	}
	imp := receiveCSV(t, in, "m.csv", text, "UTC")
	if p := problemOf(imp, domain.ProblemPercentOutOfRange); p != nil {
		t.Fatalf("a rejected row counts as a warning: %+v", p)
	}
	p := problemOf(imp, domain.ProblemMetricNameUnknown)
	if p == nil || !strings.HasSuffix(p.Message, "other_09, and 2 more.") || p.RowCount != 12 {
		t.Fatalf("got %+v", p)
	}
}
