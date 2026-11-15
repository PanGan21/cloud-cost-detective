package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Limits of the tools (section 5.8.2).
const (
	maxToolCalls  = 6
	maxRows       = 50
	maxTopN       = 20
	maxLimit      = 10
	maxPeriodDays = 731
	maxFilterVals = 20
)

// toolError is a failure that goes to the model as the tool result. It counts
// as a call. Its text never repeats the input of the model, so that the model
// cannot put a number into the evidence through an error.
type toolError struct{ msg string }

func (e toolError) Error() string { return e.msg }

func toolErrorf(format string, args ...any) error { return toolError{fmt.Sprintf(format, args...)} }

// asToolError changes an error of a request that is not valid into a tool error. Other errors stop the question.
func asToolError(err error) error {
	if e, ok := domain.AsError(err); ok && (e.Kind == domain.KindInvalid || e.Kind == domain.KindNotFound) {
		return toolError{strings.TrimSpace("The request is not valid. " + e.Fix)}
	}
	return err
}

// toolEnv is what the tools of one question read.
type toolEnv struct {
	engine   *analytics.Engine
	findings *findings.Service
	set      AssistantSettings
	red      *redaction
	ev       *evidenceIndex
	// periods are the periods of the tool calls that returned evidence rows, for the line "Data used" (section 13.5.7).
	periods []DataPeriod
}

// notePeriods records the periods of a tool call that returned evidence rows. In a comparison, period_b is the newer period.
func (env *toolEnv) notePeriods(args json.RawMessage) {
	var a struct {
		Period  *domain.Period `json:"period"`
		PeriodA *domain.Period `json:"period_a"`
		PeriodB *domain.Period `json:"period_b"`
	}
	if json.Unmarshal(args, &a) != nil {
		return
	}
	switch {
	case a.PeriodA != nil && a.PeriodB != nil:
		env.addPeriod(DataPeriod{Period: *a.PeriodB, ComparedWith: a.PeriodA})
	case a.Period != nil:
		env.addPeriod(DataPeriod{Period: *a.Period})
	}
}

// addPeriod adds a period once. A comparison covers a single period that is equal to its newer period.
func (env *toolEnv) addPeriod(p DataPeriod) {
	for i, q := range env.periods {
		if !q.Period.Equal(p.Period) {
			continue
		}
		switch {
		case p.ComparedWith == nil:
			return
		case q.ComparedWith == nil:
			env.periods[i] = p
			return
		case q.ComparedWith.Equal(*p.ComparedWith):
			return
		}
	}
	env.periods = append(env.periods, p)
}

// tool is one read-only tool that the model can call.
type tool struct {
	name        string
	description string
	params      map[string]any
	required    []string
	// label names the tool in plain words, for the consent sheet.
	label string
	// sends says in plain words what the tool sends to the AI provider, for the consent sheet.
	sends string
	run   func(ctx context.Context, env *toolEnv, args json.RawMessage) (any, error)
}

var (
	periodSchema = map[string]any{
		"type": "object", "required": []string{"from", "to"},
		"properties": map[string]any{
			"from": map[string]any{"type": "string", "description": "First day, YYYY-MM-DD."},
			"to":   map[string]any{"type": "string", "description": "Last day, YYYY-MM-DD."},
		},
	}
	scopeSchema = map[string]any{
		"type": "array", "description": "Filters. A row must match all of them. The dimension can also be currency, with ISO 4217 codes as values.",
		"items": map[string]any{
			"type": "object", "required": []string{"dimension", "values"},
			"properties": map[string]any{
				"dimension": map[string]any{"type": "string"},
				"values":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
		},
	}
	dimensionSchema = map[string]any{
		"type":        "string",
		"description": "provider, billing_account, sub_account, service_category, service, resource, region, sku, charge_category, charge_frequency, pricing_category, or tag:<key> for a shared tag key.",
	}
)

func intSchema(max int, description string) map[string]any {
	return map[string]any{"type": "integer", "minimum": 1, "maximum": max, "description": description}
}

// tools are the read-only tools of the model (section 5.8.2).
var tools = append([]tool{
	{
		name: "get_summary", description: "Gross cost, credits and refunds, net cost, and record count for each currency and cost kind in a period.",
		params: map[string]any{"period": periodSchema, "scope": scopeSchema}, required: []string{"period"},
		sends: "Total cost for each currency in a period", label: "Cost totals for a period", run: runSummary,
	},
	{
		name: "get_breakdown", description: "Cost for each value of one dimension in a period, with the share in percent. One row holds the values below the top N.",
		params:   map[string]any{"period": periodSchema, "dimension": dimensionSchema, "scope": scopeSchema, "top_n": intSchema(maxTopN, "Rows for each currency. Default 10.")},
		required: []string{"period", "dimension"},
		sends:    "Cost split by service, account, region, or a shared tag, at most 20 rows",
		label:    "Cost split by service, account, or region", run: runBreakdown,
	},
	{
		name: "get_trend", description: "Cost for each day, week, or month of a period. A provisional point can still change.",
		params:   map[string]any{"period": periodSchema, "grain": map[string]any{"type": "string", "enum": []string{"day", "week", "month"}}, "scope": scopeSchema},
		required: []string{"period", "grain"},
		sends:    "Cost for each day, week, or month, at most 50 points",
		label:    "Cost for each day, week, or month", run: runTrend,
	},
	{
		name: "compare_periods", description: "Compares two periods: totals, daily averages, change, change in percent, and the share of the change for each value of an optional dimension.",
		params:   map[string]any{"period_a": periodSchema, "period_b": periodSchema, "dimension": dimensionSchema, "scope": scopeSchema, "top_n": intSchema(maxTopN, "Rows for each currency. Default 10.")},
		required: []string{"period_a", "period_b"},
		sends:    "Totals and changes between two periods, at most 20 rows for each currency",
		label:    "Cost of two periods compared", run: runCompare,
	},
	{
		name: "get_top_contributors", description: "The largest changes between two periods, with the split into usage and price.",
		params:   map[string]any{"period_a": periodSchema, "period_b": periodSchema, "dimension": dimensionSchema, "scope": scopeSchema, "limit": intSchema(maxLimit, "Changes for each currency. Default 5.")},
		required: []string{"period_a", "period_b"},
		sends:    "The largest changes between two periods, at most 10 for each currency",
		label:    "The largest changes between two periods", run: runContributors,
	},
	{
		name: "list_findings", description: "Findings of the rules, by priority. Each finding gets an ID such as F1. An optimization finding also has its savings range, its price source, and its measured savings.",
		params: map[string]any{
			"status":       map[string]any{"type": "string", "enum": []string{"open", "acknowledged", "dismissed", "resolved", "ended"}, "description": "Default open."},
			"currency":     map[string]any{"type": "string", "description": "An ISO 4217 code, for example USD."},
			"limit":        intSchema(maxLimit, "Default 10."),
			"with_savings": map[string]any{"type": "boolean", "description": "Only the findings with a savings estimate."},
		},
		sends: "Findings with their title, impact, confidence, risk, status, dates, scope, and savings range, at most 10",
		label: "The list of findings", run: runListFindings,
	},
	{
		name: "get_finding", description: "One finding: what the rule saw, its evidence, the missing data, and the next steps. An optimization finding also has its savings range, formula, assumptions, and measured savings.",
		params:   map[string]any{"finding": map[string]any{"type": "string", "description": "A finding ID from list_findings, for example F1."}},
		required: []string{"finding"},
		sends:    "One finding with its observation, evidence values, missing data, and next steps",
		label:    "One finding with its evidence", run: runGetFinding,
	},
	{
		name: "get_coverage", description: "The data that the tool has: dates, the reference date, missing days, accounts, currencies, the share of cost with resource IDs and shared tags, and the rules that did not run.",
		params: map[string]any{},
		sends:  "The dates, accounts, and currencies of the data, and the rules that did not run",
		label:  "The dates, accounts, and currencies of the data", run: runCoverage,
	},
}, metricsTools...)

func findTool(name string) (tool, bool) {
	i := slices.IndexFunc(tools, func(t tool) bool { return t.name == name })
	if i < 0 {
		return tool{}, false
	}
	return tools[i], true
}

// definitions returns the tools in the OpenAI chat-completions format.
func definitions() []toolDef {
	out := make([]toolDef, len(tools))
	for i, t := range tools {
		params := map[string]any{"type": "object", "properties": t.params, "additionalProperties": false}
		if len(t.required) > 0 {
			params["required"] = t.required
		}
		b, err := json.Marshal(params)
		if err != nil {
			panic(err)
		}
		out[i] = toolDef{Type: "function", Function: toolSpec{Name: t.name, Description: t.description, Parameters: b}}
	}
	return out
}

// decodeArgs reads the arguments of a call into v and rejects unknown fields.
func decodeArgs(raw json.RawMessage, v any) error {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		text = "{}"
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return toolError{"The arguments are not valid. Use only the fields of the tool, with the types of its schema."}
	}
	return nil
}

type filterArg struct {
	Dimension string   `json:"dimension"`
	Values    []string `json:"values"`
}

func checkPeriod(name string, p domain.Period) error {
	if p.From.IsZero() {
		return toolErrorf("The argument %s is required: give {\"from\":\"YYYY-MM-DD\",\"to\":\"YYYY-MM-DD\"}.", name)
	}
	if p.Days() > maxPeriodDays {
		return toolErrorf("The period %s is longer than %d days: ask for a shorter period.", name, maxPeriodDays)
	}
	return nil
}

// dimension checks a dimension of the model. A tag key must be on the allowlist.
func (env *toolEnv) dimension(d string) (domain.Dimension, error) {
	if d == "" {
		return "", nil
	}
	dim := domain.Dimension(strings.TrimSpace(d))
	if key, ok := dim.TagKey(); ok {
		key = strings.ToLower(strings.TrimSpace(key))
		if !env.tagShared(key) {
			return "", toolError{"This tag key is not shared with the AI provider."}
		}
		dim = domain.TagDimension(key)
	}
	if err := dim.Validate(); err != nil {
		return "", toolError{"The dimension is not valid. Use provider, billing_account, sub_account, service_category, service, resource, region, sku, charge_category, charge_frequency, pricing_category, or tag:<key>."}
	}
	return dim, nil
}

func (env *toolEnv) tagShared(key string) bool { return redact.TagShared(env.set.TagKeys, key) }

// shared reports whether a dimension goes to the AI provider: each dimension except the tag keys that are not on the allowlist.
func (env *toolEnv) shared(d domain.Dimension) bool {
	key, ok := d.TagKey()
	return !ok || env.tagShared(key)
}

// labelWords name the dimensions of a scope in an evidence label. A service has no word.
var labelWords = map[domain.Dimension]string{
	domain.DimensionProvider: "Provider ", domain.DimensionBillingAccount: "Account ", domain.DimensionSubAccount: "Sub-account ",
	domain.DimensionServiceCategory: "Service category ", domain.DimensionResource: "Resource ", domain.DimensionRegion: "Region ",
	domain.DimensionSKU: "SKU ", domain.DimensionChargeCategory: "Charge category ", domain.DimensionChargeFrequency: "Charge frequency ",
	domain.DimensionPricingCategory: "Pricing category ",
}

// costLabel names the cost of a scope in an evidence label. With no filter it is the label for all cost, for example
// "Total cost". With filters, it names them, for example "Storage cost" or "Storage, Region eu-west-1 net cost". The
// value of a tag key that is not shared stays out of the label.
func (env *toolEnv) costLabel(s domain.Scope, all string) string {
	if len(s.Filters) == 0 {
		return all
	}
	parts := make([]string, len(s.Filters))
	for i, f := range s.Filters {
		values := strings.Join(f.Values, ", ")
		if key, ok := f.Dimension.TagKey(); ok {
			if !env.tagShared(key) {
				values = "(not shared)"
			}
			parts[i] = "Tag " + key + " " + values
			continue
		}
		parts[i] = labelWords[f.Dimension] + values
	}
	return strings.Join(parts, ", ") + " " + strings.ToLower(strings.TrimPrefix(all, "Total "))
}

// scope changes the filters of the model into a scope. Stand-in names
// change to the real values. With sharing off, an account or resource value
// must be a known stand-in name (section 5.8.3).
func (env *toolEnv) scope(filters []filterArg) (domain.Scope, error) {
	var out domain.Scope
	for _, f := range filters {
		if f.Dimension == "currency" {
			for _, c := range f.Values {
				out.Currencies = append(out.Currencies, domain.Currency(strings.ToUpper(strings.TrimSpace(c))))
			}
			continue
		}
		dim, err := env.dimension(f.Dimension)
		if err != nil {
			return domain.Scope{}, err
		}
		if dim == "" || len(f.Values) == 0 {
			return domain.Scope{}, toolError{"Each filter needs a dimension and at least one value."}
		}
		if len(f.Values) > maxFilterVals {
			return domain.Scope{}, toolErrorf("A filter has at most %d values.", maxFilterVals)
		}
		values := make([]string, len(f.Values))
		for i, v := range f.Values {
			if values[i], err = env.filterValue(dim, v); err != nil {
				return domain.Scope{}, err
			}
		}
		out.Filters = append(out.Filters, domain.Filter{Dimension: dim, Values: values})
	}
	if err := out.Validate(); err != nil {
		return domain.Scope{}, toolError{"The scope is not valid. Use one filter for each dimension, and ISO 4217 codes for currency."}
	}
	return out, nil
}

func (env *toolEnv) filterValue(dim domain.Dimension, v string) (string, error) {
	real, known := env.red.r.Real(v)
	var shared bool
	var prefix string
	switch dim {
	case domain.DimensionBillingAccount, domain.DimensionSubAccount:
		shared, prefix = env.set.ShareAccountIDs, string(storage.PseudonymAccount)+"-"
	case domain.DimensionResource:
		shared, prefix = env.set.ShareResourceIDs, string(storage.PseudonymResource)+"-"
	default:
		if known {
			return real, nil
		}
		return v, nil
	}
	if known && strings.HasPrefix(v, prefix) {
		if dim == domain.DimensionResource {
			// The stand-in of a resource name filters by its resource ID.
			return env.red.r.ResourceID(real), nil
		}
		return real, nil
	}
	if !shared {
		return "", toolErrorf("A filter value is not a known stand-in name. Use the names from the evidence, for example %s1.", prefix)
	}
	return v, nil
}

// withFilter returns the scope with f in place of its filter on the same dimension.
func withFilter(s domain.Scope, f domain.Filter) domain.Scope {
	out := domain.Scope{CostKinds: s.CostKinds, Currencies: s.Currencies}
	for _, x := range s.Filters {
		if x.Dimension != f.Dimension {
			out.Filters = append(out.Filters, x)
		}
	}
	out.Filters = append(out.Filters, f)
	return out
}

func inGroup(s domain.Scope, g analytics.CostGroup) domain.Scope {
	s.Currencies, s.CostKinds = []domain.Currency{g.Currency}, []domain.CostKind{g.CostKind}
	return s
}

// keyFilter selects the records of one result row. The "other" row excludes the values of the other rows. The row of
// kind account has all records of its billing account.
func keyFilter(d domain.Dimension, k analytics.DimensionKey, others []string) domain.Filter {
	switch k.Kind {
	case analytics.KeyMissing:
		return domain.Filter{Dimension: d, Missing: true}
	case analytics.KeyOther:
		return domain.Filter{Dimension: d, Values: others, Exclude: true, Missing: true}
	case analytics.KeyAccount:
		return domain.Filter{Dimension: domain.DimensionBillingAccount, Values: []string{k.Value}}
	}
	return domain.Filter{Dimension: d, Values: []string{k.Value}}
}

func options(s domain.Scope) analytics.QueryOptions {
	return analytics.QueryOptions{Scope: s, Measure: domain.MeasureEffective, TagValues: domain.TagValuesAsCharged}
}

func queryRef(f domain.QueryFunction, params any) *domain.QueryRef {
	ref, err := domain.NewQueryRef(f, params)
	if err != nil {
		// The parameters are request types of the engine, which always marshal.
		panic(err)
	}
	return &ref
}

func recordsRef(s domain.Scope, p domain.Period) *domain.QueryRef {
	return queryRef(domain.QueryRecords, analytics.RecordsRequest{Scope: s, TagValues: domain.TagValuesAsCharged, Period: p, Limit: 100})
}

func compareRef(s domain.Scope, a, b domain.Period) *domain.QueryRef {
	return queryRef(domain.QueryCompare, analytics.CompareRequest{QueryOptions: options(s), PeriodA: a, PeriodB: b, TopN: 10})
}

// rows counts the rows of a result and keeps at most maxRows (section 5.8.2).
type rows struct {
	list  []map[string]any
	total int
}

// room reports whether one more row fits. Each call counts one row.
func (r *rows) room() bool {
	r.total++
	return len(r.list) < maxRows
}

func (r *rows) add(row map[string]any) { r.list = append(r.list, row) }

// into puts the rows into the result under name, with truncated and rows_total when it omits rows.
func (r *rows) into(out map[string]any, name string) {
	if r.list == nil {
		r.list = []map[string]any{}
	}
	out[name] = r.list
	if r.total > len(r.list) {
		out["truncated"], out["rows_total"] = true, r.total
	}
}

func fmtMoney(m domain.Money) string { return m.Rounded().String() + " " + string(m.Currency) }

// fmtPercent shows a ratio as a percent with 1 decimal place. Analytics gives ratios as fractions.
func fmtPercent(d *domain.Decimal) string {
	if d == nil {
		return ""
	}
	return d.Mul(domain.DecimalOf(100)).Round(1).String() + " %"
}

func fmtPeriod(p domain.Period) string { return p.From.String() + " to " + p.To.String() }

// days is a period in plain words for the evidence labels, for example "Sep 1 to 30, 2026".
func days(p domain.Period) string {
	a, b := p.From.Time(), p.To.Time()
	switch {
	case p.From.Compare(p.To) == 0:
		return a.Format("Jan 2, 2006")
	case a.Year() != b.Year():
		return a.Format("Jan 2, 2006") + " to " + b.Format("Jan 2, 2006")
	case a.Month() != b.Month():
		return a.Format("Jan 2") + " to " + b.Format("Jan 2, 2006")
	}
	return a.Format("Jan 2") + " to " + b.Format("2, 2006")
}

// in names the currency and, when the cost is not actual, the cost kind of a label, for example ", in USD".
func in(g analytics.CostGroup) string {
	if g.CostKind == domain.CostKindActual || g.CostKind == "" {
		return ", in " + string(g.Currency)
	}
	return ", in " + string(g.Currency) + ", " + string(g.CostKind)
}

func periodOut(p analytics.PeriodStatus) map[string]any {
	return map[string]any{
		"from": p.Period.From.String(), "to": p.Period.To.String(), "days": p.DayCount,
		"days_with_data": p.DaysWithData, "provisional_days": p.ProvisionalDays,
	}
}

// putPercent adds a percent to a row, when the ratio exists.
func putPercent(row map[string]any, name string, d *domain.Decimal) {
	if d != nil {
		row[name] = fmtPercent(d)
	}
}

func runSummary(ctx context.Context, env *toolEnv, raw json.RawMessage) (any, error) {
	var a struct {
		Period domain.Period `json:"period"`
		Scope  []filterArg   `json:"scope"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if err := checkPeriod("period", a.Period); err != nil {
		return nil, err
	}
	scope, err := env.scope(a.Scope)
	if err != nil {
		return nil, err
	}
	resp, err := env.engine.Summary(ctx, analytics.SummaryRequest{QueryOptions: options(scope), Period: a.Period})
	if err != nil {
		return nil, asToolError(err)
	}
	var r rows
	for _, g := range resp.Groups {
		if !r.room() {
			continue
		}
		id := env.ev.add(env.costLabel(scope, "Net cost")+", "+days(a.Period)+in(g.CostGroup), fmtMoney(g.Net), recordsRef(inGroup(scope, g.CostGroup), a.Period))
		r.add(map[string]any{
			"id": id, "currency": g.Currency, "cost_kind": g.CostKind, "gross": fmtMoney(g.Gross), "credits": fmtMoney(g.Credits),
			"refunds": fmtMoney(g.Refunds), "net": fmtMoney(g.Net), "records": g.RecordCount,
		})
	}
	out := map[string]any{"period": periodOut(resp.Period)}
	r.into(out, "rows")
	return out, nil
}

type breakdownArgs struct {
	Period    domain.Period `json:"period"`
	Dimension string        `json:"dimension"`
	Scope     []filterArg   `json:"scope"`
	TopN      int           `json:"top_n"`
}

func runBreakdown(ctx context.Context, env *toolEnv, raw json.RawMessage) (any, error) {
	var a breakdownArgs
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if err := checkPeriod("period", a.Period); err != nil {
		return nil, err
	}
	dim, err := env.dimension(a.Dimension)
	if err != nil {
		return nil, err
	}
	if dim == "" {
		return nil, toolError{"The argument dimension is required."}
	}
	topN, err := limitArg("top_n", a.TopN, 10, maxTopN)
	if err != nil {
		return nil, err
	}
	scope, err := env.scope(a.Scope)
	if err != nil {
		return nil, err
	}
	resp, err := env.engine.Breakdown(ctx, analytics.BreakdownRequest{QueryOptions: options(scope), Period: a.Period, Dimension: dim, TopN: topN})
	if err != nil {
		return nil, asToolError(err)
	}
	var totals, r rows
	for _, g := range resp.Groups {
		gs := inGroup(scope, g.CostGroup)
		if totals.room() {
			id := env.ev.add(env.costLabel(scope, "Total cost")+", "+days(a.Period)+in(g.CostGroup), fmtMoney(g.Total), recordsRef(gs, a.Period))
			totals.add(map[string]any{"id": id, "currency": g.Currency, "cost_kind": g.CostKind, "total": fmtMoney(g.Total)})
		}
		values := rowValues(g.Rows, func(x analytics.BreakdownRow) analytics.DimensionKey { return x.Key })
		for _, row := range g.Rows {
			if !r.room() {
				continue
			}
			label := row.Key.Text() + ", " + days(a.Period) + in(g.CostGroup)
			value := fmtMoney(row.Amount)
			if row.Share != nil {
				value += ", " + fmtPercent(row.Share) + " of the total"
			}
			id := env.ev.add(label, value, recordsRef(withFilter(gs, keyFilter(dim, row.Key, values)), a.Period))
			out := map[string]any{"id": id, "currency": g.Currency, "cost_kind": g.CostKind, "key": row.Key.Text(), "amount": fmtMoney(row.Amount)}
			putPercent(out, "share", row.Share)
			r.add(out)
		}
	}
	out := map[string]any{"period": periodOut(resp.Period), "dimension": dim}
	totals.into(out, "totals")
	r.into(out, "rows")
	return out, nil
}

// rowValues returns the values of the value rows, for the filter of the "other" row.
func rowValues[T any](list []T, key func(T) analytics.DimensionKey) []string {
	out := []string{}
	for _, x := range list {
		if k := key(x); k.Kind == analytics.KeyValue {
			out = append(out, k.Value)
		}
	}
	return out
}

func limitArg(name string, v, def, max int) (int, error) {
	if v == 0 {
		return def, nil
	}
	if v < 1 || v > max {
		return 0, toolErrorf("The argument %s must be from 1 to %d.", name, max)
	}
	return v, nil
}

func runTrend(ctx context.Context, env *toolEnv, raw json.RawMessage) (any, error) {
	var a struct {
		Period domain.Period `json:"period"`
		Grain  domain.Grain  `json:"grain"`
		Scope  []filterArg   `json:"scope"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if err := checkPeriod("period", a.Period); err != nil {
		return nil, err
	}
	if !a.Grain.Valid() {
		return nil, toolError{"The argument grain must be day, week, or month."}
	}
	scope, err := env.scope(a.Scope)
	if err != nil {
		return nil, err
	}
	resp, err := env.engine.Trend(ctx, analytics.TrendRequest{QueryOptions: options(scope), Period: a.Period, Grain: a.Grain})
	if err != nil {
		return nil, asToolError(err)
	}
	var r rows
	for _, g := range resp.Groups {
		for _, series := range g.Series {
			for _, p := range series.Points {
				if !r.room() {
					continue
				}
				bucket := domain.Period{From: p.Start, To: p.End}
				id := env.ev.add(env.costLabel(scope, "Cost")+", "+days(bucket)+in(g.CostGroup), fmtMoney(p.Amount), recordsRef(inGroup(scope, g.CostGroup), bucket))
				r.add(map[string]any{
					"id": id, "currency": g.Currency, "cost_kind": g.CostKind, "start": p.Start.String(), "end": p.End.String(),
					"amount": fmtMoney(p.Amount), "provisional": p.Provisional,
				})
			}
		}
	}
	out := map[string]any{"period": periodOut(resp.Period), "grain": a.Grain}
	r.into(out, "points")
	return out, nil
}

// twoPeriodArgs are the arguments that compare_periods and get_top_contributors share.
type twoPeriodArgs struct {
	PeriodA   domain.Period `json:"period_a"`
	PeriodB   domain.Period `json:"period_b"`
	Dimension string        `json:"dimension"`
	Scope     []filterArg   `json:"scope"`
}

type compareArgs struct {
	twoPeriodArgs
	TopN int `json:"top_n"`
}

type contributorsArgs struct {
	twoPeriodArgs
	Limit int `json:"limit"`
}

// twoPeriods reads the arguments into dst and checks the shared ones in a.
func (env *toolEnv) twoPeriods(raw json.RawMessage, dst any, a *twoPeriodArgs) (domain.Dimension, domain.Scope, error) {
	if err := decodeArgs(raw, dst); err != nil {
		return "", domain.Scope{}, err
	}
	if err := checkPeriod("period_a", a.PeriodA); err != nil {
		return "", domain.Scope{}, err
	}
	if err := checkPeriod("period_b", a.PeriodB); err != nil {
		return "", domain.Scope{}, err
	}
	dim, err := env.dimension(a.Dimension)
	if err != nil {
		return "", domain.Scope{}, err
	}
	scope, err := env.scope(a.Scope)
	return dim, scope, err
}

func compareValues(row map[string]any, v analytics.CompareValues) {
	row["a"], row["b"], row["change"] = fmtMoney(v.A), fmtMoney(v.B), fmtMoney(v.Change)
	putPercent(row, "change_percent", v.RelativeChange)
	putPercent(row, "share_of_change", v.ShareOfChange)
}

func runCompare(ctx context.Context, env *toolEnv, raw json.RawMessage) (any, error) {
	var a compareArgs
	dim, scope, err := env.twoPeriods(raw, &a, &a.twoPeriodArgs)
	if err != nil {
		return nil, err
	}
	topN, err := limitArg("top_n", a.TopN, 10, maxTopN)
	if err != nil {
		return nil, err
	}
	resp, err := env.engine.Compare(ctx, analytics.CompareRequest{QueryOptions: options(scope), PeriodA: a.PeriodA, PeriodB: a.PeriodB, Dimension: dim, TopN: topN})
	if err != nil {
		return nil, asToolError(err)
	}
	periods := days(a.PeriodB) + ", compared with " + days(a.PeriodA)
	var totals, r rows
	for _, g := range resp.Groups {
		gs := inGroup(scope, g.CostGroup)
		if totals.room() {
			id := env.ev.add(env.costLabel(scope, "Total cost")+", "+periods+in(g.CostGroup),
				changeValue(g.Total), compareRef(gs, a.PeriodA, a.PeriodB))
			row := map[string]any{
				"id": id, "currency": g.Currency, "cost_kind": g.CostKind,
				"daily_average_a": fmtMoney(g.Total.DailyAverageA), "daily_average_b": fmtMoney(g.Total.DailyAverageB),
				"daily_average_change": fmtMoney(g.Total.DailyAverageChange),
			}
			compareValues(row, g.Total)
			delete(row, "share_of_change")
			putPercent(row, "daily_average_change_percent", g.Total.DailyAverageRelativeChange)
			if d := g.DataDayAverages; d != nil {
				avg := map[string]any{"days_a": d.DaysA, "days_b": d.DaysB, "a": fmtMoney(d.A), "b": fmtMoney(d.B), "change": fmtMoney(d.Change)}
				putPercent(avg, "change_percent", d.RelativeChange)
				row["data_day_averages"] = avg
			}
			totals.add(row)
		}
		values := rowValues(g.Rows, func(x analytics.CompareRow) analytics.DimensionKey { return x.Key })
		for _, cr := range g.Rows {
			if !r.room() {
				continue
			}
			id := env.ev.add(cr.Key.Text()+", "+periods+in(g.CostGroup),
				changeValue(cr.Values), compareRef(withFilter(gs, keyFilter(dim, cr.Key, values)), a.PeriodA, a.PeriodB))
			row := map[string]any{"id": id, "currency": g.Currency, "cost_kind": g.CostKind, "key": cr.Key.Text()}
			compareValues(row, cr.Values)
			r.add(row)
		}
	}
	out := map[string]any{"period_a": periodOut(resp.PeriodA), "period_b": periodOut(resp.PeriodB)}
	if dim != "" {
		out["dimension"] = dim
	}
	totals.into(out, "totals")
	r.into(out, "rows")
	return out, nil
}

// changeValue is the value of a change in the evidence list, for example "291.00 → 413.20 USD (+42.0 %)".
func changeValue(v analytics.CompareValues) string {
	s := v.A.Rounded().String() + " → " + fmtMoney(v.B)
	if v.RelativeChange != nil {
		s += " (" + fmtPercent(v.RelativeChange) + ")"
	}
	return s
}

func runContributors(ctx context.Context, env *toolEnv, raw json.RawMessage) (any, error) {
	var a contributorsArgs
	dim, scope, err := env.twoPeriods(raw, &a, &a.twoPeriodArgs)
	if err != nil {
		return nil, err
	}
	limit, err := limitArg("limit", a.Limit, 5, maxLimit)
	if err != nil {
		return nil, err
	}
	// Without a dimension, analytics also reads the tag keys. The tool omits the tag keys that are not shared.
	ask := limit
	if dim == "" {
		ask = maxRows
	}
	resp, err := env.engine.Contributors(ctx, analytics.ContributorsRequest{QueryOptions: options(scope), PeriodA: a.PeriodA, PeriodB: a.PeriodB, Dimension: dim, Limit: ask})
	if err != nil {
		return nil, asToolError(err)
	}
	periods := days(a.PeriodB) + ", compared with " + days(a.PeriodA)
	var totals, r rows
	for _, g := range resp.Groups {
		gs := inGroup(scope, g.CostGroup)
		if totals.room() {
			id := env.ev.add(env.costLabel(scope, "Total cost")+", "+periods+in(g.CostGroup),
				g.TotalA.Rounded().String()+" → "+fmtMoney(g.TotalB), compareRef(gs, a.PeriodA, a.PeriodB))
			total := map[string]any{
				"id": id, "currency": g.Currency, "cost_kind": g.CostKind, "total_a": fmtMoney(g.TotalA), "total_b": fmtMoney(g.TotalB), "change": fmtMoney(g.Change),
			}
			if g.Rest != nil && dim != "" {
				total["rest"] = map[string]any{"count": g.Rest.Count, "change": fmtMoney(g.Rest.Change)}
			}
			totals.add(total)
		}
		kept := 0
		for _, c := range g.Contributors {
			if !env.shared(c.Dimension) || kept == limit {
				continue
			}
			kept++
			if !r.room() {
				continue
			}
			id := env.ev.add(c.Key.Text()+", "+periods+in(g.CostGroup),
				c.A.Rounded().String()+" → "+fmtMoney(c.B), compareRef(withFilter(gs, keyFilter(c.Dimension, c.Key, nil)), a.PeriodA, a.PeriodB))
			row := map[string]any{
				"id": id, "currency": g.Currency, "cost_kind": g.CostKind, "dimension": c.Dimension, "key": c.Key.Text(), "status": c.Status,
				"a": fmtMoney(c.A), "b": fmtMoney(c.B), "change": fmtMoney(c.Change), "split": splitOut(c.Split),
			}
			putPercent(row, "share_of_change", c.ShareOfChange)
			r.add(row)
		}
	}
	out := map[string]any{"period_a": periodOut(resp.PeriodA), "period_b": periodOut(resp.PeriodB)}
	totals.into(out, "totals")
	r.into(out, "contributors")
	return out, nil
}

func splitOut(s analytics.PriceVolumeSplit) map[string]any {
	if !s.Available {
		return map[string]any{"available": false, "reason": string(s.Reason)}
	}
	out := map[string]any{"available": true}
	for name, m := range map[string]*domain.Money{"volume": s.Volume, "price": s.Price, "new_or_removed": s.NewOrRemoved, "without_quantity": s.WithoutQuantity} {
		if m != nil {
			out[name] = fmtMoney(*m)
		}
	}
	// The sum of the parts is equal to the change only with the charges with no quantity, so their reason comes with them.
	if s.WithoutQuantity != nil {
		out["without_quantity_reason"] = string(s.WithoutQuantityReason)
	}
	return out
}

func runListFindings(ctx context.Context, env *toolEnv, raw json.RawMessage) (any, error) {
	var a struct {
		Status      domain.FindingTab `json:"status"`
		Currency    domain.Currency   `json:"currency"`
		Limit       int               `json:"limit"`
		WithSavings bool              `json:"with_savings"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if a.Status == "" {
		a.Status = domain.TabOpen
	}
	if !a.Status.Valid() {
		return nil, toolError{"The argument status must be open, acknowledged, dismissed, resolved, or ended."}
	}
	limit, err := limitArg("limit", a.Limit, maxLimit, maxLimit)
	if err != nil {
		return nil, err
	}
	filter := findings.Filter{Tab: a.Status, Currency: a.Currency, Limit: limit}
	if a.WithSavings {
		// The limit applies after the filter, so that an estimate with a lower priority also counts.
		filter.Limit = 0
	}
	list, err := env.findings.List(ctx, filter)
	if err != nil {
		return nil, asToolError(err)
	}
	if a.WithSavings {
		list.Findings = slices.DeleteFunc(list.Findings, func(f storage.Finding) bool { return f.Savings == nil })
		list.Total = len(list.Findings)
		list.Findings = list.Findings[:min(limit, len(list.Findings))]
	}
	out := []map[string]any{}
	for _, f := range list.Findings {
		row := map[string]any{
			"id": env.ev.finding(f.Key, f.Title), "title": f.Title, "rule": f.RuleID, "impact": fmtMoney(f.Impact), "impact_label": f.ImpactLabel,
			"confidence": f.Confidence, "risk": f.Risk, "status": f.Status, "scope": env.scopeOut(f.Scope),
		}
		if f.EventStart != nil {
			row["event_start"] = f.EventStart.String()
		}
		if f.EventEnd != nil {
			row["event_end"] = f.EventEnd.String()
		}
		savingsOut(row, f.Savings)
		out = append(out, row)
	}
	return map[string]any{"status": a.Status, "findings": out, "total": list.Total}, nil
}

// scopeOut is the scope of a finding for the model. The values of the tag keys that are not shared stay hidden.
func (env *toolEnv) scopeOut(s domain.Scope) []map[string]any {
	out := []map[string]any{}
	for _, f := range s.Filters {
		values := f.Values
		if !env.shared(f.Dimension) {
			values = []string{"(not shared)"}
		}
		out = append(out, map[string]any{"dimension": f.Dimension, "values": values})
	}
	if len(s.Currencies) > 0 {
		out = append(out, map[string]any{"dimension": "currency", "values": s.Currencies})
	}
	return out
}

func runGetFinding(ctx context.Context, env *toolEnv, raw json.RawMessage) (any, error) {
	var a struct {
		Finding string `json:"finding"`
	}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	fid := normalizeID(a.Finding)
	key, ok := env.ev.findingKey(fid)
	if !ok {
		return nil, toolError{"The finding is not a finding ID of this conversation. Call list_findings first."}
	}
	d, err := env.findings.Get(ctx, key)
	if err != nil {
		return nil, asToolError(err)
	}
	return env.findingOut(fid, d), nil
}

// findingOut is one finding with its evidence as E-IDs.
func (env *toolEnv) findingOut(fid string, d findings.Detail) map[string]any {
	f := d.Finding
	evidence := []map[string]any{}
	for _, e := range f.Evidence {
		label, value := e.Label, observedText(e.Value, e.Previous)
		switch {
		case env.unsharedTag(e.QueryRef):
			// The label and the value can name a value of a tag key that is not shared, for example a contributor.
			label, value = "Evidence about a tag key that is not shared", "(not shared)"
		case len(e.Value.Tags) > 0:
			value = sharedTagsText(e.Value.Tags, env.set.TagKeys)
		case e.Label == redact.TagsLabel && e.Value.Text != domain.NoTagsText:
			// A finding of an older version stored its tags as one text. The text cannot show which part is a key, so
			// no part of it goes until the next analysis stores the tags as pairs.
			value = "(not shared)"
		}
		id := env.ev.add(f.Title+": "+label, value, e.QueryRef)
		evidence = append(evidence, map[string]any{"id": id, "label": label, "value": value})
	}
	out := map[string]any{
		"id": fid, "title": f.Title, "rule": f.RuleID, "status": f.Status, "confidence": f.Confidence, "risk": f.Risk,
		"impact": fmtMoney(f.Impact), "impact_label": f.ImpactLabel, "observation": f.Observation.Summary, "method": f.Observation.Method,
		"period": map[string]any{"from": f.Observation.Period.From.String(), "to": f.Observation.Period.To.String()},
		"scope":  env.scopeOut(f.Scope), "evidence": evidence, "missing_data": nonNil(f.MissingData),
		"next_steps": map[string]any{"investigate": nonNil(f.NextSteps.Investigate), "change": nonNil(f.NextSteps.Change)},
	}
	putPercent(out, "change_percent", f.Observation.ChangeRatio)
	if f.Savings != nil {
		out["savings"] = env.savingsEvidence(f.Title, f.Savings)
	}
	return out
}

// sharedTagsText shows the tags of the allowlist, and says when the tool left out other tags (section 5.8.3).
func sharedTagsText(tags []domain.Tag, keys []string) string {
	kept, dropped := redact.FilterTags(tags, keys, false)
	switch {
	case len(kept) == 0:
		return "(not shared)"
	case dropped:
		return domain.TagsText(kept) + ", (other tags not shared)"
	}
	return domain.TagsText(kept)
}

// unsharedTag reports whether a query reference uses a tag key that is not on the allowlist.
func (env *toolEnv) unsharedTag(ref *domain.QueryRef) bool {
	if ref == nil {
		return false
	}
	tree, err := decodeTree(ref.Params)
	if err != nil {
		// The tool hides a reference that it cannot read, as the safe choice.
		return true
	}
	// A contributors query with no dimension reads all dimensions, also the tag keys
	// that are not shared. Rules of older versions stored such queries, so they stay hidden.
	params, _ := tree.(map[string]any)
	if dim, _ := params["dimension"].(string); ref.Function == domain.QueryContributors && dim == "" {
		return true
	}
	hidden := false
	walkStrings(tree, "", func(field, s string) string {
		if field == "dimension" && !env.shared(domain.Dimension(s)) {
			hidden = true
		}
		return s
	})
	return hidden
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// observedText shows a value of a finding, with the earlier value before it, for example "291.00 → 413.20 USD".
func observedText(v domain.ObservedValue, previous *domain.ObservedValue) string {
	text := valueText(v)
	if previous != nil {
		text = valueText(*previous) + " → " + text
	}
	return text
}

func valueText(v domain.ObservedValue) string {
	var s string
	switch {
	case v.Money != nil:
		s = fmtMoney(*v.Money)
	case v.Number != nil:
		s = v.Number.String()
	case len(v.Tags) > 0:
		s = domain.TagsText(v.Tags)
	default:
		s = v.Text
	}
	if v.Unit != "" {
		s += " " + v.Unit
	}
	return s
}

func runCoverage(ctx context.Context, env *toolEnv, raw json.RawMessage) (any, error) {
	var a struct{}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	cov, err := env.engine.Coverage(ctx)
	if err != nil {
		return nil, err
	}
	if cov.Empty {
		return map[string]any{"empty": true}, nil
	}
	var accounts, currencies rows
	for _, acc := range cov.Accounts {
		if !accounts.room() {
			continue
		}
		span := domain.Period{From: acc.FirstDate, To: acc.LastDate}
		id := env.ev.add(fmt.Sprintf("Data of the account %s at %s", acc.BillingAccountID, acc.Provider),
			fmt.Sprintf("%s, %d days missing", days(span), len(acc.MissingDays)), nil)
		accounts.add(map[string]any{
			"id": id, "provider": acc.Provider, "account": acc.BillingAccountID, "first_date": acc.FirstDate.String(),
			"last_date": acc.LastDate.String(), "missing_days": len(acc.MissingDays), "currencies": acc.Currencies,
		})
	}
	for _, c := range cov.Currencies {
		if !currencies.room() {
			continue
		}
		share := c.ResourceIDShare
		id := env.ev.add(fmt.Sprintf("Share of %s cost with a resource ID", c.Currency), fmtPercent(&share), nil)
		tags := []map[string]any{}
		for _, t := range c.TagShares {
			if env.tagShared(t.Key) {
				ts := t.Share
				tags = append(tags, map[string]any{"key": t.Key, "share": fmtPercent(&ts)})
			}
		}
		currencies.add(map[string]any{"id": id, "currency": c.Currency, "resource_id_share": fmtPercent(&share), "tag_shares": tags})
	}
	missing := make([]string, 0, min(len(cov.MissingDays), maxRows))
	for _, d := range cov.MissingDays[:min(len(cov.MissingDays), maxRows)] {
		missing = append(missing, d.String())
	}
	notRun, err := env.rulesNotRun(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"first_date": cov.FirstDate.String(), "data_end_date": cov.DataEndDate.String(), "reference_date": cov.ReferenceDate.String(),
		"settle_window_days": cov.SettleWindowDays, "missing_days": len(cov.MissingDays), "missing_day_list": missing,
		"purchases_not_spread": cov.PurchasesNotSpread, "effective_cost_missing": cov.EffectiveCostMissing,
		"rules_not_run": notRun,
	}
	accounts.into(out, "accounts")
	currencies.into(out, "currencies")
	return out, nil
}

// rulesNotRun lists the rules that are off, or that did not run or omitted data in the latest run.
func (env *toolEnv) rulesNotRun(ctx context.Context) ([]map[string]any, error) {
	infos, err := env.findings.Rules(ctx)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, r := range infos {
		switch {
		case !r.Setting.Enabled:
			out = append(out, map[string]any{"rule": r.Rule.ID(), "status": domain.RuleTurnedOff, "reason": "The user turned the rule off."})
		case r.LastRun != nil && (r.LastRun.Status != domain.RuleEvaluated || len(r.LastRun.Notes) > 0):
			out = append(out, map[string]any{"rule": r.Rule.ID(), "status": r.LastRun.Status, "reason": r.LastRun.Reason, "notes": nonNil(r.LastRun.Notes)})
		}
	}
	return out, nil
}
