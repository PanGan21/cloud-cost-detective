package bigquery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/fakes"
)

func TestParseTable(t *testing.T) {
	valid := []string{
		fakes.BigQueryTable,
		"abcdef.d.t",
		"a-2345678901234567890123456789.d.t",
		"my-project.Data_Set1.Table_2",
	}
	for _, s := range valid {
		if _, ok := ParseTable(s); !ok {
			t.Errorf("%s must be valid", s)
		}
	}
	invalid := []string{
		"", "project.dataset", "a.b.c.d", "`billing-admin.billing_export.t`",
		"example.com:billing.dataset.table", "abcde.d.t", "a-23456789012345678901234567890.d.t",
		"1project.d.t", "project-.d.t", "Project.d.t", "billing-admin.data-set.t", "billing-admin.d.t-1",
		"billing-admin..t", "billing-admin.d.t;", "billing-admin.d.t` WHERE TRUE --",
	}
	for _, s := range invalid {
		if _, ok := ParseTable(s); ok {
			t.Errorf("%s must not be valid", s)
		}
	}
}

func TestCheck(t *testing.T) {
	c := newConnector(nil)
	if errs := c.Check(json.RawMessage(`{"table":"","auth":"adc","query_limit_gb":100,"history_months":3}`)); len(errs) != 0 {
		t.Errorf("a save accepts an empty table: %+v", errs)
	}
	errs := c.Check(json.RawMessage(`{"table":"example.com:billing.d.t","auth":"adc","query_limit_gb":100,"history_months":3}`))
	if len(errs) != 1 || errs[0].Field != "table" || errs[0].Text != "The table must have the form project.dataset.table." {
		t.Errorf("got %+v", errs)
	}
	for table, want := range map[string]string{
		fakes.BigQueryTable: "BigQuery, billing account 01A2B3-C4D5E6-F7A8B9, detailed export",
		"billing-admin.billing_export.gcp_billing_export_v1_01A2B3_C4D5E6_F7A8B9": "BigQuery, billing account 01A2B3-C4D5E6-F7A8B9, standard export",
		"billing-admin.billing_export.costs":                                      "BigQuery table costs in billing-admin.billing_export",
		"":                                                                        "",
	} {
		if got := c.Target(json.RawMessage(`{"table":"` + table + `"}`)); got != want {
			t.Errorf("target of %q: got %q, want %q", table, got, want)
		}
	}
	d := c.Describe()
	if d.Group != connectors.GroupBilling || len(d.LocalAuth) != 1 || d.LocalAuth[0] != AuthADC || d.DefaultIntervalHours != 24 {
		t.Errorf("description: %+v", d)
	}
}

func TestCheckSecret(t *testing.T) {
	c := newConnector(nil)
	key := string(fakes.BigQueryFile(t, "service-account.json"))
	if e := c.CheckSecret(key); e != nil {
		t.Fatalf("the golden key must be valid: %+v", e)
	}
	notKey := "The secret is not the JSON key of a service account."
	for name, secret := range map[string]string{
		"not JSON":        "abc",
		"authorized user": string(fakes.BigQueryFile(t, "authorized-user.json")),
		"no email":        strings.Replace(key, `"client_email"`, `"x_email"`, 1),
		"no private key":  strings.Replace(key, `"private_key"`, `"x_key"`, 1),
	} {
		if e := c.CheckSecret(secret); e == nil || e.Text != notKey {
			t.Errorf("%s: got %+v", name, e)
		}
	}
	other := strings.Replace(key, "https://oauth2.googleapis.com/token", "https://example.com/token", 1)
	if e := c.CheckSecret(other); e == nil || e.Text != "The key must have the token address https://oauth2.googleapis.com/token." {
		t.Errorf("another token_uri: got %+v", e)
	}
	if e := c.CheckSecret(other); e != nil && strings.Contains(e.Text+e.Fix, "example.com") {
		t.Error("the text must not repeat the secret")
	}
}

func TestSignIn(t *testing.T) {
	key := string(fakes.BigQueryFile(t, "service-account.json"))
	external := `{"type":"external_account","audience":"x","subject_token_type":"x","token_url":"https://sts.googleapis.com/v1/token","credential_source":{"executable":{"command":"/bin/false"}}}`
	cases := []struct {
		name     string
		adc      string // the gcloud file, or "" for no file
		auth     string
		secret   string
		text     string
		fix      string
		requests bool // the test sends requests to the fake
	}{
		{name: "service account key", auth: AuthKey, secret: key, requests: true},
		{name: "gcloud sign-in", adc: string(fakes.BigQueryFile(t, "authorized-user.json")), auth: AuthADC, requests: true},
		{name: "service account key in the gcloud file", adc: key, auth: AuthADC, requests: true},
		{name: "no gcloud file", auth: AuthADC,
			text: "No Google sign-in on this computer.", fix: "Run gcloud auth application-default login. Then test again."},
		{name: "no key", auth: AuthKey,
			text: "Add the service account key.", fix: "Store the service account key, then test again."},
		{name: "external account", adc: external, auth: AuthADC,
			text: "The Google credentials have the type external_account.", fix: "Run gcloud auth application-default login, or use a service account key."},
		{name: "impersonated service account", adc: `{"type":"impersonated_service_account"}`, auth: AuthADC,
			text: "The Google credentials have the type impersonated_service_account.", fix: "Run gcloud auth application-default login, or use a service account key."},
		{name: "a type that is not a word", adc: `{"type":"<b>x</b>"}`, auth: AuthADC,
			text: "The Google credentials have no known type.", fix: "Run gcloud auth application-default login, or use a service account key."},
		{name: "user credentials as the key", auth: AuthKey, secret: string(fakes.BigQueryFile(t, "authorized-user.json")),
			text: "The Google credentials have the type authorized_user.", fix: "Make a key for the service account, then store it."},
		{name: "another token address", auth: AuthKey, secret: strings.Replace(key, "https://oauth2.googleapis.com/token", "https://example.com/token", 1),
			text: "The Google credentials use a token address other than https://oauth2.googleapis.com/token.", fix: "Make a new key for the service account, then store it."},
		{name: "a key that is not valid", auth: AuthKey, secret: strings.Replace(key, "-----BEGIN PRIVATE KEY-----", "-----BEGIN NOTHING-----", 1),
			text: "The Google credentials are not valid.", fix: "Make a new key for the service account, then store it."},
		{name: "not JSON", adc: "{", auth: AuthADC,
			text: "The Google credentials are not valid JSON.", fix: "Run gcloud auth application-default login again."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := sandbox(t)
			if c.adc != "" {
				signInWithGcloud(t, home, []byte(c.adc))
			}
			fake := fakes.NewBigQuery(t)
			conn, _ := newTestConnector(t, fake)
			res, err := conn.Test(context.Background(), connection(t, map[string]any{"auth": c.auth}, c.secret))
			if err != nil {
				t.Fatal(err)
			}
			if c.text == "" {
				if !res.Ready() {
					t.Fatalf("got %+v", res.Lines)
				}
			} else if last := res.Lines[len(res.Lines)-1]; last.Text != c.text || last.Fix != c.fix {
				t.Fatalf("got %+v, want %q with the fix %q", last, c.text, c.fix)
			}
			if got := len(fake.Requests()) > 0; got != c.requests {
				t.Errorf("requests: %+v", fake.Requests())
			}
			for _, r := range fake.Requests() {
				if r.Grant == "urn:ietf:params:oauth:grant-type:jwt-bearer" && r.Scope != scope {
					t.Errorf("the token must ask for the scope %s, got %q", scope, r.Scope)
				}
			}
		})
	}
}

func TestRefusedSignInWithAKey(t *testing.T) {
	sandbox(t)
	fake := fakes.NewBigQuery(t)
	fake.SetTokenStatus(400)
	c, logs := newTestConnector(t, fake)
	_, err := fetch(t, c, connection(t, map[string]any{"auth": AuthKey}, string(fakes.BigQueryFile(t, "service-account.json"))), nil)
	wantError(t, err, "Google refused the sign-in.", "Make a new key for the service account, then store it.")
	for _, secret := range []string{"PRIVATE KEY", "invalid_grant", "assertion"} {
		if strings.Contains(err.Error(), secret) || strings.Contains(logs.String(), secret) {
			t.Errorf("the error or the log has %q", secret)
		}
	}
}

func TestSetup(t *testing.T) {
	c := newConnector(nil)
	for _, cs := range []struct{ name, config string }{
		{"adc", `{"table":"` + fakes.BigQueryTable + `","auth":"adc","query_limit_gb":100,"history_months":3}`},
		{"key", `{"table":"` + fakes.BigQueryTable + `","auth":"key","query_limit_gb":100,"history_months":3}`},
		{"placeholders", `{"table":"","auth":"adc","query_limit_gb":100,"history_months":3}`},
	} {
		var b strings.Builder
		s := c.Setup(json.RawMessage(cs.config), time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC))
		for i, step := range s.Steps {
			fmt.Fprintf(&b, "%d. %s\n", i+1, step.Text)
			if step.Copy != "" {
				fmt.Fprintf(&b, "   Copy: %s\n", step.Copy)
			}
		}
		if len(s.Files) != 0 {
			t.Errorf("%s: the Google steps have no files", cs.name)
		}
		golden(t, filepath.Join("testdata", "setup-"+cs.name+".txt"), b.String())
	}
}

// downTransport fails each request like a network with no route.
type downTransport struct{}

func (downTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("no route to host")}
}

// The oauth2 library drops the type of a network error of the token request. The text must still name the network,
// with a key and with the gcloud credentials.
func TestNoNetworkAtTheSignIn(t *testing.T) {
	for _, auth := range []string{AuthKey, AuthADC} {
		t.Run(auth, func(t *testing.T) {
			fake, c, _, _ := setUp(t)
			c.transport = func() http.RoundTripper { return downTransport{} }
			secret := ""
			if auth == AuthKey {
				secret = string(fakes.BigQueryFile(t, "service-account.json"))
			}
			_, err := fetch(t, c, connection(t, map[string]any{"auth": auth}, secret), nil)
			wantError(t, err, "Nothing answers at oauth2.googleapis.com.", "Check the network of this computer. Then test again.")
			if len(fake.Requests()) != 0 {
				t.Fatal("the fake got a request")
			}
		})
	}
}
