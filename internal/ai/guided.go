package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// wordRules are the word rules of the classifier, in order (section 5.8.1).
var wordRules = []struct {
	qtype QuestionType
	words []string
}{
	{QuestionSavings, []string{"save", "saving", "cheaper", "reduce", "waste"}},
	{QuestionUnitCost, []string{"per unit", "per request", "per token", "unit cost", "tokens cost", "token cost", "million tokens", "cost of a request"}},
	{QuestionMissingData, []string{"missing", "gap", "coverage", "complete", "not checked"}},
	{QuestionIncrease, []string{"increase", "rise", "rose", "up", "grow", "spike", "jump", "change", "drop", "decrease", "why"}},
	{QuestionPriority, []string{"look at first", "check first", "start with", "priority", "should i look", "should i check"}},
	{QuestionBreakdown, []string{"where", "which", "what", "top", "most", "biggest", "breakdown"}},
}

var wordText = regexp.MustCompile(`[a-z0-9_]+`)

// phrases holds a pattern for each rule word with a space, made one time.
var phrases = func() map[string]*regexp.Regexp {
	out := map[string]*regexp.Regexp{}
	for _, rule := range wordRules {
		for _, w := range rule.words {
			if strings.Contains(w, " ") {
				out[w] = regexp.MustCompile(`\b` + regexp.QuoteMeta(w) + `\b`)
			}
		}
	}
	return out
}()

// hasWord reports whether a question in lower case contains a word or a
// phrase. A word also matches with the usual English endings, so that "save"
// matches "saved" and "saving" matches "savings".
func hasWord(q string, words []string, w string) bool {
	if re, ok := phrases[w]; ok {
		return re.MatchString(q)
	}
	stem := strings.TrimSuffix(w, "e")
	return slices.ContainsFunc(words, func(x string) bool {
		return x == w || x == w+"s" || x == w+"es" || x == w+"d" || x == w+"ed" || x == stem+"ing" || x == w+"ing" || x == w+"ings"
	})
}

// classify puts a question into one of the eight types. The first rule that matches sets the type.
func classify(question, findingKey string) QuestionType {
	if findingKey != "" {
		return QuestionFinding
	}
	q := strings.ToLower(question)
	words := wordText.FindAllString(q, -1)
	for _, rule := range wordRules {
		if slices.ContainsFunc(rule.words, func(w string) bool { return hasWord(q, words, w) }) {
			return rule.qtype
		}
	}
	return QuestionGeneral
}

// plannedCall is one tool call that guided mode makes.
type plannedCall struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
}

// guidedParams are the period, the comparison period, the dimension, and the scope of a guided question.
type guidedParams struct {
	period, compare domain.Period
	dimension       domain.Dimension
	filters         []filterArg
	// question is the redacted question in lower case.
	question string
}

// unitDriver returns the driver of a unit cost question: a question about tokens selects tokens, each other question requests.
func unitDriver(lower string) string {
	if strings.Contains(lower, "token") {
		return domain.MetricInferenceToks
	}
	return domain.MetricInferenceReqs
}

// currency returns the currency of a scope with one currency, or "". The findings of the evidence then have that currency too.
func (p guidedParams) currency() string {
	for _, f := range p.filters {
		if f.Dimension == "currency" && len(f.Values) == 1 {
			return f.Values[0]
		}
	}
	return ""
}

var months = []struct {
	names []string
	month time.Month
}{
	{[]string{"january", "jan"}, time.January}, {[]string{"february", "feb"}, time.February},
	{[]string{"march", "mar"}, time.March}, {[]string{"april", "apr"}, time.April},
	// "may" is also a common verb, so it selects May only with a year or after "in".
	{[]string{"in may", "may 20"}, time.May}, {[]string{"june", "jun"}, time.June},
	{[]string{"july", "jul"}, time.July}, {[]string{"august", "aug"}, time.August},
	{[]string{"september", "sept", "sep"}, time.September}, {[]string{"october", "oct"}, time.October},
	{[]string{"november", "nov"}, time.November}, {[]string{"december", "dec"}, time.December},
}

var yearText = regexp.MustCompile(`\b(20[0-9]{2})\b`)

// dimensionWords map the words of a question to a dimension.
var dimensionWords = map[string]domain.Dimension{
	"service": domain.DimensionService, "account": domain.DimensionBillingAccount, "region": domain.DimensionRegion,
	"resource": domain.DimensionResource, "sku": domain.DimensionSKU,
}

// params reads the guided parameters from a question (section 5.8.1, "Guided parameters").
// q is the redacted question, so stand-in names become scope filters.
func params(q string, ref domain.Date, services, billingAccounts []string, set AssistantSettings, red *redact.Redactor) guidedParams {
	lower := strings.ToLower(q)
	words := wordText.FindAllString(lower, -1)
	p := guidedParams{dimension: domain.DimensionService, question: lower}
	p.period = reports.LastFullMonth(ref)
	if m, ok := monthIn(lower, words, ref); ok {
		p.period = m
	}
	if hasWord(lower, words, "week") {
		p.period = domain.Period{From: ref.AddDays(-6), To: ref}
		p.compare = domain.Period{From: ref.AddDays(-13), To: ref.AddDays(-7)}
	} else {
		p.compare = reports.PeriodBefore(p.period)
	}
	first := len(lower) + 1
	for _, w := range words {
		dim, ok := dimensionWords[strings.TrimSuffix(w, "s")]
		if !ok && slices.Contains(set.TagKeys, w) {
			dim, ok = domain.TagDimension(w), true
		}
		if ok {
			if i := strings.Index(lower, w); i < first {
				first, p.dimension = i, dim
			}
		}
	}
	var named []string
	if len(services) > 0 {
		// One pattern for all services. They are longest first, so a longer name wins over a name inside it.
		quoted := make([]string, len(services))
		byLower := make(map[string]string, len(services))
		for i, s := range services {
			quoted[i] = regexp.QuoteMeta(s)
			byLower[strings.ToLower(s)] = s
		}
		re := regexp.MustCompile(`(?i)\b(?:` + strings.Join(quoted, "|") + `)\b`)
		for _, loc := range re.FindAllStringIndex(q, -1) {
			// A name before the word "account" names an account, for example "storage account", not the service.
			if accountWord.MatchString(q[loc[1]:]) {
				continue
			}
			if s := byLower[strings.ToLower(q[loc[0]:loc[1]])]; !slices.Contains(named, s) {
				named = append(named, s)
			}
		}
	}
	if len(named) > 0 {
		p.filters = append(p.filters, filterArg{Dimension: string(domain.DimensionService), Values: named})
	}
	byDim := map[domain.Dimension][]string{}
	for _, loc := range redact.Pseudonyms(q) {
		name := q[loc[0]:loc[1]]
		real, ok := red.Real(name)
		if !ok || strings.HasPrefix(name, string(storage.PseudonymConnection)+"-") {
			continue
		}
		dim := domain.DimensionResource
		if strings.HasPrefix(name, "account-") {
			dim = domain.DimensionSubAccount
			if slices.Contains(billingAccounts, real) {
				dim = domain.DimensionBillingAccount
			}
		}
		if !slices.Contains(byDim[dim], name) {
			byDim[dim] = append(byDim[dim], name)
		}
	}
	for _, dim := range []domain.Dimension{domain.DimensionBillingAccount, domain.DimensionSubAccount, domain.DimensionResource} {
		if len(byDim[dim]) > 0 {
			p.filters = append(p.filters, filterArg{Dimension: string(dim), Values: byDim[dim]})
		}
	}
	return p
}

// accountWord matches the word "account" or "accounts" at the start of a text.
var accountWord = regexp.MustCompile(`(?i)^\s+accounts?\b`)

// monthIn returns the month that a question names, in the year that the question names.
// Without a year, it returns the latest such month that starts on or before the reference date.
func monthIn(lower string, words []string, ref domain.Date) (domain.Period, bool) {
	for _, m := range months {
		if !slices.ContainsFunc(m.names, func(n string) bool { return hasMonthName(lower, words, n) }) {
			continue
		}
		year := ref.Time().Year()
		if y := yearText.FindStringSubmatch(lower); y != nil {
			year, _ = strconv.Atoi(y[1])
		} else if domain.NewDate(year, m.month, 1).Compare(ref) > 0 {
			year--
		}
		return reports.MonthOf(domain.NewDate(year, m.month, 1)), true
	}
	return domain.Period{}, false
}

func hasMonthName(lower string, words []string, name string) bool {
	if strings.Contains(name, " ") {
		return strings.Contains(lower, name)
	}
	return slices.Contains(words, name)
}

func periodArg(p domain.Period) map[string]any {
	return map[string]any{"from": p.From.String(), "to": p.To.String()}
}

// plan returns the fixed tool calls of a question type (section 5.8.1).
func plan(qtype QuestionType, p guidedParams, fid string) []plannedCall {
	scoped := func(args map[string]any) map[string]any {
		if len(p.filters) > 0 {
			args["scope"] = p.filters
		}
		return args
	}
	findings := func(limit int) plannedCall {
		args := map[string]any{"status": "open", "limit": limit}
		if c := p.currency(); c != "" {
			args["currency"] = c
		}
		return plannedCall{Tool: "list_findings", Arguments: args}
	}
	topFindings := findings(5)
	switch qtype {
	case QuestionFinding:
		return []plannedCall{{Tool: "get_finding", Arguments: map[string]any{"finding": fid}}}
	case QuestionSavings:
		savings := findings(10)
		savings.Arguments["with_savings"] = true
		return []plannedCall{savings}
	case QuestionUnitCost:
		driver := unitDriver(p.question)
		return []plannedCall{
			{Tool: "get_unit_cost", Arguments: scoped(map[string]any{"period": periodArg(p.period), "driver": driver})},
			{Tool: "get_unit_cost", Arguments: scoped(map[string]any{"period": periodArg(reports.PeriodBefore(p.period)), "driver": driver})},
		}
	case QuestionMissingData:
		return []plannedCall{{Tool: "get_coverage", Arguments: map[string]any{}}}
	case QuestionIncrease:
		return []plannedCall{
			{Tool: "compare_periods", Arguments: scoped(map[string]any{"period_a": periodArg(p.compare), "period_b": periodArg(p.period), "dimension": p.dimension, "top_n": 10})},
			{Tool: "get_top_contributors", Arguments: scoped(map[string]any{"period_a": periodArg(p.compare), "period_b": periodArg(p.period), "dimension": p.dimension, "limit": 5})},
			topFindings,
		}
	case QuestionPriority:
		return []plannedCall{{Tool: "get_summary", Arguments: scoped(map[string]any{"period": periodArg(p.period)})}, topFindings}
	case QuestionBreakdown:
		return []plannedCall{
			{Tool: "get_summary", Arguments: scoped(map[string]any{"period": periodArg(p.period)})},
			{Tool: "get_breakdown", Arguments: scoped(map[string]any{"period": periodArg(p.period), "dimension": p.dimension})},
		}
	case QuestionGeneral:
		return []plannedCall{
			{Tool: "get_summary", Arguments: scoped(map[string]any{"period": periodArg(p.period)})},
			{Tool: "get_breakdown", Arguments: scoped(map[string]any{"period": periodArg(p.period), "dimension": domain.DimensionService})},
			topFindings,
		}
	}
	return nil
}

// guidedResult is one tool call of the evidence bundle with its result or its error.
type guidedResult struct {
	Tool      string         `json:"tool"`
	Arguments map[string]any `json:"arguments"`
	Result    any            `json:"result,omitempty"`
	Error     string         `json:"error,omitempty"`
}

// runPlan runs the tool calls of a plan and returns the evidence bundle.
func runPlan(ctx context.Context, env *toolEnv, calls []plannedCall) ([]guidedResult, error) {
	out := make([]guidedResult, 0, len(calls))
	for _, c := range calls {
		t, _ := findTool(c.Tool)
		args, err := json.Marshal(c.Arguments)
		if err != nil {
			return nil, fmt.Errorf("write tool arguments: %w", err)
		}
		rows := env.ev.rows
		result, err := t.run(ctx, env, args)
		var te toolError
		switch {
		case errors.As(err, &te):
			out = append(out, guidedResult{Tool: c.Tool, Arguments: c.Arguments, Error: te.msg})
		case err != nil:
			return nil, err
		default:
			if env.ev.rows > rows {
				env.notePeriods(args)
			}
			out = append(out, guidedResult{Tool: c.Tool, Arguments: c.Arguments, Result: result})
		}
	}
	return out, nil
}

// serviceNames returns the services of the data, longest first, for the scope filters of a guided question.
func serviceNames(ctx context.Context, engine *analytics.Engine, cov analytics.Coverage) ([]string, error) {
	resp, err := engine.Breakdown(ctx, analytics.BreakdownRequest{
		QueryOptions: options(domain.Scope{}), Period: domain.Period{From: *cov.FirstDate, To: *cov.DataEndDate},
		Dimension: domain.DimensionService, TopN: 100,
	})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, g := range resp.Groups {
		for _, r := range g.Rows {
			if r.Key.Kind == analytics.KeyValue && !slices.Contains(out, r.Key.Value) {
				out = append(out, r.Key.Value)
			}
		}
	}
	slices.SortFunc(out, func(a, b string) int { return len(b) - len(a) })
	return out, nil
}
