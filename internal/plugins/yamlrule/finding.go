package yamlrule

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/duckdb/duckdb-go/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins/pluginrule"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
)

// window is the period that a run of a rule examines: the window_days that end at the reference date of the workspace.
type window struct {
	reference domain.Date
	start     domain.Date
	days      int
}

func windowOf(reference domain.Date, days int) window {
	return window{reference: reference, start: reference.AddDays(1 - days), days: days}
}

// valueKind is the kind of value that a result column must hold.
type valueKind string

const (
	kindText   valueKind = "text"
	kindDate   valueKind = "a date"
	kindNumber valueKind = "a number"
)

func kindOf(t duckdb.Type) valueKind {
	switch t {
	case duckdb.TYPE_VARCHAR:
		return kindText
	case duckdb.TYPE_DATE:
		return kindDate
	case duckdb.TYPE_TINYINT, duckdb.TYPE_SMALLINT, duckdb.TYPE_INTEGER, duckdb.TYPE_BIGINT, duckdb.TYPE_UTINYINT,
		duckdb.TYPE_USMALLINT, duckdb.TYPE_UINTEGER, duckdb.TYPE_UBIGINT, duckdb.TYPE_HUGEINT, duckdb.TYPE_UHUGEINT,
		duckdb.TYPE_FLOAT, duckdb.TYPE_DOUBLE, duckdb.TYPE_DECIMAL:
		return kindNumber
	}
	return ""
}

// need is a result column that the template needs, with the kind of its values.
type need struct {
	name string
	kind valueKind
}

// neededColumns returns the columns that the template needs, in the order of the checks.
func neededColumns(d Definition) []need {
	out := []need{{"provider", kindText}, {"billing_account_id", kindText}, {"currency", kindText}}
	if d.Kind == domain.RuleEvent {
		out = append(out, need{"event_start", kindDate}, need{"event_end", kindDate})
	}
	for _, c := range d.Finding.Scope {
		out = append(out, need{c, kindText})
	}
	out = append(out, need{d.Finding.Impact.Column, kindNumber})
	for _, c := range d.Finding.Money {
		out = append(out, need{c, kindNumber})
	}
	for _, e := range d.Finding.Evidence {
		out = append(out, need{e.Column, kindNumber})
	}
	return out
}

// checkColumns checks the result columns against the template (section 5.11.4, result columns).
func checkColumns(d Definition, cols []column) error {
	have := map[string]duckdb.Type{}
	for _, c := range cols {
		if _, ok := have[c.name]; ok {
			return checkFailure("The query has two columns with the name "+c.name+".", "Give each column its own name.")
		}
		have[c.name] = c.typ
	}
	for _, n := range neededColumns(d) {
		t, ok := have[n.name]
		if !ok {
			return checkFailure("The query has no column "+n.name+".", "Add the column "+n.name+" to the SELECT list.")
		}
		if kindOf(t) != n.kind {
			return checkFailure("The column "+n.name+" of the query must be "+string(n.kind)+".", "Change the type of the column, for example with a cast.")
		}
	}
	for _, e := range d.Finding.Evidence {
		if e.Unit != "" && slices.Contains(d.Finding.Money, e.Column) {
			return checkFailure("The evidence column "+e.Column+" is in finding.money, so it cannot have a unit.", "Remove the unit. The currency of the row is the unit.")
		}
	}
	return checkPlaceholders(d, have)
}

var placeholder = regexp.MustCompile(`\{\{([^{}]*)\}\}`)

// templateTexts returns each text of the template that can contain placeholders, with its key.
func templateTexts(t Template) [][2]string {
	out := [][2]string{{"finding.title", t.Title}, {"finding.observation", t.Observation}, {"finding.why", t.Why}}
	for _, e := range t.Evidence {
		out = append(out, [2]string{"finding.evidence.label", e.Label})
	}
	for key, texts := range map[string][]string{
		"finding.confidence_reasons": t.ConfidenceReasons, "finding.risk_reasons": t.RiskReasons,
		"finding.next_steps.investigate": t.Investigate, "finding.next_steps.change": t.Change,
	} {
		for _, s := range texts {
			out = append(out, [2]string{key, s})
		}
	}
	slices.SortStableFunc(out, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	return out
}

func checkPlaceholders(d Definition, have map[string]duckdb.Type) error {
	for _, kt := range templateTexts(d.Finding) {
		for _, m := range placeholder.FindAllStringSubmatch(kt[1], -1) {
			name := m[1]
			if _, ok := have[name]; ok || name == "window_days" {
				continue
			}
			if p, ok := strings.CutPrefix(name, "param."); ok && slices.ContainsFunc(d.Params, func(x detection.Param) bool { return x.Name == p }) {
				continue
			}
			return checkFailure(kt[0]+" uses {{"+name+"}}, but the query has no such column.",
				"Use the name of a result column, {{param.<name>}}, or {{window_days}}.")
		}
	}
	return nil
}

// invalid is the failure of a result that is not valid.
func invalid(check string) *failure {
	return &failure{reason: detection.InvalidResult + check + "."}
}

// row is one result row by column name.
type row map[string]driver.Value

// findingsOf makes one finding of each row. tagKeys holds the tag key of each rollup tag slot.
func findingsOf(r *Rule, w window, params detection.Params, cols []string, values [][]driver.Value, tagKeys map[int]string) ([]detection.Finding, error) {
	seen := map[string]bool{}
	out := make([]detection.Finding, 0, len(values))
	for _, v := range values {
		if len(v) != len(cols) {
			return nil, errors.New("the rule sandbox gave a row with another number of columns")
		}
		rw := row{}
		for i, c := range cols {
			rw[c] = v[i]
		}
		f, err := findingOf(r, w, params, rw, tagKeys)
		if err != nil {
			return nil, err
		}
		key, err := domain.ScopeKey(f.Scope)
		if err != nil {
			return nil, invalid("a row has a scope that is not valid")
		}
		if f.EventStart != nil {
			key += " " + f.EventStart.String()
		}
		if seen[key] {
			return nil, &failure{reason: "Two rows of the query have the same scope."}
		}
		seen[key] = true
		out = append(out, f)
	}
	return out, nil
}

func findingOf(r *Rule, w window, params detection.Params, rw row, tagKeys map[int]string) (detection.Finding, error) {
	t := r.def.Finding
	scope, currency, err := scopeOf(rw, t.Scope, tagKeys)
	if err != nil {
		return detection.Finding{}, err
	}
	period := domain.Period{From: w.start, To: w.reference}
	var f detection.Finding
	if r.def.Kind == domain.RuleEvent {
		if period, err = eventPeriod(rw, w.reference); err != nil {
			return detection.Finding{}, err
		}
		f.EventStart, f.EventEnd = &period.From, &period.To
	}
	fill := filler{row: rw, money: t.Money, currency: currency, params: params, window: w.days}
	records, err := domain.NewQueryRef(domain.QueryRecords, analytics.RecordsRequest{Scope: scope, TagValues: domain.TagValuesAsCharged, Period: period, Limit: 100})
	if err != nil {
		return detection.Finding{}, err
	}
	chart, err := domain.NewQueryRef(domain.QueryTrend, analytics.TrendRequest{
		QueryOptions: analytics.QueryOptions{Scope: scope, Measure: domain.MeasureEffective, TagValues: domain.TagValuesAsCharged},
		Period:       period, Grain: domain.GrainDay, TopN: 6,
	})
	if err != nil {
		return detection.Finding{}, err
	}
	for i, e := range t.Evidence {
		v, err := observed(rw, e, t.Money, currency)
		if err != nil {
			return detection.Finding{}, err
		}
		f.Evidence = append(f.Evidence, domain.EvidenceItem{ID: fmt.Sprintf("E%d", i+1), Label: fill.text(e.Label), Value: v, QueryRef: &records})
	}
	impact, label, err := impactOf(rw, t.Impact, currency)
	if err != nil {
		return detection.Finding{}, err
	}
	f.Scope = scope
	f.Title = fill.text(t.Title)
	f.Observation = domain.Observation{
		Summary: fill.text(t.Observation), Observed: f.Evidence[0].Value, Period: period,
		Method: "Custom rule from the plugin " + r.Plugin.Name, Chart: &chart,
	}
	f.WhyItMatters = fill.text(t.Why)
	f.Impact, f.ImpactLabel = impact, label
	f.Confidence, f.ConfidenceReasons = t.Confidence, fill.texts(t.ConfidenceReasons)
	f.Risk, f.RiskReasons = t.Risk, fill.texts(t.RiskReasons)
	f.MissingData = []string{}
	f.NextSteps = domain.NextSteps{Investigate: fill.texts(t.Investigate), Change: fill.texts(t.Change)}
	if key := longText(f); key != "" {
		return detection.Finding{}, invalid("the filled text of " + key + " is longer than 500 characters")
	}
	return f, nil
}

// longText returns the key of the first filled text of the template that is longer than 500 characters (pluginrule.TooLong), or "".
func longText(f detection.Finding) string {
	texts := [][2]string{{"finding.title", f.Title}, {"finding.observation", f.Observation.Summary}, {"finding.why", f.WhyItMatters}}
	for _, e := range f.Evidence {
		texts = append(texts, [2]string{"finding.evidence.label", e.Label})
	}
	for key, list := range map[string][]string{
		"finding.confidence_reasons": f.ConfidenceReasons, "finding.risk_reasons": f.RiskReasons,
		"finding.next_steps.investigate": f.NextSteps.Investigate, "finding.next_steps.change": f.NextSteps.Change,
	} {
		for _, s := range list {
			texts = append(texts, [2]string{key, s})
		}
	}
	slices.SortStableFunc(texts, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	for _, kt := range texts {
		if pluginrule.TooLong(kt[1]) {
			return kt[0]
		}
	}
	return ""
}

// scopeDimensions are the dimensions of the rollup columns that are not tag columns.
var scopeDimensions = map[string]domain.Dimension{
	"sub_account_id": domain.DimensionSubAccount, "service_category": domain.DimensionServiceCategory,
	"service_name": domain.DimensionService, "resource_id": domain.DimensionResource, "region_id": domain.DimensionRegion,
	"sku_id": domain.DimensionSKU, "charge_category": domain.DimensionChargeCategory,
	"charge_frequency": domain.DimensionChargeFrequency, "pricing_category": domain.DimensionPricingCategory,
}

// scopeOf returns the scope of a row: its provider, billing account, and currency, and each column of finding.scope.
// A NULL value matches the records with no value. A tag column of a slot with no tag key has no data, so its NULL
// value adds no filter. The values lose their control and format characters (pluginrule.CleanScope).
func scopeOf(rw row, columns []string, tagKeys map[int]string) (domain.Scope, domain.Currency, error) {
	var s domain.Scope
	for _, c := range []string{"provider", "billing_account_id"} {
		v, ok := rw[c].(string)
		if !ok || v == "" {
			return s, "", invalid("the column " + c + " has no value")
		}
		d := domain.DimensionProvider
		if c == "billing_account_id" {
			d = domain.DimensionBillingAccount
		}
		s.Filters = append(s.Filters, domain.Filter{Dimension: d, Values: []string{v}})
	}
	code, _ := rw["currency"].(string)
	currency := domain.Currency(code)
	if !currency.Known() {
		return s, "", invalid("the column currency has a value that is not an ISO 4217 code")
	}
	s.Currencies = []domain.Currency{currency}
	for _, c := range columns {
		d, ok := scopeDimensions[c]
		if !ok {
			slot, _ := strconv.Atoi(strings.TrimPrefix(c, "tag_"))
			key, hasKey := tagKeys[slot]
			if !hasKey {
				if rw[c] != nil {
					return s, "", invalid("the column " + c + " has a value, but the rollup has no tag key in this column")
				}
				continue
			}
			d = domain.TagDimension(key)
		}
		if rw[c] == nil {
			s.Filters = append(s.Filters, domain.Filter{Dimension: d, Missing: true})
			continue
		}
		s.Filters = append(s.Filters, domain.Filter{Dimension: d, Values: []string{fmt.Sprint(rw[c])}})
	}
	return pluginrule.CleanScope(s), currency, nil
}

func eventPeriod(rw row, reference domain.Date) (domain.Period, error) {
	start, ok1 := rw["event_start"].(time.Time)
	end, ok2 := rw["event_end"].(time.Time)
	if !ok1 || !ok2 {
		return domain.Period{}, invalid("an event has no event_start or event_end")
	}
	p := domain.Period{From: domain.DateOf(start), To: domain.DateOf(end)}
	if p.From.Compare(p.To) > 0 || p.To.Compare(reference) > 0 {
		return domain.Period{}, invalid("an event must have event_start on or before event_end, and event_end on or before $reference_date")
	}
	return p, nil
}

func observed(rw row, e EvidenceItem, money []string, currency domain.Currency) (domain.ObservedValue, error) {
	d, ok := decimalOf(rw[e.Column])
	if !ok {
		return domain.ObservedValue{}, invalid("the evidence column " + e.Column + " has no value")
	}
	if !detection.Fits(d) {
		return domain.ObservedValue{}, tooLarge(e.Column)
	}
	if slices.Contains(money, e.Column) {
		return domain.ObservedValue{Money: &domain.Money{Amount: d, Currency: currency}}, nil
	}
	return pluginrule.RoundValue(domain.ObservedValue{Number: &d, Unit: e.Unit}), nil
}

// monthDays changes a daily cost to a monthly cost (section 5.4.4).
var monthDays = domain.MustDecimal("30.44")

func impactOf(rw row, i Impact, currency domain.Currency) (domain.Money, domain.ImpactLabel, error) {
	d, ok := decimalOf(rw[i.Column])
	if !ok || d.Sign() < 0 {
		return domain.Money{}, "", invalid("the impact column " + i.Column + " must have a value of 0 or more")
	}
	label := domain.ImpactOneTime
	switch i.Type {
	case ImpactDaily:
		d, label = d.Mul(monthDays).Round(10), domain.ImpactIfItContinues
	case ImpactMonthly:
		label = domain.ImpactEachMonth
	}
	if !detection.Fits(d) {
		return domain.Money{}, "", tooLarge(i.Column)
	}
	return domain.Money{Amount: d, Currency: currency}, label, nil
}

// tooLarge is the failure of a number that does not fit DECIMAL(38, 10), the type of the money columns.
func tooLarge(column string) *failure { return invalid("the column " + column + " is too large") }

// decimalOf returns a number of a result row with at most 10 decimal places, the scale of DECIMAL(38, 10).
func decimalOf(v driver.Value) (domain.Decimal, bool) {
	var text string
	switch v := v.(type) {
	case int8, int16, int32, int64, uint8, uint16, uint32, uint64:
		text = fmt.Sprint(v)
	case *big.Int:
		text = v.String()
	case float32:
		return decimalOf(float64(v))
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return domain.Decimal{}, false
		}
		text = strconv.FormatFloat(v, 'f', -1, 64)
	case duckdb.Decimal:
		text = decimalText(v)
	case domain.Decimal:
		return v.Round(10), true
	default:
		return domain.Decimal{}, false
	}
	d, err := domain.ParseDecimal(text)
	if err != nil {
		return domain.Decimal{}, false
	}
	return d.Round(10), true
}

func decimalText(v duckdb.Decimal) string {
	digits := new(big.Int).Abs(v.Value).String()
	sign := ""
	if v.Value.Sign() < 0 {
		sign = "-"
	}
	scale := int(v.Scale)
	if scale == 0 {
		return sign + digits
	}
	if len(digits) <= scale {
		digits = strings.Repeat("0", scale-len(digits)+1) + digits
	}
	return sign + digits[:len(digits)-scale] + "." + digits[len(digits)-scale:]
}

// filler fills the placeholders of the template texts with the values of one row (section 5.11.4, template values).
type filler struct {
	row      row
	money    []string
	currency domain.Currency
	params   detection.Params
	window   int
}

// text fills the placeholders of s. It deletes the control and format characters (Unicode Cc and Cf) of the
// result, because a value of the data can change the output of a terminal.
func (f filler) text(s string) string {
	return redact.Clean(f.fill(s))
}

func (f filler) fill(s string) string {
	return placeholder.ReplaceAllStringFunc(s, func(m string) string {
		name := m[2 : len(m)-2]
		if v, ok := f.row[name]; ok {
			return f.value(name, v)
		}
		if p, ok := strings.CutPrefix(name, "param."); ok {
			return numberText(f.params[p])
		}
		return strconv.Itoa(f.window)
	})
}

func (f filler) texts(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = f.text(s)
	}
	return out
}

func (f filler) value(name string, v driver.Value) string {
	if v == nil {
		return "none"
	}
	switch v := v.(type) {
	case string:
		return v
	case time.Time:
		return v.Format("Jan 2, 2006")
	case bool:
		return strconv.FormatBool(v)
	}
	d, ok := decimalOf(v)
	if !ok {
		return fmt.Sprint(v)
	}
	if slices.Contains(f.money, name) {
		return domain.Grouped(domain.Money{Amount: d, Currency: f.currency}.Rounded().String(), "-")
	}
	return numberText(d)
}

// numberText shows a number with at most 2 decimal places and a comma between the groups of thousands, for example 1,234.5.
func numberText(d domain.Decimal) string {
	s := d.Round(2).String()
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return domain.Grouped(s, "-")
}

// problemOf returns the validation problem of an error of Check.
func problemOf(err error) plugins.Problem {
	var f *failure
	if errors.As(err, &f) {
		if f.problem.Text != "" {
			return f.problem
		}
		return plugins.Problem{Text: f.reason, Fix: "Correct rule.query in plugin.yaml."}
	}
	return plugins.Problem{Text: "The query of rule.query cannot be checked.", Fix: "Correct rule.query in plugin.yaml."}
}

// otherText is a value of a type that the template has no form for, for example a list. It shows as its text.
type otherText string

func (o otherText) String() string { return string(o) }

// fromWire changes the rows of the rule process into the values of the template.
func fromWire(rows [][]wireValue) [][]driver.Value {
	out := make([][]driver.Value, len(rows))
	for i, r := range rows {
		out[i] = make([]driver.Value, len(r))
		for j, v := range r {
			out[i][j] = valueOf(v)
		}
	}
	return out
}

func valueOf(v wireValue) driver.Value {
	switch v.Kind {
	case "text":
		return v.Text
	case "date":
		if t, err := time.Parse(time.RFC3339Nano, v.Text); err == nil {
			return t
		}
	case "bool":
		return v.Text == "true"
	case "number":
		if d, err := domain.ParseDecimal(v.Text); err == nil {
			return d
		}
	case "null":
		return nil
	}
	return otherText(v.Text)
}
