package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/ai"
	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/detection/rules"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/jobs"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

const (
	testToken = "test-token"
	testHost  = "127.0.0.1:8740"
)

type testServer struct {
	h     http.Handler
	store *storage.Store
	jobs  *jobs.Queue
}

func newTestServer(t *testing.T, ui fs.FS, localPaths bool) testServer {
	t.Helper()
	store, err := storage.OpenWorkspace(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	queue := jobs.New(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() {
		queue.Close()
		_ = store.Close()
	})
	engine := analytics.New(store.DB())
	f := findings.New(store, engine, rules.All(), "test")
	assistant := ai.New(store, engine, f, queue)
	in := ingest.New(store)
	conns, err := connectors.New(connectors.Options{
		Store: store, Ingest: in, Jobs: queue, Secrets: secrets.New(store.Dir()), Connectors: []connectors.Connector{testConnector{}, billingConnector{}},
		Analyze: func(context.Context, *jobs.Run) error { return nil }, Policies: fstest.MapFS{"test.md": {Data: []byte("# Test policy")}},
		Local: localPaths, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{
		Store: store, Ingest: in, Analytics: engine, Jobs: queue, Findings: f, Connections: conns,
		Reports: reports.New(store, engine, f, assistant), AI: assistant, Workspace: "test", Version: "test", LocalPathImports: localPaths,
	}
	return testServer{h: NewHandler(ui, deps, Access{Token: testToken, Hosts: LocalHosts("8740", nil)}), store: store, jobs: queue}
}

// do sends an authorized request to the test server.
func (s testServer) do(t *testing.T, method, path, contentType string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, body)
	req.Host = testHost
	req.Header.Set("Authorization", "Bearer "+testToken)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	return rec
}

func (s testServer) json(t *testing.T, method, path string, body any, status int, out any) {
	t.Helper()
	var reader io.Reader
	ct := ""
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader, ct = bytes.NewReader(data), "application/json"
	}
	rec := s.do(t, method, path, ct, reader)
	if rec.Code != status {
		t.Fatalf("%s %s: got status %d, want %d: %s", method, path, rec.Code, status, rec.Body)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder, status int) Problem {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("got status %d, want %d: %s", rec.Code, status, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("got content type %q, want application/problem+json", ct)
	}
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p.Status != status || p.Title == "" || p.Detail == "" || p.Type == "" || p.Fix == "" {
		t.Fatalf("problem has empty fields: %+v", p)
	}
	return p
}

// waitJob reads a job until it is done and returns it.
func (s testServer) waitJob(t *testing.T, id string) Job {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var j Job
		s.json(t, http.MethodGet, "/api/v1/jobs/"+id, nil, http.StatusOK, &j)
		if j.Status.Done() {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s is still %s", id, j.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWrongHostIsRejected(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{"index.html": {Data: []byte("app")}}, true)
	for _, path := range []string{"/api/v1/workspace", "/"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "evil.example:8740"
		req.Header.Set("Authorization", "Bearer "+testToken)
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: got status %d, want 403", path, rec.Code)
		}
	}
}

func TestMissingOrWrongTokenIsRejected(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	for name, auth := range map[string]string{"missing": "", "wrong": "Bearer nope"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/workspace", nil)
		req.Host = testHost
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		rec := httptest.NewRecorder()
		s.h.ServeHTTP(rec, req)
		decodeProblem(t, rec, http.StatusUnauthorized)
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s token: the answer has a CORS header", name)
		}
	}
}

func TestTokenInURLBecomesACookie(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{"index.html": {Data: []byte("app")}}, true)
	req := httptest.NewRequest(http.MethodGet, "/explore?token="+testToken+"&view=1", nil)
	req.Host = testHost
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/explore?view=1" {
		t.Fatalf("got %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != TokenCookie || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("got cookies %+v", cookies)
	}
	api := httptest.NewRequest(http.MethodGet, "/api/v1/workspace", nil)
	api.Host = testHost
	api.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	s.h.ServeHTTP(rec, api)
	if rec.Code != http.StatusOK {
		t.Fatalf("API call with the cookie: got %d", rec.Code)
	}
	bad := httptest.NewRequest(http.MethodGet, "/?token=wrong", nil)
	bad.Host = testHost
	rec = httptest.NewRecorder()
	s.h.ServeHTTP(rec, bad)
	if rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("wrong token in URL: got %d and cookies %v", rec.Code, rec.Result().Cookies())
	}
}

func TestRequestValidationIsAProblem(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	for name, body := range map[string]string{
		"period ends first": `{"period":{"from":"2026-09-30","to":"2026-09-01"}}`,
		"unknown measure":   `{"period":{"from":"2026-09-01","to":"2026-09-30"},"measure":"amortized"}`,
		"bad dimension":     `{"period":{"from":"2026-09-01","to":"2026-09-30"},"dimension":"currency"}`,
		"top_n too large":   `{"period":{"from":"2026-09-01","to":"2026-09-30"},"dimension":"service","top_n":1000}`,
		"no period":         `{"dimension":"service"}`,
		"tag not lowercase": `{"period":{"from":"2026-09-01","to":"2026-09-30"},"dimension":"tag:Env"}`,
	} {
		rec := s.do(t, http.MethodPost, "/api/v1/query/breakdown", "application/json", strings.NewReader(body))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: got %d", name, rec.Code)
			continue
		}
		decodeProblem(t, rec, http.StatusUnprocessableEntity)
	}
}

func TestUnknownAPIPathIsAProblem(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}}, true)
	decodeProblem(t, s.do(t, http.MethodGet, "/api/v1/nothing", "", nil), http.StatusNotFound)
}

func TestOpenAPIDocumentIsServed(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	rec := s.do(t, http.MethodGet, "/api/v1/openapi.json", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d", rec.Code)
	}
	var doc struct {
		OpenAPI string `json:"openapi"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI != "3.1.0" {
		t.Fatalf("got OpenAPI version %q, want 3.1.0", doc.OpenAPI)
	}
}

func TestUIWithoutBuild(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{".gitkeep": {}}, true)
	rec := s.do(t, http.MethodGet, "/", "", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "make build") {
		t.Fatalf("got %d %q", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("got content type %q", ct)
	}
}

func TestUIServesFilesAndRoutes(t *testing.T) {
	ui := fstest.MapFS{
		"index.html":    {Data: []byte("<html>app</html>")},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	s := newTestServer(t, ui, true)
	for path, want := range map[string]string{
		"/":              "<html>app</html>",
		"/explore":       "<html>app</html>",
		"/data/imports/": "<html>app</html>",
		"/assets/app.js": "console.log(1)",
	} {
		rec := s.do(t, http.MethodGet, path, "", nil)
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("%s: got %d %q, want %q", path, rec.Code, rec.Body, want)
		}
	}
	if rec := s.do(t, http.MethodPost, "/explore", "", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /explore: got %d", rec.Code)
	}
}

func TestOpenAPIHasAllOperations(t *testing.T) {
	want := []string{
		"get-workspace", "get-coverage",
		"list-jobs", "get-job", "stream-job-events", "cancel-job",
		"upload-import", "import-from-path", "import-sample", "list-imports", "get-import",
		"set-import-mapping", "validate-import", "commit-import", "cancel-import", "delete-import",
		"download-rejected-rows", "download-changed-rows",
		"list-mappings", "create-mapping", "update-mapping", "delete-mapping", "export-mapping", "import-mapping",
		"query-summary", "query-breakdown", "query-trend", "query-compare", "query-contributors",
		"query-records", "export-records-csv",
		"list-views", "create-view", "update-view", "delete-view",
		"get-settings", "update-settings",
		"start-analysis-run", "list-analysis-runs", "list-rules", "update-rule",
		"list-findings", "get-finding", "review-finding", "undo-review",
		"list-suppressions", "delete-suppression", "restore-suppression",
		"create-report", "preview-report", "list-reports", "download-report", "delete-report", "restore-report",
		"get-ai-status", "get-ai-settings", "update-ai-settings", "set-ai-key", "delete-ai-key", "test-ai-provider",
		"preview-ai-question", "create-ai-conversation", "list-ai-conversations", "get-ai-conversation", "ask-ai",
		"list-ai-log", "get-ai-log-entry", "delete-ai-log", "restore-ai-log",
		"list-unlinked-resources", "list-resource-links", "change-resource-links", "list-billing-resources",
		"list-identity-patterns", "replace-identity-patterns", "preview-identity-pattern",
		"query-metric-summary", "query-metric-samples", "export-metric-samples-csv", "query-inventory-records",
		"change-assumption", "reset-assumption", "list-prices", "create-price", "update-price", "delete-price", "query-unit-cost", "query-metric-daily",
		"list-connectors", "get-connector-policy", "get-connector-setup", "list-connections", "create-connection", "get-connection", "change-connection",
		"delete-connection", "restore-connection", "set-connection-secret", "delete-connection-secret", "test-connection",
		"fetch-connection", "list-connection-fetches",
		"list-plugins", "get-plugin", "change-plugin", "remove-plugin",
	}
	var got []string
	for _, item := range OpenAPI().Paths {
		if item.Get != nil {
			got = append(got, item.Get.OperationID)
		}
		if item.Post != nil {
			got = append(got, item.Post.OperationID)
		}
		if item.Put != nil {
			got = append(got, item.Put.OperationID)
		}
		if item.Delete != nil {
			got = append(got, item.Delete.OperationID)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("operations differ:\ngot  %v\nwant %v", got, want)
	}
}

func TestJobOperationsAnswerAccepted(t *testing.T) {
	doc := OpenAPI()
	for path, method := range map[string]string{
		Prefix + "/imports/sample":            http.MethodPost,
		Prefix + "/imports/{id}/validate":     http.MethodPost,
		Prefix + "/imports/{id}/commit":       http.MethodPost,
		Prefix + "/imports/{id}":              http.MethodDelete,
		Prefix + "/analysis-runs":             http.MethodPost,
		Prefix + "/ai/conversations/{id}/ask": http.MethodPost,
	} {
		op := doc.Paths[path].Post
		if method == http.MethodDelete {
			op = doc.Paths[path].Delete
		}
		if _, ok := op.Responses["202"]; !ok {
			t.Errorf("%s %s has no 202 response", method, path)
		}
	}
}

const billingCSV = "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId\n" +
	"2026-09-01,10.00,USD,Compute,aws,acct-1,=HYPERLINK(\"http://evil\")\n" +
	"2026-09-02,5.50,USD,Storage,aws,acct-1,bucket-1\n" +
	"2026-09-03,oops,USD,Storage,aws,acct-1,bucket-1\n"

func multipartBody(t *testing.T, name string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, w.FormDataContentType()
}

// importFlow uploads a file, accepts the proposed mapping, validates, and commits it.
func importFlow(t *testing.T, s testServer, name string, data []byte) ImportDetail {
	t.Helper()
	body, ct := multipartBody(t, name, data)
	rec := s.do(t, http.MethodPost, "/api/v1/imports", ct, body)
	var received ReceiveResult
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &received) != nil {
		t.Fatalf("upload: got %d %s", rec.Code, rec.Body)
	}
	id := received.Import.ID
	if received.Outcome != ReceiveNew || received.Import.Mapping == nil || len(received.Import.PreviewRows) == 0 {
		t.Fatalf("got %+v", received)
	}
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/mapping", SetMappingRequest{Mapping: *received.Import.Mapping}, http.StatusOK, nil)
	var accepted JobAccepted
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/validate", nil, http.StatusAccepted, &accepted)
	if j := s.waitJob(t, accepted.Job.ID); j.Status != domain.JobSucceeded {
		t.Fatalf("validation job: %+v", j)
	}
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/commit", CommitRequest{}, http.StatusAccepted, &accepted)
	if j := s.waitJob(t, accepted.Job.ID); j.Status != domain.JobSucceeded || j.NextJobID == "" {
		t.Fatalf("commit job, with the analysis job that it started: %+v", j)
	} else if next := s.waitJob(t, j.NextJobID); next.Kind != domain.JobAnalysisRun {
		t.Fatalf("next job: %+v", next)
	}
	var detail ImportDetail
	s.json(t, http.MethodGet, "/api/v1/imports/"+id, nil, http.StatusOK, &detail)
	return detail
}

func TestImportFlowOverHTTP(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	// Larger than the default body limit of huma, which must not apply to uploads.
	big := []byte(billingCSV + strings.Repeat("2026-09-04,0.01,USD,DNS,aws,acct-1,\n", 60000))
	detail := importFlow(t, s, "billing.csv", big)
	if detail.State != domain.ImportCommitted || detail.RowsNew != 60002 || detail.RowsRejected != 1 || detail.RecordCount != 60002 {
		t.Fatalf("got %+v", detail.ImportSummary)
	}
	if len(detail.Totals) != 1 || detail.Totals[0].Amount.Amount.String() != "615.5000000000" {
		t.Fatalf("got totals %+v", detail.Totals)
	}
	if len(detail.Events) != 5 || detail.Validation == nil || len(detail.Validation.Problems) == 0 {
		t.Fatalf("got %d events and validation %+v", len(detail.Events), detail.Validation)
	}
	var ws Workspace
	s.json(t, http.MethodGet, "/api/v1/workspace", nil, http.StatusOK, &ws)
	if ws.Empty {
		t.Fatal("workspace is empty after a commit")
	}

	rec := s.do(t, http.MethodGet, "/api/v1/imports/"+detail.ID+"/rejected.csv", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "oops") || !strings.Contains(rec.Header().Get("Content-Disposition"), "billing-rejected.csv") {
		t.Fatalf("rejected rows: %d %s", rec.Code, rec.Body)
	}

	body := `{"period":{"from":"2026-09-01","to":"2026-09-30"}}`
	rec = s.do(t, http.MethodPost, "/api/v1/query/records.csv", "application/json", strings.NewReader(body))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `'=HYPERLINK`) {
		t.Fatalf("records CSV must escape formulas: %d %s", rec.Code, rec.Body.String()[:200])
	}

	var summary analytics.SummaryResponse
	s.json(t, http.MethodPost, "/api/v1/query/summary", json.RawMessage(body), http.StatusOK, &summary)
	if len(summary.Groups) != 1 || summary.Groups[0].Net.Amount.String() != "615.5000000000" || summary.MainCurrency != "USD" {
		t.Fatalf("got %+v", summary)
	}
	if summary.QueryRef.Function != domain.QuerySummary || !strings.Contains(string(summary.QueryRef.Params), `"measure":"effective"`) {
		t.Fatalf("query reference: %s", summary.QueryRef.Params)
	}

	var accepted JobAccepted
	s.json(t, http.MethodDelete, "/api/v1/imports/"+detail.ID, nil, http.StatusAccepted, &accepted)
	if j := s.waitJob(t, accepted.Job.ID); j.Status != domain.JobSucceeded {
		t.Fatalf("delete job: %+v", j)
	}
	s.json(t, http.MethodPost, "/api/v1/query/summary", json.RawMessage(body), http.StatusOK, &summary)
	if len(summary.Groups) != 0 {
		t.Fatalf("got %+v after the deletion", summary.Groups)
	}
}

func TestSameUploadIsAlreadyImported(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	first := importFlow(t, s, "billing.csv", []byte(billingCSV))
	body, ct := multipartBody(t, "copy.csv", []byte(billingCSV))
	var received ReceiveResult
	rec := s.do(t, http.MethodPost, "/api/v1/imports", ct, body)
	if err := json.Unmarshal(rec.Body.Bytes(), &received); err != nil {
		t.Fatal(err)
	}
	if received.Outcome != ReceiveDuplicate || received.Import.ID != first.ID {
		t.Fatalf("got %+v", received)
	}
}

func TestUploadErrors(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/imports", "text/csv", strings.NewReader("a,b")), http.StatusUnsupportedMediaType)
	body, ct := multipartBody(t, "billing.xlsx", []byte("x"))
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/imports", ct, body), http.StatusUnsupportedMediaType)
	s.json(t, http.MethodPut, "/api/v1/settings", Settings{
		SettleWindowDays: 2, ReportingTimeZone: "UTC", UploadLimitBytes: 1 << 20, NumberFormat: "system", Theme: ThemeSystem,
		LookbackWindowDays: 90,
	}, http.StatusOK, nil)
	body, ct = multipartBody(t, "big.csv", bytes.Repeat([]byte("a,b\n"), 1<<19))
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/imports", ct, body), http.StatusRequestEntityTooLarge)
}

func TestCommitWithConflictsNeedsAChoice(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	importFlow(t, s, "first.csv", []byte(billingCSV))
	restated := strings.Replace(billingCSV, "5.50", "6.00", 1)
	body, ct := multipartBody(t, "second.csv", []byte(restated))
	var received ReceiveResult
	if err := json.Unmarshal(s.do(t, http.MethodPost, "/api/v1/imports", ct, body).Body.Bytes(), &received); err != nil {
		t.Fatal(err)
	}
	id := received.Import.ID
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/mapping", SetMappingRequest{Mapping: *received.Import.Mapping}, http.StatusOK, nil)
	var accepted JobAccepted
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/validate", nil, http.StatusAccepted, &accepted)
	s.waitJob(t, accepted.Job.ID)
	var detail ImportDetail
	s.json(t, http.MethodGet, "/api/v1/imports/"+id, nil, http.StatusOK, &detail)
	if detail.RowsConflict != 1 || len(detail.Partitions) != 1 || detail.Partitions[0].RowsConflict != 1 {
		t.Fatalf("got %+v", detail.ImportSummary)
	}
	changed := ProblemExample{SourceRow: 3, ChargeDate: "2026-09-02", Service: "Storage", Cost: "6.00 USD", Value: "5.50 USD"}
	if len(detail.ConflictExamples) != 1 || detail.ConflictExamples[0] != changed {
		t.Fatalf("got changed rows %+v, want %+v", detail.ConflictExamples, changed)
	}
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/imports/"+id+"/commit", "application/json", strings.NewReader(`{}`)), http.StatusUnprocessableEntity)
	s.json(t, http.MethodPost, "/api/v1/imports/"+id+"/commit", CommitRequest{ConflictChoice: domain.ConflictReplace}, http.StatusAccepted, &accepted)
	if j := s.waitJob(t, accepted.Job.ID); j.Status != domain.JobSucceeded {
		t.Fatalf("commit job: %+v", j)
	}
	s.json(t, http.MethodGet, "/api/v1/imports/"+id, nil, http.StatusOK, &detail)
	if detail.SupersededRecords != 2 || !detail.Partitions[0].Replaced || detail.ConflictChoice != StoredConflictChoice(domain.ConflictReplace) {
		t.Fatalf("got %+v", detail)
	}
	// Only the restated row changed: the deletion restores 5.50 and removes 6.00.
	if len(detail.DeleteChange) != 1 || detail.DeleteChange[0].Amount.Amount.String() != "-0.5000000000" {
		t.Fatalf("got delete change %+v", detail.DeleteChange)
	}
}

func TestImportFromPathIsOffWhenNotLocal(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, false)
	rec := s.do(t, http.MethodPost, "/api/v1/imports/from-path", "application/json", strings.NewReader(`{"path":"/tmp/billing.csv"}`))
	decodeProblem(t, rec, http.StatusForbidden)
}

func TestImportFromPath(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	path := filepath.Join(t.TempDir(), "billing.csv")
	if err := os.WriteFile(path, []byte(billingCSV), 0o600); err != nil {
		t.Fatal(err)
	}
	var received ReceiveResult
	s.json(t, http.MethodPost, "/api/v1/imports/from-path", ImportFromPathRequest{Path: path}, http.StatusOK, &received)
	if received.Outcome != ReceiveNew || received.Import.InputMethod != domain.InputPath {
		t.Fatalf("got %+v", received)
	}
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/imports/from-path", "application/json",
		strings.NewReader(`{"path":"`+filepath.Join(t.TempDir(), "missing.csv")+`"}`)), http.StatusNotFound)
}

func TestJobEventsStream(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	var accepted JobAccepted
	s.json(t, http.MethodPost, "/api/v1/imports/sample", nil, http.StatusAccepted, &accepted)
	rec := s.do(t, http.MethodGet, "/api/v1/jobs/"+accepted.Job.ID+"/events", "", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	events := strings.Split(strings.TrimSpace(rec.Body.String()), "\n\n")
	last := events[len(events)-1]
	data, ok := strings.CutPrefix(strings.SplitN(last, "\n", 2)[1], "data: ")
	if !strings.HasPrefix(last, "event: job\n") || !ok {
		t.Fatalf("got event %q", last)
	}
	var j Job
	if err := json.Unmarshal([]byte(data), &j); err != nil {
		t.Fatal(err)
	}
	if j.Status != domain.JobSucceeded || j.ImportID == "" || !strings.HasPrefix(j.Summary, "Imported the sample data") {
		t.Fatalf("got last event %+v", j)
	}
	for query, want := range map[string]int{"status=succeeded": 1, "status=failed,cancelled": 0, "limit=1": 1} {
		var list JobList
		s.json(t, http.MethodGet, "/api/v1/jobs?"+query, nil, http.StatusOK, &list)
		if len(list.Jobs) != want {
			t.Errorf("%s: got %d jobs, want %d", query, len(list.Jobs), want)
		}
	}
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/imports/sample", "", nil), http.StatusConflict)
	decodeProblem(t, s.do(t, http.MethodGet, "/api/v1/jobs/nothing/events", "", nil), http.StatusNotFound)
}

func TestSettingsRoundTrip(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	var got Settings
	s.json(t, http.MethodGet, "/api/v1/settings", nil, http.StatusOK, &got)
	if got.SettleWindowDays != 2 || got.UploadLimitBytes != 2<<30 || got.Theme != ThemeSystem || got.NumberFormat != "system" || got.LookbackWindowDays != 90 {
		t.Fatalf("got defaults %+v", got)
	}
	want := Settings{SettleWindowDays: 3, ReportingTimeZone: "America/Los_Angeles", UploadLimitBytes: 5 << 20, NumberFormat: "de-DE", Theme: ThemeDark, LookbackWindowDays: 60}
	s.json(t, http.MethodPut, "/api/v1/settings", want, http.StatusOK, &got)
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// Each error is full sentences, with the limit in groups of thousands, and never repeats the value.
	for detail, change := range map[string]func(*Settings){
		"reporting_time_zone is not a time zone.":       func(v *Settings) { v.ReportingTimeZone = "Mars/Base" },
		"number_format is not a known locale.":          func(v *Settings) { v.NumberFormat = "xx" },
		"upload_limit_bytes must be 1,048,576 or more.": func(v *Settings) { v.UploadLimitBytes = 1 },
		"settle_window_days must be 0 or more.":         func(v *Settings) { v.SettleWindowDays = -1 },
	} {
		bad := want
		change(&bad)
		data, _ := json.Marshal(bad)
		rec := s.do(t, http.MethodPut, "/api/v1/settings", "application/json", bytes.NewReader(data))
		p := decodeProblem(t, rec, http.StatusUnprocessableEntity)
		if p.Detail != detail || strings.Contains(rec.Body.String(), "Mars") || strings.Contains(rec.Body.String(), `"xx"`) {
			t.Errorf("got %+v, want %q", p, detail)
		}
	}
	for _, format := range []string{"system", "en", "zh-Hant-TW"} {
		good := want
		good.NumberFormat = format
		s.json(t, http.MethodPut, "/api/v1/settings", good, http.StatusOK, &got)
	}
}

func TestSavedViews(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	var v SavedView
	s.json(t, http.MethodPost, "/api/v1/views", SavedViewRequest{Name: "Storage", Query: map[string]any{"by": "service"}}, http.StatusCreated, &v)
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/views", "application/json", strings.NewReader(`{"name":"storage","query":{}}`)), http.StatusConflict)
	s.json(t, http.MethodPut, "/api/v1/views/"+v.ID, SavedViewRequest{Name: "Storage by day", Query: map[string]any{"grain": "day"}}, http.StatusOK, &v)
	var list SavedViewList
	s.json(t, http.MethodGet, "/api/v1/views", nil, http.StatusOK, &list)
	if len(list.Views) != 1 || list.Views[0].Name != "Storage by day" || list.Views[0].Query["grain"] != "day" {
		t.Fatalf("got %+v", list)
	}
	s.json(t, http.MethodDelete, "/api/v1/views/"+v.ID, nil, http.StatusNoContent, nil)
	decodeProblem(t, s.do(t, http.MethodDelete, "/api/v1/views/"+v.ID, "", nil), http.StatusNotFound)
}

func TestMappingProfiles(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	var list MappingProfileList
	s.json(t, http.MethodGet, "/api/v1/mappings", nil, http.StatusOK, &list)
	// The built-in profiles: generic, sample data, Google Cloud, the AWS Cost and Usage Report, AWS CUR 2.0, generic metrics, and generic inventory.
	if len(list.Profiles) != 7 || !list.Profiles[0].BuiltIn || !list.Profiles[6].BuiltIn {
		t.Fatalf("got %+v", list)
	}
	builtIn := list.Profiles[0]
	decodeProblem(t, s.do(t, http.MethodDelete, "/api/v1/mappings/"+builtIn.ID, "", nil), http.StatusConflict)

	var p MappingProfile
	s.json(t, http.MethodPost, "/api/v1/mappings", MappingProfileRequest{Name: "Mine", Mapping: builtIn.Mapping}, http.StatusCreated, &p)
	rec := s.do(t, http.MethodGet, "/api/v1/mappings/"+p.ID+"/export", "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "name: Mine") {
		t.Fatalf("export: %d %s", rec.Code, rec.Body)
	}
	definition := strings.Replace(rec.Body.String(), "name: Mine", "name: Mine again", 1)
	var imported MappingProfile
	s.json(t, http.MethodPost, "/api/v1/mappings/import", MappingProfileImportRequest{Definition: definition}, http.StatusCreated, &imported)
	if imported.Name != "Mine again" || len(imported.Mapping.Fields) != len(builtIn.Mapping.Fields) {
		t.Fatalf("got %+v", imported)
	}
	// A profile without decimal_separator, as all profiles were before the field existed, reads amounts with a point.
	if imported.Mapping.DecimalSeparator != "" {
		t.Fatalf("got decimal separator %q, want none", imported.Mapping.DecimalSeparator)
	}
	comma := builtIn.Mapping
	comma.DecimalSeparator = domain.DecimalComma
	var withComma MappingProfile
	s.json(t, http.MethodPost, "/api/v1/mappings", MappingProfileRequest{Name: "Comma", Mapping: comma}, http.StatusCreated, &withComma)
	rec = s.do(t, http.MethodGet, "/api/v1/mappings/"+withComma.ID+"/export", "", nil)
	if !strings.Contains(rec.Body.String(), "decimal_separator: comma") {
		t.Fatalf("export: %s", rec.Body)
	}
	definition = strings.Replace(rec.Body.String(), "name: Comma", "name: Comma again", 1)
	s.json(t, http.MethodPost, "/api/v1/mappings/import", MappingProfileImportRequest{Definition: definition}, http.StatusCreated, &imported)
	if imported.Mapping.DecimalSeparator != domain.DecimalComma {
		t.Fatalf("got decimal separator %q after the import, want comma", imported.Mapping.DecimalSeparator)
	}
	s.json(t, http.MethodPut, "/api/v1/mappings/"+p.ID, MappingProfileRequest{Name: "Renamed", Mapping: builtIn.Mapping}, http.StatusOK, &p)
	if p.Version != 2 {
		t.Fatalf("got version %d, want 2", p.Version)
	}
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/mappings/import", "application/json", strings.NewReader(`{"definition":"name: x"}`)), http.StatusUnprocessableEntity)
	s.json(t, http.MethodDelete, "/api/v1/mappings/"+p.ID, nil, http.StatusNoContent, nil)
}

func TestRecordsScopeKeepsOneCurrency(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	mixed := "ChargePeriodStart,BilledCost,BillingCurrency,ServiceName,ProviderName,BillingAccountId,ResourceId\n" +
		"2026-09-01,10.00,USD,Compute,aws,acct-1,vm-1\n" +
		"2026-09-02,5.50,USD,Storage,aws,acct-1,bucket-1\n" +
		"2026-09-02,7.00,EUR,Compute,aws,acct-2,vm-2\n"
	importFlow(t, s, "mixed.csv", []byte(mixed))
	body := `{"period":{"from":"2026-09-01","to":"2026-09-30"},"scope":{"currencies":["USD"]}}`

	var records analytics.RecordsResponse
	s.json(t, http.MethodPost, "/api/v1/query/records", json.RawMessage(body), http.StatusOK, &records)
	if records.TotalCount != 2 || len(records.Records) != 2 {
		t.Fatalf("got total %d and %d records, want 2", records.TotalCount, len(records.Records))
	}
	for _, r := range records.Records {
		if r.BilledCost.Currency != "USD" {
			t.Fatalf("got a %s record", r.BilledCost.Currency)
		}
	}

	rec := s.do(t, http.MethodPost, "/api/v1/query/records.csv", "application/json", strings.NewReader(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("records CSV: %d %s", rec.Code, rec.Body)
	}
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 3 || strings.Contains(rec.Body.String(), "EUR") {
		t.Fatalf("records CSV must have a header and 2 USD rows: %s", rec.Body)
	}

	bad := `{"period":{"from":"2026-09-01","to":"2026-09-30"},"scope":{"currencies":["XYZ"]}}`
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/query/records", "application/json", strings.NewReader(bad)), http.StatusUnprocessableEntity)
}

func TestAnalysisRunCountsNewFindings(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	analyzeSample(t, s)
	var list FindingList
	s.json(t, http.MethodGet, "/api/v1/findings", nil, http.StatusOK, &list)
	var runs AnalysisRunList
	s.json(t, http.MethodGet, "/api/v1/analysis-runs", nil, http.StatusOK, &runs)
	if list.Total == 0 || runs.Runs[0].NewFindings != list.Total {
		t.Fatalf("got %d new findings, want %d", runs.Runs[0].NewFindings, list.Total)
	}
	var accepted JobAccepted
	s.json(t, http.MethodPost, "/api/v1/analysis-runs", nil, http.StatusAccepted, &accepted)
	s.waitJob(t, accepted.Job.ID)
	s.json(t, http.MethodGet, "/api/v1/analysis-runs", nil, http.StatusOK, &runs)
	if runs.Runs[0].NewFindings != 0 {
		t.Fatalf("a second run found %d new findings, want 0", runs.Runs[0].NewFindings)
	}
}

func TestCancelAfterTheCommitKeepsTheImport(t *testing.T) {
	s := newTestServer(t, fstest.MapFS{}, true)
	detail := importFlow(t, s, "billing.csv", []byte(billingCSV))
	var after ImportDetail
	s.json(t, http.MethodPost, "/api/v1/imports/"+detail.ID+"/cancel", nil, http.StatusOK, &after)
	if after.State != domain.ImportCommitted || after.RecordCount != detail.RecordCount {
		t.Fatalf("got %+v", after.ImportSummary)
	}
}
