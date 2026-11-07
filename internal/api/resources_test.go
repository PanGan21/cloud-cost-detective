package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/sample"
)

func TestResourceMatchingOverHTTP(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var unlinked unlinkedOutput
	s.json(t, http.MethodGet, "/api/v1/resources/unlinked?source=metrics", nil, http.StatusOK, &unlinked.Body)
	if len(unlinked.Body.Aliases) != 1 || unlinked.Body.Aliases[0].Alias != "10.0.3.4:9100" ||
		unlinked.Body.Aliases[0].Samples != 1680 || unlinked.Body.Aliases[0].Reason != "No match" {
		t.Fatalf("got %+v", unlinked.Body)
	}
	var billing billingResourcesOutput
	s.json(t, http.MethodGet, "/api/v1/resources/billing?search=WEB&limit=2", nil, http.StatusOK, &billing.Body)
	if len(billing.Body.Resources) != 2 || !strings.Contains(billing.Body.Resources[0].ID, "web") ||
		len(billing.Body.Resources[0].Cost30Days) != 1 || billing.Body.Resources[0].Service == "" || billing.Body.Total <= 2 {
		t.Fatalf("got %+v", billing.Body)
	}

	change := LinkChangeRequest{Changes: []LinkChange{{AliasSource: domain.SourceMetrics, Alias: "10.0.3.4:9100", Method: LinkManual, BillingResourceID: "i-web-1"}}}
	var res LinkChangeResult
	s.json(t, http.MethodPut, "/api/v1/resources/identity", change, http.StatusOK, &res)
	if len(res.Earlier) != 1 || res.Earlier[0].Method != LinkAutomatic || res.Job == nil || res.Job.Kind != domain.JobAnalysisRun {
		t.Fatalf("got %+v", res)
	}
	waitAnalysisJobs(t, s)
	var links linksOutput
	s.json(t, http.MethodGet, "/api/v1/resources/identity?source=metrics", nil, http.StatusOK, &links.Body)
	methods := map[domain.MatchMethod]int{}
	for _, l := range links.Body.Links {
		methods[l.MatchMethod]++
	}
	if methods[domain.MatchPattern] != 3 || methods[domain.MatchSuffix] != 1 || methods[domain.MatchExact] != 5 || methods[domain.MatchManual] != 1 {
		t.Fatalf("got methods %v", methods)
	}
	// The undo sends the earlier state back.
	s.json(t, http.MethodPut, "/api/v1/resources/identity", LinkChangeRequest{Changes: res.Earlier}, http.StatusOK, nil)
	waitAnalysisJobs(t, s)
	s.json(t, http.MethodGet, "/api/v1/resources/unlinked", nil, http.StatusOK, &unlinked.Body)
	if len(unlinked.Body.Aliases) != 1 {
		t.Fatalf("after the undo: got %+v", unlinked.Body)
	}

	unknown := LinkChangeRequest{Changes: []LinkChange{{AliasSource: domain.SourceMetrics, Alias: "10.0.3.4:9100", Method: LinkManual, BillingResourceID: "i-nothing"}}}
	decodeProblem(t, s.do(t, http.MethodPut, "/api/v1/resources/identity", "application/json", jsonBody(t, unknown)), http.StatusUnprocessableEntity)
}

func TestIdentityPatternsOverHTTP(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var list IdentityPatternList
	s.json(t, http.MethodGet, "/api/v1/resources/patterns", nil, http.StatusOK, &list)
	if len(list.Patterns) != 1 || list.Patterns[0] != sample.IdentityPattern {
		t.Fatalf("got %+v", list)
	}
	var preview PatternPreview
	p := domain.IdentityPattern{Source: domain.SourceMetrics, From: "10.0.3.4:*", To: "i-web-*"}
	s.json(t, http.MethodPost, "/api/v1/resources/patterns/preview", p, http.StatusOK, &preview)
	if len(preview.Links) != 0 || preview.ManualDecisions != 0 {
		t.Fatalf("got %+v", preview)
	}
	bad := IdentityPatternList{Patterns: []domain.IdentityPattern{{Source: domain.SourceMetrics, From: "*:*", To: "*"}}}
	problem := decodeProblem(t, s.do(t, http.MethodPut, "/api/v1/resources/patterns", "application/json", jsonBody(t, bad)), http.StatusUnprocessableEntity)
	if problem.Fix != "Use exactly one * in each text." {
		t.Fatalf("got %+v", problem)
	}
	var res IdentityPatternResult
	s.json(t, http.MethodPut, "/api/v1/resources/patterns", IdentityPatternList{Patterns: []domain.IdentityPattern{}}, http.StatusOK, &res)
	if len(res.Patterns) != 0 || res.Job == nil {
		t.Fatalf("got %+v", res)
	}
	waitAnalysisJobs(t, s)
	var unlinked unlinkedOutput
	s.json(t, http.MethodGet, "/api/v1/resources/unlinked?source=metrics", nil, http.StatusOK, &unlinked.Body)
	if len(unlinked.Body.Aliases) != 4 {
		t.Fatalf("without the pattern, the 3 compute aliases have no link: got %+v", unlinked.Body)
	}
}

func TestMetricQueriesOverHTTP(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	window := domain.Period{From: domain.MustDate("2026-09-09"), To: domain.MustDate("2026-10-08")}
	var summary MetricSummary
	s.json(t, http.MethodPost, "/api/v1/query/metric-summary", MetricSummaryRequest{Resource: "i-web-2", Metric: domain.MetricCPU, Period: window}, http.StatusOK, &summary)
	if summary.P95 == nil || *summary.P95 != 18 || summary.QueryRef.Function != domain.QueryMetricSummary {
		t.Fatalf("got %+v", summary)
	}
	var samples MetricSamplesResponse
	s.json(t, http.MethodPost, "/api/v1/query/metric-samples", MetricSamplesRequest{Resource: "i-web-2", Metric: domain.MetricCPU, Period: window, Limit: 5}, http.StatusOK, &samples)
	if samples.TotalCount != 720 || len(samples.Samples) != 5 || samples.Samples[0].Alias != "i-web-2:9100" ||
		samples.Samples[0].SourceFile != sample.MetricsFile || samples.Samples[0].Labels["job"] != "node" {
		t.Fatalf("got %+v", samples)
	}
	rec := s.do(t, http.MethodPost, "/api/v1/query/metric-samples.csv", "application/json",
		jsonBody(t, MetricSamplesRequest{Resource: "i-web-2", Metric: domain.MetricCPU, Period: window}))
	if rec.Code != http.StatusOK || strings.Count(rec.Body.String(), "\n") != 721 || !strings.HasPrefix(rec.Body.String(), "ts,alias,metric_name,value,unit,labels,source_file,source_row\n") {
		t.Fatalf("got %d %.200s", rec.Code, rec.Body)
	}
	var inv InventoryRecordsResponse
	s.json(t, http.MethodPost, "/api/v1/query/inventory-records", InventoryRecordsRequest{Resource: "i-web-2"}, http.StatusOK, &inv)
	if len(inv.Records) != 2 || inv.Records[0].InstanceType != "vm-standard-4" || inv.Records[0].SourceRow == 0 {
		t.Fatalf("got %+v", inv)
	}
	var coverage Coverage
	s.json(t, http.MethodGet, "/api/v1/coverage", nil, http.StatusOK, &coverage)
	// The 7 resources of sample-metrics.csv and the 2 workloads of the Kubernetes sample.
	if coverage.Metrics.LinkedResources != 9 || coverage.Metrics.Metrics.Unlinked != 1 || coverage.Metrics.NewestObservation == nil {
		t.Fatalf("got %+v", coverage.Metrics)
	}
}

func TestImportKindOverHTTP(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var imports ImportList
	s.json(t, http.MethodGet, "/api/v1/imports", nil, http.StatusOK, &imports)
	var metrics ImportSummary
	for _, imp := range imports.Imports {
		if imp.SourceName == sample.MetricsFile {
			metrics = imp
		}
	}
	if metrics.Kind != domain.KindMetrics || metrics.RecordCount != 21840 || metrics.ChargePeriod == nil ||
		metrics.ChargePeriod.From != sample.MetricsFirstDate {
		t.Fatalf("got %+v", metrics)
	}
	var detail ImportDetail
	s.json(t, http.MethodGet, "/api/v1/imports/"+metrics.ID, nil, http.StatusOK, &detail)
	if len(detail.MetricCounts) != 7 || detail.UnlinkedAliases != 1 || len(detail.Partitions) != 0 || len(detail.Totals) != 0 {
		t.Fatalf("got counts %+v, %d unlinked", detail.MetricCounts, detail.UnlinkedAliases)
	}

	text := "ResourceId,Time,Metric,Value\na,2026-09-01T00:00:00Z,cpu_utilization_pct,5\n"
	body, ct := multipartBody(t, "m.csv", []byte(text))
	var received ReceiveResult
	rec := s.do(t, http.MethodPost, "/api/v1/imports", ct, body)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &received) != nil || received.Import.Kind != domain.KindBilling {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	var changed ImportDetail
	s.json(t, http.MethodPost, "/api/v1/imports/"+received.Import.ID+"/mapping", SetMappingRequest{Kind: domain.KindMetrics, Mapping: *received.Import.Mapping}, http.StatusOK, &changed)
	if changed.Kind != domain.KindMetrics || changed.State != domain.ImportReceived || changed.Mapping.ImportKind() != domain.KindMetrics {
		t.Fatalf("got %+v", changed.ImportSummary)
	}
}

func jsonBody(t *testing.T, v any) io.Reader {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(data)
}

// Quick link changes share the analysis run that waits in the queue: at most one runs and one waits.
func TestLinkChangesShareTheWaitingAnalysisRun(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	started, release := make(chan struct{}), make(chan struct{})
	running, err := s.jobs.SubmitOrJoin(context.Background(), domain.JobAnalysisRun, func(context.Context, *jobs.Run) error {
		close(started)
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	change := func(method LinkMethod) LinkChangeResult {
		var res LinkChangeResult
		req := LinkChangeRequest{Changes: []LinkChange{{AliasSource: domain.SourceMetrics, Alias: "10.0.3.4:9100", Method: method, BillingResourceID: "i-web-1"}}}
		if method != LinkManual {
			req.Changes[0].BillingResourceID = ""
		}
		s.json(t, http.MethodPut, "/api/v1/resources/identity", req, http.StatusOK, &res)
		return res
	}
	first, second := change(LinkManual), change(LinkNoneManual)
	if first.Job == nil || first.Job.ID == running.ID || first.Job.Status != domain.JobQueued || second.Job == nil || second.Job.ID != first.Job.ID {
		t.Fatalf("got jobs %+v and %+v while %s runs", first.Job, second.Job, running.ID)
	}
	close(release)
	waitAnalysisJobs(t, s)
}

// An API error never repeats a value of the request (section 10.1). It names the change or the pattern by its number.
func TestResourceErrorsDoNotRepeatTheRequest(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	bad := IdentityPatternList{Patterns: []domain.IdentityPattern{{Source: domain.SourceMetrics, From: "SECRETfrom*:*", To: "SECRETto*"}}}
	link := func(c LinkChange) LinkChangeRequest {
		return LinkChangeRequest{Changes: []LinkChange{{AliasSource: domain.SourceMetrics, Alias: "i-web-2:9100", Method: LinkNoneManual}, c}}
	}
	for _, c := range []struct {
		method, path string
		body         any
		detail       string
	}{
		{http.MethodPut, "/api/v1/resources/patterns", bad, "Pattern 1 does not have exactly one * in each text."},
		{http.MethodPost, "/api/v1/resources/patterns/preview", bad.Patterns[0], "The pattern does not have exactly one * in each text."},
		{http.MethodPost, "/api/v1/resources/patterns/preview", domain.IdentityPattern{Source: domain.SourceMetrics, From: "SECRET*", To: "SECRET*"},
			"The pattern has the same name pattern and billing ID pattern, so it changes no name."},
		{http.MethodPut, "/api/v1/resources/patterns", IdentityPatternList{Patterns: []domain.IdentityPattern{sample.IdentityPattern, {Source: domain.SourceMetrics, From: "SECRET*", To: "*"}, sample.IdentityPattern}},
			"Pattern 3 is the same as pattern 1."},
		{http.MethodPut, "/api/v1/resources/identity", link(LinkChange{AliasSource: domain.SourceMetrics, Alias: "SECRETa:9100", Method: LinkNoneManual}),
			"Change 2 names a resource that its source does not have."},
		{http.MethodPut, "/api/v1/resources/identity", link(LinkChange{AliasSource: domain.SourceMetrics, Alias: "10.0.3.4:9100", Method: LinkManual, BillingResourceID: "SECRETnotbill"}),
			"Change 2 names a billing resource ID that is not in the bill."},
		{http.MethodPut, "/api/v1/resources/identity", link(LinkChange{AliasSource: domain.SourceMetrics, Alias: "SECRETb:9100", Method: LinkManual}),
			"Change 2 has the method manual but no billing resource ID."},
	} {
		rec := s.do(t, c.method, c.path, "application/json", jsonBody(t, c.body))
		if strings.Contains(rec.Body.String(), "SECRET") {
			t.Errorf("%s %s repeats a value of the request: %s", c.method, c.path, rec.Body)
		}
		if p := decodeProblem(t, rec, http.StatusUnprocessableEntity); p.Detail != c.detail {
			t.Errorf("%s %s: got %q, want %q", c.method, c.path, p.Detail, c.detail)
		}
	}
	// A client names the resource itself, so the problem type tells which value of the request does not exist.
	for alias, want := range map[string]string{"SECRETa:9100": "unknown-alias", "10.0.3.4:9100": "unknown-billing-resource"} {
		change := LinkChangeRequest{Changes: []LinkChange{{AliasSource: domain.SourceMetrics, Alias: alias, Method: LinkManual, BillingResourceID: "SECRETnotbill"}}}
		if p := decodeProblem(t, s.do(t, http.MethodPut, "/api/v1/resources/identity", "application/json", jsonBody(t, change)), http.StatusUnprocessableEntity); p.Type != want {
			t.Errorf("%s: got the type %q, want %q", alias, p.Type, want)
		}
	}
}
