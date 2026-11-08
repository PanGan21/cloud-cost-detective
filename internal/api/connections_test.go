package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// testConnector is a connector with an address and a CA file. Its test passes and its fetch reads nothing.
type testConnector struct{}

func (testConnector) ID() string                                { return "test" }
func (testConnector) Permissions() []string                     { return []string{"Read the test API."} }
func (testConnector) AllowedOperations() []connectors.Operation { return nil }
func (testConnector) Produces() []domain.ImportKind             { return []domain.ImportKind{domain.KindMetrics} }
func (testConnector) Check(json.RawMessage) []connectors.FieldError {
	return nil
}
func (testConnector) Target(json.RawMessage) string { return "127.0.0.1:9999" }

func (testConnector) Describe() connectors.Description {
	return connectors.Description{
		Name: "Test", Description: "A connector for tests.", DefaultIntervalHours: 24, MaxIntervalHours: 168,
		Fields: []connectors.Field{
			{Name: "url", Label: "Address", Type: connectors.FieldURL, Default: "http://127.0.0.1:9999", Required: true},
			{Name: "secret", Label: "Token", Type: connectors.FieldSecret},
			{Name: "ca_file", Label: "CA file", Type: connectors.FieldPath, Default: "", LocalPath: true},
		},
	}
}

func (testConnector) Test(context.Context, connectors.Connection) (connectors.TestResult, error) {
	return connectors.TestResult{Lines: []connectors.TestLine{{State: connectors.TestPassed, Text: "Connected."}}}, nil
}

func (testConnector) Fetch(context.Context, connectors.Connection, connectors.FetchRequest) (connectors.FetchResult, error) {
	return connectors.FetchResult{}, nil
}

func TestConnectionsOverHTTP(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	s := newTestServer(t, nil, true)
	var list ConnectorList
	s.json(t, http.MethodGet, "/api/v1/connectors", nil, http.StatusOK, &list)
	if len(list.Connectors) != 1 || list.Connectors[0].PolicyFile != "test.md" || !list.Connectors[0].Available || len(list.Connectors[0].Fields) != 3 {
		t.Fatalf("got %+v", list)
	}
	var policy ConnectorPolicy
	s.json(t, http.MethodGet, "/api/v1/connectors/test/policy", nil, http.StatusOK, &policy)
	if policy.Text != "# Test policy" {
		t.Fatalf("got %+v", policy)
	}
	var c Connection
	s.json(t, http.MethodPost, "/api/v1/connections", map[string]any{"connector": "test"}, http.StatusCreated, &c)
	if c.Name != "Test" || c.Config["url"] != "http://127.0.0.1:9999" || c.Ready || c.SecretStore != secrets.StoreNone || !c.HasSecret {
		t.Fatalf("got %+v", c)
	}
	s.json(t, http.MethodPut, "/api/v1/connections/"+c.ID+"/secret", map[string]any{"secret": "s3cret"}, http.StatusOK, &c)
	if !c.SecretSet || c.SecretStore != secrets.StoreFile {
		t.Fatalf("got %+v", c)
	}
	id := c.ID
	s.json(t, http.MethodPut, "/api/v1/connections/"+c.ID, map[string]any{"config": map[string]any{"url": "http://127.0.0.1:9998", "ca_file": "/tmp/ca.pem"}}, http.StatusOK, &c)
	s.json(t, http.MethodPut, "/api/v1/connections/"+c.ID+"/secret", map[string]any{"secret": "s3cret"}, http.StatusOK, &c)
	c = Connection{}
	s.json(t, http.MethodPut, "/api/v1/connections/"+id, map[string]any{"interval_hours": 12}, http.StatusOK, &c)
	if c.IntervalHours != 12 || c.SecretRemoved || !c.SecretSet || c.Config["url"] != "http://127.0.0.1:9998" || c.Config["ca_file"] != "/tmp/ca.pem" {
		t.Fatalf("a change of the interval changed more: got %+v", c)
	}
	var test ConnectionTest
	s.json(t, http.MethodPost, "/api/v1/connections/"+c.ID+"/test", nil, http.StatusOK, &test)
	if !test.Ready || len(test.Checks) != 1 {
		t.Fatalf("got %+v", test)
	}
	s.json(t, http.MethodPut, "/api/v1/connections/"+c.ID, map[string]any{"config": map[string]any{"url": "http://localhost:9999"}}, http.StatusOK, &c)
	if !c.SecretRemoved || c.SecretSet || c.TestResult != nil || c.Ready {
		t.Fatalf("got %+v", c)
	}
	if strings.Contains(s.do(t, http.MethodGet, "/api/v1/connections", "", nil).Body.String(), "s3cret") {
		t.Fatal("the list shows the secret")
	}
	var accepted JobAccepted
	s.json(t, http.MethodPost, "/api/v1/connections/"+c.ID+"/fetch", nil, http.StatusAccepted, &accepted)
	if accepted.Job.Kind != domain.JobConnectorFetch {
		t.Fatalf("got %+v", accepted)
	}
	if _, err := s.jobs.Wait(context.Background(), accepted.Job.ID); err != nil {
		t.Fatal(err)
	}
	var fetches FetchList
	s.json(t, http.MethodGet, "/api/v1/connections/"+c.ID+"/fetches", nil, http.StatusOK, &fetches)
	if len(fetches.Fetches) != 1 || fetches.Fetches[0].Status != domain.JobSucceeded || len(fetches.Fetches[0].Notes) != 0 || len(fetches.Fetches[0].Rows) != 0 {
		t.Fatalf("got %+v", fetches)
	}
	var job Job
	s.json(t, http.MethodGet, "/api/v1/jobs/"+accepted.Job.ID, nil, http.StatusOK, &job)
	if job.FetchRunID != fetches.Fetches[0].ID {
		t.Fatalf("got %+v", job)
	}
	var imports ImportList
	s.json(t, http.MethodGet, "/api/v1/imports?connection=none", nil, http.StatusOK, &imports)
	if len(imports.Imports) != 0 {
		t.Fatalf("got %+v", imports)
	}
	s.json(t, http.MethodDelete, "/api/v1/connections/"+c.ID, nil, http.StatusNoContent, nil)
	decodeProblem(t, s.do(t, http.MethodGet, "/api/v1/connections/"+c.ID, "", nil), http.StatusNotFound)
	s.json(t, http.MethodPost, "/api/v1/connections", map[string]any{"connector": "test"}, http.StatusCreated, nil)
	p := decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/connections/"+c.ID+"/restore", "", nil), http.StatusConflict)
	if p.Type != connectors.ProblemNameTaken || p.Fix != "Rename that connection, then undo the delete again." {
		t.Fatalf("got %+v", p)
	}
}

func TestConnectionProblems(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	s := newTestServer(t, nil, true)
	const marker = "MARKER-77"
	body := `{"connector":"test","config":{"url":"https://user:` + marker + `@example.com"}}`
	rec := s.do(t, http.MethodPost, "/api/v1/connections", "application/json", strings.NewReader(body))
	p := decodeProblem(t, rec, http.StatusUnprocessableEntity)
	if p.Type != connectors.ProblemInvalid || p.Detail != "The address must not contain a user name or a password." ||
		len(p.Errors) != 1 || p.Errors[0].Location != "body.config.url" || strings.Contains(rec.Body.String(), marker) {
		t.Fatalf("got %s", rec.Body)
	}
	rec = s.do(t, http.MethodPost, "/api/v1/connections", "application/json", strings.NewReader(`{"connector":"test","config":{"`+marker+`":1}}`))
	if p := decodeProblem(t, rec, http.StatusUnprocessableEntity); p.Type != connectors.ProblemInvalid || strings.Contains(rec.Body.String(), marker) {
		t.Fatalf("got %s", rec.Body)
	}
	s.json(t, http.MethodPost, "/api/v1/connections", map[string]any{"connector": "test", "name": "Prod"}, http.StatusCreated, nil)
	p = decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/connections", "application/json", strings.NewReader(`{"connector":"test","name":"prod"}`)), http.StatusConflict)
	if p.Type != connectors.ProblemNameTaken {
		t.Fatalf("got %+v", p)
	}
	p = decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/connections/nosuch/test", "", nil), http.StatusNotFound)
	if p.Detail != "This connection does not exist. Maybe someone deleted it." {
		t.Fatalf("got %+v", p)
	}
	p = decodeProblem(t, s.do(t, http.MethodGet, "/api/v1/connectors/nosuch/policy", "", nil), http.StatusNotFound)
	if p.Detail != "This connection type does not exist." {
		t.Fatalf("got %+v", p)
	}
	var c Connection
	s.json(t, http.MethodPost, "/api/v1/connections", map[string]any{"connector": "test"}, http.StatusCreated, &c)
	p = decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/connections/"+c.ID+"/restore", "", nil), http.StatusConflict)
	if p.Detail != "This connection is not deleted." || strings.Contains(p.Detail, c.ID) {
		t.Fatalf("got %+v", p)
	}
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/connections/"+c.ID+"/fetch?trigger=schedule", "", nil), http.StatusUnprocessableEntity)
	bad := `{"name":" ","interval_hours":999,"config":{"url":"https://user:` + marker + `@example.com"}}`
	for _, req := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/v1/connections/" + c.ID, bad},
		{http.MethodPost, "/api/v1/connections", `{"connector":"test",` + bad[1:]},
	} {
		rec = s.do(t, req.method, req.path, "application/json", strings.NewReader(req.body))
		p = decodeProblem(t, rec, http.StatusUnprocessableEntity)
		var locations []string
		for _, e := range p.Errors {
			locations = append(locations, e.Location)
		}
		if !slices.Equal(locations, []string{"body.name", "body.interval_hours", "body.config.url"}) || strings.Contains(rec.Body.String(), marker) {
			t.Fatalf("%s %s: all fields must have an error, got %s", req.method, req.path, rec.Body)
		}
	}
}

func TestCAFileNeedsALocalServer(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	s := newTestServer(t, nil, false)
	rec := s.do(t, http.MethodPost, "/api/v1/connections", "application/json", strings.NewReader(`{"connector":"test","config":{"ca_file":"/tmp/ca.pem"}}`))
	if p := decodeProblem(t, rec, http.StatusForbidden); p.Type != connectors.ProblemLocalFilesOff {
		t.Fatalf("got %+v", p)
	}
	s.json(t, http.MethodPost, "/api/v1/connections", map[string]any{"connector": "test"}, http.StatusCreated, nil)
}

func TestFetchRowShowsOnlyProblemsToAct(t *testing.T) {
	got := fetchProblems([]storage.Problem{
		{Code: domain.ProblemRequiredFieldEmpty, Level: domain.LevelError, Message: "Cost is empty."},
		{Code: domain.ProblemOptionalFieldEmpty, Level: domain.LevelWarning, Message: "Usage unit is empty."},
		{Code: domain.ProblemPercentOutOfRange, Level: domain.LevelWarning, Message: "Percent values are below 0 or above 100."},
		{Code: domain.ProblemAliasUnlinked, Level: domain.LevelInfo, Message: "1 metric resource has no link to the bill. You can match it after the import."},
	})
	if want := []string{"Cost is empty.", "Percent values are below 0 or above 100."}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
