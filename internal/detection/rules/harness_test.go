package rules

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"fmt"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// start is a Monday, the first day of the test data.
var start = domain.MustDate("2026-01-05")

// charge is one day of cost of a test data set. Cost is in cents. Quantity
// is a whole number, or zero for no quantity. The unit is Hours when it is empty.
type charge struct {
	day                    int
	service, resource, sku string
	cents, quantity        int64
	unit                   string
	frequency, tags        string
	// category is usage when it is empty. account is acct-1 when it is empty. currency is USD when it is empty.
	category, account, currency string
	// length is the number of days of the charge, 1 when it is zero.
	length int
	// name is the resource name in the bill. It is the resource ID when it is empty.
	name string
	// kind is the cost kind, actual when it is empty.
	kind domain.CostKind
}

// data collects charges and writes them as a billing file in the format of the sample.
type data struct{ charges []charge }

func (d *data) add(c charge) { d.charges = append(d.charges, c) }

// daily adds one charge each day from day `from` to day `to` with the cost of each day.
func (d *data) daily(from, to int, c charge, cents func(day int) int64) {
	for day := from; day <= to; day++ {
		c.day, c.cents = day, cents(day)
		d.add(c)
	}
}

func (d *data) csv() []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.Write([]string{
		"ChargePeriodStart", "ChargePeriodEnd", "BilledCost", "EffectiveCost", "ListCost", "BillingCurrency",
		"ServiceName", "ProviderName", "BillingAccountId", "SubAccountId", "ResourceId", "ResourceName", "RegionId",
		"SkuId", "SkuPriceId", "PricingCategory", "ConsumedQuantity", "ConsumedUnit", "ChargeCategory",
		"ChargeFrequency", "BillingPeriodStart", "Tags", "x_LineItemId", "x_CostKind",
	})
	for i, c := range d.charges {
		day := start.AddDays(c.day)
		cost := fmt.Sprintf("%d.%02d", c.cents/100, c.cents%100)
		if c.cents < 0 {
			cost = fmt.Sprintf("-%d.%02d", -c.cents/100, -c.cents%100)
		}
		quantity, unit := "", ""
		if c.quantity > 0 {
			quantity, unit = fmt.Sprint(c.quantity), cmp.Or(c.unit, "Hours")
		}
		frequency := c.frequency
		if frequency == "" {
			frequency = "usage_based"
		}
		_ = w.Write([]string{
			day.String(), day.AddDays(max(c.length, 1)).String(), cost, cost, cost, cmp.Or(c.currency, "USD"), c.service, "Test Cloud",
			cmp.Or(c.account, "acct-1"), "",
			c.resource, cmp.Or(c.name, c.resource), "", c.sku, "", "standard", quantity, unit, cmp.Or(c.category, "usage"), frequency, "", c.tags,
			fmt.Sprintf("li-%d", i), string(cmp.Or(c.kind, domain.CostKindActual)),
		})
	}
	w.Flush()
	return b.Bytes()
}

// workspace imports the data into a new workspace and returns its analytics engine.
func (d *data) workspace(t *testing.T) *analytics.Engine {
	t.Helper()
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	profile, err := store.GetProfile(ctx, mappings.IDGeneric)
	if err != nil {
		t.Fatal(err)
	}
	in := ingest.New(store)
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, "test.csv", map[string][]byte{"test.csv": d.csv()})
	if err != nil {
		t.Fatal(err)
	}
	id := got.Import.ID
	none := func(int, string) {}
	var columns []string
	for _, c := range got.Import.Columns {
		columns = append(columns, c.Name)
	}
	mapping, ok := ingest.FitProfile(profile.Mapping, columns)
	if !ok {
		t.Fatal("the generic profile does not fit the test data")
	}
	if _, err := in.SetMapping(ctx, id, mapping, mappings.IDGeneric, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, id, none); err != nil {
		t.Fatal(err)
	}
	if err := in.Commit(ctx, id, "", none); err != nil {
		t.Fatal(err)
	}
	e := analytics.New(store.DB())
	stores[e] = store
	return e
}

// stores holds the store of the analytics engine of each test workspace.
var stores = map[*analytics.Engine]*storage.Store{}

// evaluate runs the rule with its defaults, as an analysis run on the
// reference date ref. When ref is zero, it uses the reference date of the data.
func evaluate(t *testing.T, e *analytics.Engine, r detection.Rule, ref domain.Date) detection.Result {
	t.Helper()
	return evaluateLookback(t, e, r, ref, domain.DefaultLookbackDays)
}

// evaluateLookback is evaluate with a lookback window of the given number of days.
func evaluateLookback(t *testing.T, e *analytics.Engine, r detection.Rule, ref domain.Date, lookback int) detection.Result {
	t.Helper()
	return evaluateWith(t, e, r, ref, lookback, detection.Params{})
}

// evaluateWith is evaluateLookback with the parameter values that differ from the defaults.
func evaluateWith(t *testing.T, e *analytics.Engine, r detection.Rule, ref domain.Date, lookback int, params detection.Params) detection.Result {
	t.Helper()
	rc := ruleContext(t, e, ref, lookback)
	rc.Params = detection.Values(r, detection.Setting{Params: params})
	res, err := r.Evaluate(context.Background(), rc)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// ruleContext is the context of an analysis run on the reference date ref,
// or on the reference date of the data when ref is zero.
func ruleContext(t *testing.T, e *analytics.Engine, ref domain.Date, lookback int) detection.RuleContext {
	t.Helper()
	dates, err := e.AccountDates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	accounts := detection.Accounts(dates)
	for i := range accounts {
		if !ref.IsZero() {
			accounts[i].ReferenceDate = ref
		}
	}
	shared, err := e.SharedNames(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return detection.RuleContext{
		Accounts: accounts, LookbackDays: lookback, Analytics: e,
		Available: []domain.DataNeed{domain.NeedCostDaily, domain.NeedConsumedQuantity}, SharedNames: shared,
	}
}

// runSpikeAndUsage runs the spike and usage change rules as one analysis
// run with the settings, and returns the findings of each rule by rule ID. A
// rule with no setting is on.
func runSpikeAndUsage(t *testing.T, e *analytics.Engine, settings map[string]detection.Setting) map[string][]detection.Finding {
	t.Helper()
	list := []detection.Rule{spike{}, usageChange{}}
	for _, r := range list {
		if _, ok := settings[r.ID()]; !ok {
			settings[r.ID()] = detection.Setting{Enabled: true}
		}
	}
	rc := ruleContext(t, e, domain.Date{}, domain.DefaultLookbackDays)
	outcomes, err := detection.Run(context.Background(), list, settings, rc, func(int, int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]detection.Finding{}
	for _, o := range outcomes {
		if o.Result.Status != domain.RuleTurnedOff {
			out[o.Rule.ID()] = evaluated(t, o.Result)
		}
	}
	return out
}

func evaluated(t *testing.T, res detection.Result) []detection.Finding {
	t.Helper()
	if res.Status != domain.RuleEvaluated {
		t.Fatalf("got status %s: %s", res.Status, res.Reason)
	}
	return res.Findings
}

func notEnoughHistory(t *testing.T, res detection.Result, need int) {
	t.Helper()
	if res.Status != domain.RuleNotEnoughHistory || res.RequiredHistoryDays != need || res.HistoryDays >= need || res.Reason == "" {
		t.Fatalf("got %+v, want not_enough_history with %d required days", res, need)
	}
}

// identity is what makes the key of a finding: the scope and, for an event, its first day.
func identity(f detection.Finding) string {
	key, _ := domain.ScopeKey(f.Scope)
	if f.EventStart != nil {
		key += " " + f.EventStart.String()
	}
	return key
}

func sameFindings(t *testing.T, a, b []detection.Finding) {
	t.Helper()
	if len(a) != len(b) || len(a) == 0 {
		t.Fatalf("got %d and %d findings", len(a), len(b))
	}
	for i := range a {
		if identity(a[i]) != identity(b[i]) {
			t.Errorf("finding %d differs:\n%s\n%s", i, identity(a[i]), identity(b[i]))
		}
	}
}

// filterValue returns the value of a dimension filter of a scope.
func filterValue(s domain.Scope, d domain.Dimension) string {
	for _, f := range s.Filters {
		if f.Dimension == d {
			return f.Values[0]
		}
	}
	return ""
}

// wobble returns a repeating change of up to plus or minus pct percent, so that the data is deterministic.
func wobble(cents int64, day, pct int) int64 {
	steps := []int64{0, 3, -2, 5, -4, 1, -5, 2, -1, 4}
	return cents + cents*steps[day%len(steps)]*int64(pct)/500
}
