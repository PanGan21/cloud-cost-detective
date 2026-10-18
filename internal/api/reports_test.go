package api

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

func TestReportsOnAnEmptyWorkspace(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/reports", "application/json", strings.NewReader(`{}`)), http.StatusConflict)
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/reports/preview", "application/json", strings.NewReader(`{}`)), http.StatusConflict)
	var list ReportList
	s.json(t, http.MethodGet, "/api/v1/reports", nil, http.StatusOK, &list)
	if len(list.Reports) != 0 {
		t.Fatalf("got %+v", list)
	}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/reports", `{"statuses":[]}`},
		{http.MethodPost, "/api/v1/reports", `{"statuses":["closed"]}`},
		{http.MethodPost, "/api/v1/reports", `{"format":"pdf"}`},
		{http.MethodPost, "/api/v1/reports", `{"period":{"from":"2026-09-30","to":"2026-09-01"}}`},
	} {
		decodeProblem(t, s.do(t, c.method, c.path, "application/json", strings.NewReader(c.body)), http.StatusUnprocessableEntity)
	}
	decodeProblem(t, s.do(t, http.MethodGet, "/api/v1/reports/nothing/download", "", nil), http.StatusNotFound)
	decodeProblem(t, s.do(t, http.MethodDelete, "/api/v1/reports/nothing", "", nil), http.StatusNotFound)
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/reports/nothing/restore", "", nil), http.StatusNotFound)
}

func TestReportsOverHTTP(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)

	var preview ReportPreview
	s.json(t, http.MethodPost, "/api/v1/reports/preview", ReportRequest{Redact: true}, http.StatusOK, &preview)
	if preview.Title != "Cost report, September 2026" || !strings.Contains(preview.HTML, "You spent") ||
		strings.Contains(preview.HTML, "prod-main") || strings.Contains(preview.HTML, "Exported") {
		t.Fatalf("got preview %q", preview.Title)
	}

	var r Report
	s.json(t, http.MethodPost, "/api/v1/reports", ReportRequest{Format: domain.ReportMarkdown}, http.StatusCreated, &r)
	if r.FileName != "report-2026-09.md" || r.Title != "Cost report, September 2026" || r.Period.From.String() != "2026-09-01" ||
		r.ComparePeriod.From.String() != "2026-08-01" || len(r.Statuses) != 3 || r.FindingCount == 0 || r.Redacted {
		t.Fatalf("got %+v", r)
	}
	rec := s.do(t, http.MethodGet, "/api/v1/reports/"+r.ID+"/download", "", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/markdown; charset=utf-8" ||
		rec.Header().Get("Content-Disposition") != `attachment; filename="report-2026-09.md"` ||
		!strings.HasPrefix(rec.Body.String(), "# Cost report, September 2026") {
		t.Fatalf("download: %d %v\n%s", rec.Code, rec.Header(), rec.Body)
	}

	var list ReportList
	s.json(t, http.MethodGet, "/api/v1/reports", nil, http.StatusOK, &list)
	if len(list.Reports) != 1 || list.Reports[0].ID != r.ID || list.Reports[0].FindingCount != r.FindingCount {
		t.Fatalf("got %+v", list)
	}
	s.json(t, http.MethodDelete, "/api/v1/reports/"+r.ID, nil, http.StatusNoContent, nil)
	s.json(t, http.MethodGet, "/api/v1/reports", nil, http.StatusOK, &list)
	if len(list.Reports) != 0 {
		t.Fatalf("a deleted report is in the list: %+v", list)
	}
	decodeProblem(t, s.do(t, http.MethodGet, "/api/v1/reports/"+r.ID+"/download", "", nil), http.StatusNotFound)
	var restored Report
	s.json(t, http.MethodPost, "/api/v1/reports/"+r.ID+"/restore", nil, http.StatusOK, &restored)
	if restored.ID != r.ID || restored.FileName != r.FileName {
		t.Fatalf("got %+v", restored)
	}
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/reports/"+r.ID+"/restore", "", nil), http.StatusConflict)
}
