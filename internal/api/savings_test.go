package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

func TestAssumptionsOverHTTP(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var list FindingList
	s.json(t, http.MethodGet, "/api/v1/findings?type=savings&limit=500", nil, http.StatusOK, &list)
	f := findByRule(t, list, savings.RuleLogRetention)
	var detail FindingDetail
	s.json(t, http.MethodGet, "/api/v1/findings/"+f.Key, nil, http.StatusOK, &detail)
	sv := detail.Savings
	if sv == nil || sv.Expected == nil || sv.PriceSource != savings.PriceObserved || len(sv.Assumptions) == 0 ||
		sv.Assumptions[0].ID != savings.KeepLogsDays || sv.Assumptions[0].Source != savings.SourceDefault || sv.Measured != nil {
		t.Fatalf("got savings %+v", sv)
	}
	path := "/api/v1/findings/" + f.Key + "/assumptions/" + savings.KeepLogsDays
	var res AssumptionResult
	s.json(t, http.MethodPut, path, AssumptionRequest{Value: "30"}, http.StatusOK, &res)
	if res.Savings.Expected.Amount.CmpTo(sv.Expected.Amount) <= 0 || res.Impact.Amount.CmpTo(res.Savings.Expected.Amount) != 0 ||
		res.Savings.Assumptions[0].Value != "30" || res.Savings.Assumptions[0].Source != savings.SourceUserSetting {
		t.Fatalf("got %+v", res)
	}
	p := decodeProblem(t, s.do(t, http.MethodPut, path, "application/json", jsonBody(t, AssumptionRequest{Value: "4000"})), http.StatusUnprocessableEntity)
	if p.Fix != "Use a value from 7 to 3,650." {
		t.Fatalf("got fix %q", p.Fix)
	}
	s.json(t, http.MethodDelete, path, nil, http.StatusOK, &res)
	if res.Savings.Expected.Amount.CmpTo(sv.Expected.Amount) != 0 || res.Savings.Assumptions[0].Source != savings.SourceDefault {
		t.Fatalf("after the reset: %+v", res.Savings)
	}
	s.json(t, http.MethodGet, "/api/v1/findings?type=increase", nil, http.StatusOK, &list)
	anomaly := findByRule(t, list, "anomaly.spike")
	decodeProblem(t, s.do(t, http.MethodPut, "/api/v1/findings/"+anomaly.Key+"/assumptions/"+savings.KeepLogsDays,
		"application/json", jsonBody(t, AssumptionRequest{Value: "30"})), http.StatusNotFound)
}

func TestPricesOverHTTP(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	req := PriceRequest{Provider: "Sample Cloud", SKUOrType: "vm-standard-2", Unit: "Hours", Amount: domain.MustMoney("0.115", "USD"), Note: "From the price list"}
	var created PriceChange
	s.json(t, http.MethodPost, "/api/v1/prices", req, http.StatusCreated, &created)
	if created.Price == nil || created.Price.ID == "" || created.Job == nil || created.Job.Kind != domain.JobAnalysisRun {
		t.Fatalf("got %+v", created)
	}
	s.waitJob(t, created.Job.ID)
	p := decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/prices", "application/json", jsonBody(t, req)), http.StatusConflict)
	if p.Fix != "Edit the price that exists." {
		t.Fatalf("got fix %q", p.Fix)
	}
	// The same price for one region is a different price.
	region := req
	region.RegionID = "us-east-1"
	var second PriceChange
	s.json(t, http.MethodPost, "/api/v1/prices", region, http.StatusCreated, &second)
	s.waitJob(t, second.Job.ID)
	for _, bad := range []PriceRequest{
		{Provider: "x", SKUOrType: "y", Unit: "h", Amount: domain.MustMoney("0", "USD")},
		{Provider: "x", SKUOrType: "y", Unit: "h", Amount: domain.MustMoney("1", "XXY")},
	} {
		decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/prices", "application/json", jsonBody(t, bad)), http.StatusUnprocessableEntity)
	}
	req.Amount = domain.MustMoney("0.12", "USD")
	var updated PriceChange
	s.json(t, http.MethodPut, "/api/v1/prices/"+created.Price.ID, req, http.StatusOK, &updated)
	s.waitJob(t, updated.Job.ID)
	if updated.Price.Amount.Amount.CmpTo(domain.MustDecimal("0.12")) != 0 || !updated.Price.CreatedAt.Equal(created.Price.CreatedAt) {
		t.Fatalf("got %+v", updated.Price)
	}
	var list PriceList
	s.json(t, http.MethodGet, "/api/v1/prices", nil, http.StatusOK, &list)
	if len(list.Prices) != 2 || list.Prices[0].RegionID != "" {
		t.Fatalf("got %+v", list)
	}
	var deleted PriceChange
	s.json(t, http.MethodDelete, "/api/v1/prices/"+created.Price.ID, nil, http.StatusOK, &deleted)
	s.waitJob(t, deleted.Job.ID)
	decodeProblem(t, s.do(t, http.MethodDelete, "/api/v1/prices/"+created.Price.ID, "", nil), http.StatusNotFound)
	decodeProblem(t, s.do(t, http.MethodPut, "/api/v1/prices/nope", "application/json", jsonBody(t, req)), http.StatusNotFound)
}

func TestResolveShowsWhenMeasuredSavingsAreReady(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var list FindingList
	s.json(t, http.MethodGet, "/api/v1/findings?type=savings", nil, http.StatusOK, &list)
	f := findByRule(t, list, savings.RuleUnattachedStorage)
	var res ReviewResult
	s.json(t, http.MethodPost, "/api/v1/findings/"+f.Key+"/review", ReviewRequest{Action: domain.ActionResolve}, http.StatusCreated, &res)
	m := res.Finding.Savings.Measured
	if m == nil || m.Status != savings.MeasuredWaiting || m.NeedsDataTo != m.ResolvedOn.AddDays(36) || m.After.From != m.ResolvedOn.AddDays(7) {
		t.Fatalf("got %+v", m)
	}
	var undone FindingDetail
	s.json(t, http.MethodDelete, "/api/v1/findings/"+f.Key+"/review/"+res.Event.ID, nil, http.StatusOK, &undone)
	if undone.Savings.Measured != nil {
		t.Fatalf("the undo kept %+v", undone.Savings.Measured)
	}
}

func TestMetricChartOfAnOptimizationFinding(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var list FindingList
	s.json(t, http.MethodGet, "/api/v1/findings?type=savings", nil, http.StatusOK, &list)
	var f FindingDetail
	s.json(t, http.MethodGet, "/api/v1/findings/"+findByRule(t, list, savings.RuleOversized).Key, nil, http.StatusOK, &f)
	if sug := f.Savings.TypeSuggestions; len(sug) == 0 || slices.Contains(sug, "vm-standard-4") || slices.Contains(sug, "cdn-requests") || slices.Contains(sug, "hosted-zone") {
		t.Errorf("got type suggestions %v", sug)
	}
	o := f.Observation
	if o.Chart == nil || o.Chart.Function != domain.QueryMetricDaily || o.ChartLimit == nil || o.ChartLimit.Number.CmpTo(domain.DecimalOf(40)) != 0 {
		t.Fatalf("got chart %+v, limit %+v", o.Chart, o.ChartLimit)
	}
	var out MetricDailyResponse
	s.json(t, http.MethodPost, "/api/v1/query/metric-daily", json.RawMessage(o.Chart.Params), http.StatusOK, &out)
	if len(out.Points) != 30 || out.Unit != "percent" || out.Kind != "levels" || out.Points[0].P95 == nil || *out.Points[0].P95 < 17 ||
		*out.Points[0].P95 > 19 || out.Points[0].Samples != 24 {
		t.Fatalf("got %+v", out)
	}
	// The GPU chart is the share of idle hours each day, with the minimum idle share as the limit line.
	f = FindingDetail{}
	s.json(t, http.MethodGet, "/api/v1/findings/"+findByRule(t, list, savings.RuleGPUUtilization).Key, nil, http.StatusOK, &f)
	if f.Observation.ChartLimit == nil || f.Observation.ChartLimit.Number.CmpTo(domain.DecimalOf(30)) != 0 {
		t.Fatalf("got limit %+v", f.Observation.ChartLimit)
	}
	out = MetricDailyResponse{}
	s.json(t, http.MethodPost, "/api/v1/query/metric-daily", json.RawMessage(f.Observation.Chart.Params), http.StatusOK, &out)
	if out.Kind != "idle_share" || len(out.Points) != 30 || out.Points[0].IdleShare == nil || out.Points[0].IdleShare.CmpTo(domain.DecimalOf(50)) != 0 {
		t.Fatalf("got %+v", out)
	}
	// A count metric gives the total of each day.
	f = FindingDetail{}
	s.json(t, http.MethodGet, "/api/v1/findings/"+findByRule(t, list, savings.RuleInferenceUnitCost).Key, nil, http.StatusOK, &f)
	out = MetricDailyResponse{}
	s.json(t, http.MethodPost, "/api/v1/query/metric-daily", json.RawMessage(f.Observation.Chart.Params), http.StatusOK, &out)
	if out.Kind != "total" || out.Unit != "tokens" || len(out.Points) == 0 || out.Points[0].Total == nil || out.Points[0].P95 != nil {
		t.Fatalf("got %+v", out)
	}
}

func TestUnitCostQuery(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var out UnitCostResponse
	s.json(t, http.MethodPost, "/api/v1/query/unit-cost", UnitCostRequest{
		Period: domain.Period{From: domain.MustDate("2026-09-09"), To: domain.MustDate("2026-10-08")}, Driver: domain.MetricInferenceToks,
	}, http.StatusOK, &out)
	if len(out.Groups) != 1 || out.Groups[0].Scale != "per 1 million tokens" || out.Groups[0].DaysUsed != 30 ||
		out.Groups[0].UnitCost.Rounded().String() != "1.56" || out.QueryRef.Function != domain.QueryUnitCost {
		t.Fatalf("got %+v", out)
	}
	s.json(t, http.MethodPost, "/api/v1/query/unit-cost", UnitCostRequest{
		Period: domain.Period{From: domain.MustDate("2026-09-09"), To: domain.MustDate("2026-10-08")}, Driver: "quantity:Nothing",
	}, http.StatusOK, &out)
	if len(out.Groups) != 0 || !strings.Contains(out.NotAvailable, "Nothing") {
		t.Fatalf("got %+v", out)
	}
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/query/unit-cost", "application/json", jsonBody(t, UnitCostRequest{
		Period: domain.Period{From: domain.MustDate("2026-09-09"), To: domain.MustDate("2026-10-08")}, Driver: "cpu",
	})), http.StatusUnprocessableEntity)
}

// An error never repeats a value of the request (section 10.1).
func TestSavingsErrorsDoNotRepeatTheRequest(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var list FindingList
	s.json(t, http.MethodGet, "/api/v1/findings?type=savings", nil, http.StatusOK, &list)
	key := findByRule(t, list, savings.RuleLogRetention).Key
	period := domain.Period{From: domain.MustDate("2026-09-09"), To: domain.MustDate("2026-10-08")}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"value": s.do(t, http.MethodPut, "/api/v1/findings/"+key+"/assumptions/"+savings.KeepLogsDays, "application/json",
			jsonBody(t, AssumptionRequest{Value: "SECRETabc"})),
		"range": s.do(t, http.MethodPut, "/api/v1/findings/"+key+"/assumptions/"+savings.KeepLogsDays, "application/json",
			jsonBody(t, AssumptionRequest{Value: "99999"})),
		"id": s.do(t, http.MethodPut, "/api/v1/findings/"+key+"/assumptions/SECRETid", "application/json",
			jsonBody(t, AssumptionRequest{Value: "30"})),
		"driver": s.do(t, http.MethodPost, "/api/v1/query/unit-cost", "application/json",
			jsonBody(t, UnitCostRequest{Period: period, Driver: "SECRETdriver"})),
		"price id": s.do(t, http.MethodDelete, "/api/v1/prices/SECRETid", "", nil),
		"currency form": s.do(t, http.MethodPost, "/api/v1/prices", "application/json", strings.NewReader(
			`{"provider":"x","sku_or_type":"y","unit":"h","amount":{"amount":"1","currency":"SECRETx"}}`)),
		"currency": s.do(t, http.MethodPost, "/api/v1/prices", "application/json",
			jsonBody(t, PriceRequest{Provider: "x", SKUOrType: "y", Unit: "h", Amount: domain.Money{Amount: domain.MustDecimal("1"), Currency: "QQQ"}})),
	} {
		if rec.Code < 400 || strings.Contains(rec.Body.String(), "SECRET") || strings.Contains(rec.Body.String(), "99999") ||
			strings.Contains(rec.Body.String(), "QQQ") {
			t.Errorf("%s: got %d %s", name, rec.Code, rec.Body)
		}
	}
}

// An observation with no usual level sends no baseline and no difference, not empty objects.
func TestUnattachedObservationHasNoBaseline(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var list FindingList
	s.json(t, http.MethodGet, "/api/v1/findings?type=savings", nil, http.StatusOK, &list)
	var raw struct {
		Observation map[string]json.RawMessage `json:"observation"`
	}
	s.json(t, http.MethodGet, "/api/v1/findings/"+findByRule(t, list, savings.RuleUnattachedStorage).Key, nil, http.StatusOK, &raw)
	if _, ok := raw.Observation["baseline"]; ok {
		t.Fatalf("got baseline %s", raw.Observation["baseline"])
	}
	if _, ok := raw.Observation["difference"]; ok {
		t.Fatalf("got difference %s", raw.Observation["difference"])
	}
	if !strings.Contains(string(raw.Observation["observed"]), `"money"`) {
		t.Fatalf("got observed %s", raw.Observation["observed"])
	}
}
