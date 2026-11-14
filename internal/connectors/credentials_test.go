package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
)

// billingFake is a connector with the credential fields of a billing connector (section 5.12.4).
type billingFake struct {
	*fake
	authOptions []string
}

func newBillingFake(id string, authOptions ...string) *billingFake {
	f := newFake()
	f.id = id
	return &billingFake{fake: f, authOptions: authOptions}
}

func (b *billingFake) Describe() Description {
	return Description{
		Name: "Fake billing", Description: "A billing fake for tests.", DefaultIntervalHours: 24, MaxIntervalHours: 168,
		Group: GroupBilling, LocalAuth: []string{"profile", "azure_cli"},
		Fields: []Field{
			{Name: "bucket", Label: "Bucket", Type: FieldText, Default: ""},
			{Name: "auth", Label: "Sign-in", Type: FieldSelect, Default: b.authOptions[0], Options: b.authOptions, SecretBound: true},
			{Name: "access_key_id", Label: "Access key ID", Type: FieldText, Default: "", When: map[string][]string{"auth": {"access_key"}}, SecretBound: true},
			{Name: "secret", Label: "Secret access key", Type: FieldSecret},
			{Name: "history_months", Label: "History", Type: FieldNumber, Default: 3, Min: 0, Max: 36},
		},
	}
}

func (b *billingFake) Check(json.RawMessage) []FieldError { return nil }

func (b *billingFake) CheckSecret(secret string) *FieldError {
	if !strings.HasPrefix(secret, "good") {
		return &FieldError{Text: "The secret is not a SAS token.", Fix: "Copy the SAS token of the container: the text after ?."}
	}
	return nil
}

func (b *billingFake) Setup(config json.RawMessage, now time.Time) Setup {
	var c struct {
		Bucket string `json:"bucket"`
	}
	_ = json.Unmarshal(config, &c)
	if c.Bucket == "" {
		c.Bucket = "BUCKET"
	}
	return Setup{
		Steps: []SetupStep{{Text: "Select the S3 bucket " + c.Bucket + " on " + now.Format("2006-01-02") + "."}},
		Files: []SetupFile{{Name: "policy.json", Text: `{"Resource":"` + c.Bucket + `"}`}},
	}
}

func TestLocalSignInNeedsALocalServer(t *testing.T) {
	ctx := context.Background()
	remote := newEnv(t, false, newBillingFake("billing", "profile", "access_key"), newBillingFake("quick", "azure_cli"))
	v := remote.create(t, Input{Connector: "billing"})
	if !strings.Contains(string(v.Config), `"auth":"access_key"`) || !v.Available {
		t.Fatalf("a new connection on this server gets the other sign-in: got %s, %+v", v.Config, v)
	}
	_, err := remote.s.Create(ctx, Input{Connector: "billing", Config: map[string]any{"auth": "profile"}})
	if !isType(err, ProblemLocalFilesOff) || !strings.Contains(err.Error(), "uses the sign-in of this computer") {
		t.Fatalf("profile: got %v", err)
	}
	if _, _, err := remote.s.Change(ctx, v.ID, Input{Config: map[string]any{"auth": "profile"}}); !isType(err, ProblemLocalFilesOff) {
		t.Fatalf("a change to profile: got %v", err)
	}
	if _, err := remote.s.Create(ctx, Input{Connector: "quick"}); !isType(err, ProblemLocalFilesOff) {
		t.Fatalf("a connector with only the sign-in of this computer: got %v", err)
	}
	for _, info := range remote.s.Connectors() {
		want := info.ID != "quick"
		if info.Available != want || !want && info.Reason != NeedsLocalServer {
			t.Fatalf("got %+v", info)
		}
	}

	// A connection that a local server saved with profile is not available here.
	c, err := remote.store.GetConnection(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.Config = json.RawMessage(`{"bucket":"","auth":"profile","access_key_id":"","history_months":3}`)
	if err := remote.store.UpdateConnection(ctx, c, false); err != nil {
		t.Fatal(err)
	}
	if saved, err := remote.store.SetConnectionTest(ctx, v.ID, json.RawMessage(`[{"state":"passed","text":"ok"}]`), remote.now, c.UpdatedAt); err != nil || !saved {
		t.Fatalf("got %v, %v", saved, err)
	}
	if _, err := remote.s.Test(ctx, v.ID); !isType(err, ProblemLocalFilesOff) {
		t.Fatalf("test: got %v", err)
	}
	if _, err := remote.s.Fetch(ctx, v.ID, TriggerManual); !isType(err, ProblemLocalFilesOff) {
		t.Fatalf("fetch: got %v", err)
	}
	if started := remote.s.Tick(ctx); len(started) != 0 {
		t.Fatalf("the schedule started %d fetches", len(started))
	}

	local := newEnv(t, true, newBillingFake("billing", "profile", "access_key"), newBillingFake("quick", "azure_cli"))
	if v := local.create(t, Input{Connector: "billing"}); !strings.Contains(string(v.Config), `"auth":"profile"`) || !v.Available {
		t.Fatalf("a local server keeps the default: got %s", v.Config)
	}
	local.create(t, Input{Connector: "quick"})
}

func TestChangeOfASecretFieldDeletesTheSecret(t *testing.T) {
	e := newEnv(t, true, newBillingFake("billing", "profile", "access_key"))
	ctx := context.Background()
	v := e.create(t, Input{Connector: "billing", Config: map[string]any{"auth": "access_key", "access_key_id": "AKIA1"}})
	steps := []struct {
		config  map[string]any
		removed bool
	}{
		{map[string]any{"auth": "access_key", "access_key_id": "AKIA1", "history_months": 6}, false},
		{map[string]any{"auth": "access_key", "access_key_id": "AKIA2", "history_months": 6}, true},
		{map[string]any{"auth": "profile", "access_key_id": "AKIA2", "history_months": 6}, true},
	}
	for i, step := range steps {
		if _, err := e.s.SetSecret(ctx, v.ID, "good-secret"); err != nil {
			t.Fatal(err)
		}
		got, removed, err := e.s.Change(ctx, v.ID, Input{Config: step.config})
		if err != nil || removed != step.removed || got.SecretSet == step.removed {
			t.Fatalf("step %d: got %+v, %v, %v", i, got, removed, err)
		}
	}
}

func TestSecretForm(t *testing.T) {
	e := newEnv(t, true, newBillingFake("billing", "profile", "access_key"), newFake())
	ctx := context.Background()
	v := e.create(t, Input{Connector: "billing"})
	const marker = "MARKER-SAS-77"
	cases := []struct{ secret, want string }{
		{marker, "The secret is not a SAS token."},
		{"", "The secret is not a SAS token."},
		{"good" + strings.Repeat("x", 16*1024), "The secret must have at most 16 KB."},
	}
	for _, c := range cases {
		_, err := e.s.SetSecret(ctx, v.ID, c.secret)
		if got := fieldTexts(err); got != c.want || strings.Contains(fmt.Sprint(err), marker) {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	if got, err := e.s.SetSecret(ctx, v.ID, "good"+strings.Repeat("x", 16*1024-4)); err != nil || !got.SecretSet {
		t.Fatalf("a secret of 16 KB: got %+v, %v", got, err)
	}
	// A connector with no form check stores each secret that is not empty.
	m6 := e.create(t, Input{})
	if _, err := e.s.SetSecret(ctx, m6.ID, marker); err != nil {
		t.Fatal(err)
	}
}

func TestNumberField(t *testing.T) {
	e := newEnv(t, true, newBillingFake("billing", "profile", "access_key"))
	ctx := context.Background()
	if v := e.create(t, Input{Connector: "billing"}); !strings.Contains(string(v.Config), `"history_months":3`) {
		t.Fatalf("got %s", v.Config)
	}
	if v := e.create(t, Input{Connector: "billing", Config: map[string]any{"history_months": float64(36)}}); !strings.Contains(string(v.Config), `"history_months":36`) {
		t.Fatalf("got %s", v.Config)
	}
	for _, value := range []any{float64(37), float64(-1), 2.5, "3", true} {
		_, err := e.s.Create(ctx, Input{Connector: "billing", Config: map[string]any{"history_months": value}})
		if got := fieldTexts(err); got != "The history must be a whole number from 0 to 36." {
			t.Errorf("%v: got %q", value, got)
		}
	}
}

func TestSetupHelper(t *testing.T) {
	e := newEnv(t, true, newBillingFake("billing", "profile", "access_key"), newFake())
	setup, err := e.s.Setup("billing", nil)
	if err != nil || len(setup.Steps) != 1 || setup.Steps[0].Text != "Select the S3 bucket BUCKET on 2026-11-07." || setup.Files[0].Text != `{"Resource":"BUCKET"}` {
		t.Fatalf("placeholders: got %+v, %v", setup, err)
	}
	if setup, err = e.s.Setup("billing", map[string]any{"bucket": "my-billing"}); err != nil || setup.Steps[0].Text != "Select the S3 bucket my-billing on 2026-11-07." {
		t.Fatalf("values: got %+v, %v", setup, err)
	}
	if _, err := e.s.Setup("billing", map[string]any{"MARKER-1": "x"}); fieldTexts(err) != "The settings have a field that is not known." {
		t.Fatalf("an unknown key: got %v", err)
	}
	if _, err := e.s.Setup("fake", nil); err == nil || err.Error() != "Fake has no setup steps." {
		t.Fatalf("a connector with no setup steps: got %v", err)
	}
	if _, err := e.s.Setup("nosuch", nil); err == nil || err.Error() != "This connection type does not exist." {
		t.Fatalf("an unknown connector: got %v", err)
	}
}

func TestPolicyFileName(t *testing.T) {
	for id, want := range map[string]string{"prometheus": "prometheus.md", "aws_export": "aws-export.md", "azure_cost_api": "azure-cost-api.md"} {
		if got := PolicyFile(id); got != want {
			t.Errorf("%s: got %s, want %s", id, got, want)
		}
	}
}

func TestTestSeesTheOtherConnections(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	e.export.set(sep, "s1", "10")
	exportID := e.connect(t, billing.AWSExport, "AWS billing")
	e.mustFetch(t, exportID)
	quickID := e.connect(t, billing.AWSCostAPI, "AWS cost totals")
	c, err := e.store.GetConnection(ctx, quickID)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := e.s.connection(c)
	if err != nil {
		t.Fatal(err)
	}
	others, err := conn.Others(ctx)
	if err != nil || len(others) != 1 {
		t.Fatalf("got %+v, %v", others, err)
	}
	o := others[0]
	if o.ID != exportID || o.Connector != billing.AWSExport || o.Name != "AWS billing" || len(o.Config) == 0 || !slices.Equal(o.Accounts, []string{"111122223333"}) {
		t.Fatalf("got %+v", o)
	}
}

func TestCoverageNamesTheMonthsOfTotals(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	e.quick.set(sep, "q1", "100")
	e.quick.set(oct, "q2", "200")
	e.mustFetch(t, e.connect(t, billing.AWSCostAPI, "AWS cost totals"))
	e.export.set(oct, "o1", "150")
	e.mustFetch(t, e.connect(t, billing.AWSExport, "AWS billing"))
	c, err := analytics.New(e.store.DB()).Coverage(ctx)
	if err != nil || len(c.Accounts) != 1 || !slices.Equal(c.Accounts[0].TotalsMonths, []string{"2026-09"}) {
		t.Fatalf("got %+v, %v", c.Accounts, err)
	}
}
