package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/secrets"
)

// billingConnector has the credential fields and the setup helper of a billing connector (section 5.12).
type billingConnector struct{}

func (billingConnector) ID() string                                { return "fake_billing" }
func (billingConnector) Permissions() []string                     { return []string{"Read the export."} }
func (billingConnector) AllowedOperations() []connectors.Operation { return nil }
func (billingConnector) Produces() []domain.ImportKind {
	return []domain.ImportKind{domain.KindBilling}
}
func (billingConnector) Check(json.RawMessage) []connectors.FieldError { return nil }
func (billingConnector) Target(json.RawMessage) string                 { return "s3://bucket" }

func (billingConnector) Describe() connectors.Description {
	return connectors.Description{
		Name: "Fake billing", Description: "A billing connector for tests.", DefaultIntervalHours: 24, MaxIntervalHours: 168,
		Group: connectors.GroupBilling, LocalAuth: []string{"profile"},
		Fields: []connectors.Field{
			{Name: "bucket", Label: "Bucket", Type: connectors.FieldText, Default: ""},
			{Name: "auth", Label: "Sign-in", Type: connectors.FieldSelect, Default: "profile", Options: []string{"profile", "access_key"}, SecretBound: true},
			{Name: "access_key_id", Label: "Access key ID", Type: connectors.FieldText, Default: "", When: map[string][]string{"auth": {"access_key"}}, SecretBound: true},
			{Name: "secret", Label: "Secret access key", Type: connectors.FieldSecret},
			{Name: "history_months", Label: "History", Type: connectors.FieldNumber, Default: 3, Min: 0, Max: 36},
		},
	}
}

func (billingConnector) CheckSecret(secret string) *connectors.FieldError {
	if !strings.HasPrefix(secret, "sv=") {
		return &connectors.FieldError{Text: "The secret is not a SAS token.", Fix: "Copy the SAS token of the container: the text after ?."}
	}
	return nil
}

func (billingConnector) Setup(config json.RawMessage, _ time.Time) connectors.Setup {
	var c struct {
		Bucket string `json:"bucket"`
	}
	_ = json.Unmarshal(config, &c)
	if c.Bucket == "" {
		c.Bucket = "BUCKET"
	}
	return connectors.Setup{
		Steps: []connectors.SetupStep{{Text: "Select the bucket " + c.Bucket + "."}, {Text: "Give the policy.", Copy: "aws iam put-user-policy"}},
		Files: []connectors.SetupFile{{Name: "policy.json", Text: c.Bucket}},
	}
}

func (billingConnector) Test(context.Context, connectors.Connection) (connectors.TestResult, error) {
	return connectors.TestResult{Lines: []connectors.TestLine{{State: connectors.TestPassed, Text: "Connected."}}}, nil
}

func (billingConnector) Fetch(context.Context, connectors.Connection, connectors.FetchRequest) (connectors.FetchResult, error) {
	return connectors.FetchResult{}, nil
}

func TestConnectorGroupsAndFields(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	s := newTestServer(t, nil, true)
	var list ConnectorList
	s.json(t, http.MethodGet, "/api/v1/connectors", nil, http.StatusOK, &list)
	usage, billing := list.Connectors[0], list.Connectors[1]
	if usage.Group != connectors.GroupUsage || usage.LocalAuth == nil || len(usage.LocalAuth) != 0 {
		t.Fatalf("got %+v", usage)
	}
	if billing.Group != connectors.GroupBilling || len(billing.LocalAuth) != 1 || billing.PolicyFile != "fake-billing.md" {
		t.Fatalf("got %+v", billing)
	}
	history := billing.Fields[4]
	if history.Type != connectors.FieldNumber || history.Min == nil || *history.Min != 0 || *history.Max != 36 || history.Default != float64(3) {
		t.Fatalf("got %+v", history)
	}
	if key := billing.Fields[2]; len(key.When["auth"]) != 1 || key.Min != nil {
		t.Fatalf("got %+v", key)
	}
}

func TestSetupHelperOverHTTP(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	s := newTestServer(t, nil, true)
	var setup ConnectorSetup
	s.json(t, http.MethodPost, "/api/v1/connectors/fake_billing/setup", map[string]any{}, http.StatusOK, &setup)
	if len(setup.Steps) != 2 || setup.Steps[0].Text != "Select the bucket BUCKET." || setup.Steps[1].Copy == "" || setup.Files[0].Name != "policy.json" {
		t.Fatalf("got %+v", setup)
	}
	s.json(t, http.MethodPost, "/api/v1/connectors/fake_billing/setup", map[string]any{"config": map[string]any{"bucket": "my-billing"}}, http.StatusOK, &setup)
	if setup.Steps[0].Text != "Select the bucket my-billing." || setup.Invalid == nil || len(setup.Invalid) != 0 {
		t.Fatalf("got %+v", setup)
	}
	// A value that is not valid gets its placeholder, so the user gets steps while they type. The answer names the field.
	s.json(t, http.MethodPost, "/api/v1/connectors/fake_billing/setup", map[string]any{"config": map[string]any{"bucket": "my-billing", "history_months": 99}}, http.StatusOK, &setup)
	if setup.Steps[0].Text != "Select the bucket my-billing." || len(setup.Invalid) != 1 || setup.Invalid[0].Field != "history_months" || strings.Contains(setup.Invalid[0].Message, "99") {
		t.Fatalf("got %+v", setup)
	}
	const marker = "MARKER-55"
	rec := s.do(t, http.MethodPost, "/api/v1/connectors/fake_billing/setup", "application/json", strings.NewReader(`{"config":{"`+marker+`":"x"}}`))
	if p := decodeProblem(t, rec, http.StatusUnprocessableEntity); p.Type != connectors.ProblemInvalid || strings.Contains(rec.Body.String(), marker) {
		t.Fatalf("got %s", rec.Body)
	}
	if p := decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/connectors/test/setup", "application/json", strings.NewReader(`{}`)), http.StatusNotFound); p.Detail != "Test has no setup steps." {
		t.Fatalf("got %+v", p)
	}
	decodeProblem(t, s.do(t, http.MethodPost, "/api/v1/connectors/nosuch/setup", "application/json", strings.NewReader(`{}`)), http.StatusNotFound)
}

func TestBillingSecretOverHTTP(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	s := newTestServer(t, nil, true)
	var c Connection
	s.json(t, http.MethodPost, "/api/v1/connections", map[string]any{"connector": "fake_billing", "config": map[string]any{"auth": "access_key", "access_key_id": "AKIA1"}}, http.StatusCreated, &c)
	const marker = "MARKER-SAS-99"
	rec := s.do(t, http.MethodPut, "/api/v1/connections/"+c.ID+"/secret", "application/json", strings.NewReader(`{"secret":"`+marker+`"}`))
	p := decodeProblem(t, rec, http.StatusUnprocessableEntity)
	if p.Detail != "The secret is not a SAS token." || p.Fix != "Copy the SAS token of the container: the text after ?." || strings.Contains(rec.Body.String(), marker) {
		t.Fatalf("got %s", rec.Body)
	}
	s.json(t, http.MethodPut, "/api/v1/connections/"+c.ID+"/secret", map[string]any{"secret": "sv=1&sig=" + marker}, http.StatusOK, &c)
	s.json(t, http.MethodPut, "/api/v1/connections/"+c.ID, map[string]any{"config": map[string]any{"auth": "access_key", "access_key_id": "AKIA1", "history_months": 6}}, http.StatusOK, &c)
	if c.SecretRemoved || !c.SecretSet || c.Config["history_months"] != float64(6) {
		t.Fatalf("a change of the history: got %+v", c)
	}
	s.json(t, http.MethodPut, "/api/v1/connections/"+c.ID, map[string]any{"config": map[string]any{"auth": "access_key", "access_key_id": "AKIA2"}}, http.StatusOK, &c)
	if !c.SecretRemoved || c.SecretSet {
		t.Fatalf("a change of the access key ID: got %+v", c)
	}
	rec = s.do(t, http.MethodPut, "/api/v1/connections/"+c.ID, "application/json", strings.NewReader(`{"config":{"history_months":37}}`))
	if p := decodeProblem(t, rec, http.StatusUnprocessableEntity); p.Detail != "The history must be a whole number from 0 to 36." || p.Errors[0].Location != "body.config.history_months" {
		t.Fatalf("got %s", rec.Body)
	}
}

func TestLocalSignInOverHTTP(t *testing.T) {
	t.Setenv(secrets.StoreEnvVar, "file")
	s := newTestServer(t, nil, false)
	rec := s.do(t, http.MethodPost, "/api/v1/connections", "application/json", strings.NewReader(`{"connector":"fake_billing","config":{"auth":"profile"}}`))
	if p := decodeProblem(t, rec, http.StatusForbidden); p.Type != connectors.ProblemLocalFilesOff || p.Fix != "Start the server on 127.0.0.1, or use another sign-in type." {
		t.Fatalf("got %s", rec.Body)
	}
	var c Connection
	s.json(t, http.MethodPost, "/api/v1/connections", map[string]any{"connector": "fake_billing"}, http.StatusCreated, &c)
	if c.Config["auth"] != "access_key" || !c.Available {
		t.Fatalf("got %+v", c)
	}
	var list ConnectorList
	s.json(t, http.MethodGet, "/api/v1/connectors", nil, http.StatusOK, &list)
	if list.Connectors[1].Fields[1].Default != "access_key" {
		t.Fatalf("got %+v", list.Connectors[1].Fields[1])
	}
}

// The API does not accept replace_all, and an unknown connector of the setup helper does not repeat the request values.
func TestReplaceAllAndSetupValuesAreRejected(t *testing.T) {
	s := newTestServer(t, nil, true)
	rec := s.do(t, http.MethodPost, "/api/v1/imports/x/commit", "application/json", strings.NewReader(`{"conflict_choice":"replace_all"}`))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "conflict_choice must be replace, skip, or cancel.") {
		t.Fatalf("replace_all: %d %s", rec.Code, rec.Body)
	}
	rec = s.do(t, http.MethodPost, "/api/v1/connectors/aws_export/setup", "application/json", strings.NewReader(`{"config":{"bucket":"SECRETVALUE"}}`))
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "SECRETVALUE") {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body)
	}
}
