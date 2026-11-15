package reports

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// view is a snapshot with all values as text, for the HTML and Markdown
// formats. Each string can hold text from billing data, so each format escapes all of them.
type view struct {
	Title    string
	Subtitle string
	Answers  []answerView
	// AnswerNotes say which period has days with no data or days that can still change.
	AnswerNotes []string
	Notes       []string
	Focus       focusView
	Facts       []fact
	Spend       []spendView
	Daily       []dailyView
	// DataEnd says where the data ends, when it ends inside the period. The daily tables stop there.
	DataEnd  string
	Changes  []changeView
	ChangeBy string
	// NoChanges says why the report has no top changes, when the comparison period has no data.
	NoChanges string
	// ChangeByLabel is the header of the first column of the top changes, for example "Service".
	ChangeByLabel string
	Findings      []findingView
	// NoFindings says why the report has no findings.
	NoFindings string
	Rules      []ruleView
	// ShowSavings is true from snapshot version 2 (milestone M5). An older report has no savings section.
	ShowSavings bool
	Savings     []savingsView
	// SavingsNote says that the estimates come from the latest analysis, or that the report has none.
	SavingsNote string
	Keys        []fact
	Method      []string
	// AINote is the note of a preview with AI explanations.
	AINote string
}

type fact struct{ Label, Value string }

// answerView is the answer of one currency and cost kind, worded like the Overview.
type answerView struct {
	Text string
	// AI is the AI paragraph of the currency, after its first answer.
	AI *AIParagraph
}

// focusView is "What to check next": the largest change and the top findings.
type focusView struct {
	Drivers []string
	// NoDriver says why there is no largest change.
	NoDriver string
	Findings []focusRow
	More     string
}

type focusRow struct {
	Rank                                     int
	Title, Impact, Share, Confidence, Status string
}

type spendView struct {
	Name  string
	Rows  []spendRow
	Note  string
	Parts string
}

type spendRow struct{ Label, Period, Compare, Change, Percent, Class string }

type dailyView struct {
	Name string
	// Extremes names the highest day, and the lowest day when a day has a negative cost.
	Extremes string
	// Grid is the round value of the top gridline, for example "300 USD". Empty when no day has a cost above zero.
	Grid           string
	Width          int
	Height         int
	ZeroY          string
	Bars           []bar
	First          string
	Last           string
	HasProvisional bool
	Rows           []fact
}

// bar is one rectangle of a chart, in SVG user units.
type bar struct {
	X, Y, W, H string
	// X2 is the right edge, for the dashed top edge of a provisional day.
	X2          string
	Class       string
	Title       string
	Provisional bool
}

type changeView struct {
	Name string
	// Steps are the rows of the waterfall chart, Rows the rows of the table.
	Steps  []step
	Rows   []changeRow
	Zoomed bool
	Note   string
	// TotalsNotes name the accounts whose changes show only their total (TotalsNote).
	TotalsNotes []string
}

// step is one row of the waterfall. X and W place the bar, and the connectors
// join the end of one bar to the start of the next bar. All are in percent of the row width.
type step struct {
	Label, Amount, Class string
	X, W                 string
	// In and Out are the positions of the connectors at the top and at the bottom of the row. Empty for none.
	In, Out string
}

type changeRow struct {
	Label, Before, After, Change, Class, Split string
}

type findingView struct {
	Rank        int
	Title       string
	Summary     string
	Meta        []fact
	Saw         string
	Method      string
	Why         string
	Evidence    []evidenceView
	Confidence  []string
	Risk        []string
	MissingData []string
	Investigate []string
	Change      []string
	Generic     bool
}

type evidenceView struct{ ID, Label, Value string }

type ruleView struct{ Name, Text string }

// noData is the value of a day with no data in any account.
const noData = "No data"

// focusCount is the number of findings in "What to check next".
const focusCount = 5

// The size of the daily chart in SVG user units. The chart scales to the
// width of the page with the same factor on both axes. Thus the hatch of
// estimated cost keeps its angle.
const (
	dailyWidth  = 720
	dailyHeight = 132
)

// viewOf makes the view of a snapshot. A preview has no export time, because the export did not happen yet.
func viewOf(s Snapshot, preview bool) view {
	v := view{
		Title: s.Title, Subtitle: compareText(s) + " " + coverageText(s),
		AnswerNotes: answerNotes(s), Notes: notesOf(s), Focus: focusOf(s), Facts: factsOf(s, preview), ChangeBy: string(s.ChangesBy),
		ChangeByLabel: sentence(string(s.ChangesBy)), Method: s.Method,
	}
	v.NoFindings = "No findings with the selected statuses."
	if n := s.FindingsOutside; n > 0 {
		v.NoFindings = "No findings in this period."
		its := "their days are"
		if n == 1 {
			its = "its days are"
		}
		v.Method = append(slices.Clip(v.Method), "The report does not include "+plural(n, "finding")+" with the selected statuses, because "+its+" outside the period.")
	}
	// The AI paragraph of a currency follows its first answer.
	placed := map[domain.Currency]bool{}
	for _, g := range s.Spend {
		a := answerOf(s, g, changesOf(s, g.CostGroup))
		if i := slices.IndexFunc(s.AI, func(p AIParagraph) bool { return p.Currency == g.Currency }); i >= 0 && !placed[g.Currency] {
			a.AI, placed[g.Currency] = &s.AI[i], true
		}
		v.Answers = append(v.Answers, a)
		v.Spend = append(v.Spend, spendViewOf(s, g))
	}
	if s.AIAtExport {
		v.AINote = aiPreviewNote
	}
	for _, g := range s.Daily {
		v.Daily = append(v.Daily, dailyViewOf(g, s.Coverage))
	}
	if end := s.Coverage.DataEndDate; end.Compare(s.Period.To) < 0 && end.Compare(s.Period.From) >= 0 {
		v.DataEnd = "Data ends " + dayText(end) + "."
	}
	// With no data in the comparison period, each value is new, so the top changes only repeat the spend.
	if s.Coverage.ComparePeriod.DaysWithData == 0 && len(s.Changes) > 0 {
		v.NoChanges = "No top changes: " + PeriodText(s.ComparePeriod) + " has no data to compare with."
	} else {
		for _, g := range s.Changes {
			v.Changes = append(v.Changes, changeViewOf(s, g))
		}
	}
	for _, f := range s.Findings {
		v.Findings = append(v.Findings, findingViewOf(s, f))
		if f.Key != "" {
			v.Keys = append(v.Keys, fact{strconv.Itoa(f.Rank) + ". " + f.Title, f.Key})
		}
	}
	if s.Version >= savingsVersion {
		v.ShowSavings = true
		v.Savings, v.SavingsNote = savingsSection(s)
	}
	for _, r := range s.RulesNotRun {
		text := strings.TrimSpace(r.Reason + " " + strings.Join(r.Notes, " "))
		if r.Status == domain.RuleEvaluated {
			text = "Ran, but did not examine some data. " + text
		}
		v.Rules = append(v.Rules, ruleView{Name: r.Name, Text: text})
	}
	return v
}

func factsOf(s Snapshot, preview bool) []fact {
	accounts := make([]string, len(s.Coverage.Accounts))
	for i, a := range s.Coverage.Accounts {
		accounts[i] = a.BillingAccountID + " (" + a.Provider + ")"
	}
	statuses := make([]string, len(s.Statuses))
	for i, st := range s.Statuses {
		statuses[i] = string(st)
	}
	out := []fact{
		{"Scope", "All accounts: " + strings.Join(accounts, ", ")},
		{"Measure", "Effective cost"},
		{"Reference date", dayText(s.ReferenceDate)},
		{"Findings", sentence(strings.Join(statuses, ", ")) + ": " + plural(len(s.Findings), "finding")},
	}
	if s.AnalysisRun != nil {
		out = append(out, fact{"Findings from", "Analysis run " + strconv.FormatInt(s.AnalysisRun.ID, 10) + " on " + instantText(s, s.AnalysisRun.FinishedAt)})
	}
	if !preview {
		out = append(out, fact{"Exported", instantText(s, s.CreatedAt)})
	}
	return out
}

func notesOf(s Snapshot) []string {
	var out []string
	if s.Redacted {
		out = append(out, "The report replaces account IDs, resource IDs, and resource names with stand-in names, such as account-1. One ID has the same stand-in name in each report.")
	}
	if len(s.Spend) > 1 {
		out = append(out, "The report shows each currency and cost kind separately. It does not convert currencies.")
	}
	if s.Coverage.EffectiveCostMissing {
		out = append(out, "Your data has no effective cost. Effective cost equals billed cost.")
	}
	if s.Coverage.PurchasesNotSpread {
		out = append(out, "The tool does not spread commitment purchases.")
	}
	if len(s.Coverage.TimeZones) > 1 {
		out = append(out, "Daily totals combine days from different time zones: "+strings.Join(s.Coverage.TimeZones, ", ")+".")
	}
	if s.AnalysisRun == nil {
		out = append(out, "No analysis run has examined the data yet, so the report has no findings.")
	}
	return out
}

// changesOf is the top changes of a currency and cost kind, or nil.
func changesOf(s Snapshot, g analytics.CostGroup) *analytics.ContributorsGroup {
	for i := range s.Changes {
		if s.Changes[i].CostGroup == g {
			return &s.Changes[i]
		}
	}
	return nil
}

// partial reports whether a period of the report has days with no data. Totals then do not compare.
func partial(s Snapshot) bool {
	a, b := s.Coverage.ComparePeriod, s.Coverage.Period
	return a.DaysWithData < a.DayCount || b.DaysWithData < b.DayCount
}

// changesPartial is partial for the periods of the changes, which can be the same days of both periods.
func changesPartial(s Snapshot) bool {
	if len(s.ChangesPeriods) != 2 {
		return partial(s)
	}
	a, b := s.ChangesPeriods[0], s.ChangesPeriods[1]
	return a.DaysWithData < a.DayCount || b.DaysWithData < b.DayCount
}

func focusOf(s Snapshot) focusView {
	var v focusView
	switch {
	case len(s.Changes) == 0:
	case s.Coverage.ComparePeriod.DaysWithData == 0 || s.Coverage.Period.DaysWithData == 0:
		v.NoDriver = "No largest change: " + noDataSubject(s) + " no data to compare."
	case changesPartial(s):
		v.NoDriver = "No largest change: " + partialSubject(s) + " days with no data, so the totals do not compare."
	}
	if !changesPartial(s) {
		for _, g := range s.Changes {
			label := "The largest change"
			if len(s.Changes) > 1 {
				label += " in " + groupText(g.CostGroup)
			}
			if d := driverText(s, g, label); d != "" {
				v.Drivers = append(v.Drivers, d)
			}
		}
		if len(v.Drivers) > 0 {
			v.Drivers = append(v.Drivers, totalsNotes(s)...)
		}
	}
	for _, f := range s.Findings[:min(len(s.Findings), focusCount)] {
		v.Findings = append(v.Findings, focusRow{
			Rank: f.Rank, Title: f.Title, Impact: impactText(f), Share: impactShare(s, f),
			Confidence: sentence(string(f.Confidence)), Status: statusWord(f),
		})
	}
	if n := len(s.Findings) - focusCount; n > 0 {
		v.More = plural(n, "more finding") + " in the Findings section."
	}
	return v
}

// driverText names the largest change of a currency, for example "The largest change: Vector DB is new and adds 100.80 USD."
func driverText(s Snapshot, g analytics.ContributorsGroup, label string) string {
	if len(g.Contributors) == 0 {
		return ""
	}
	c := g.Contributors[0]
	name, prev := KeyText(c.Dimension, c.Key), PeriodText(s.ComparePeriod)
	money := func(m domain.Money) string { return kindText(moneyText(m), g.CostKind) }
	// With the same days of both periods, the amounts are of those days, so the text names them.
	in := ""
	if len(s.ChangesPeriods) == 2 {
		prev, in = PeriodText(s.ChangesPeriods[0].Period), " in "+PeriodText(s.ChangesPeriods[1].Period)
	}
	switch c.Status {
	case analytics.ContributorNew:
		return label + ": " + name + " is new and adds " + money(c.B) + in + "."
	case analytics.ContributorRemoved:
		when := " now"
		if in != "" {
			when = in
		}
		return label + ": " + name + " has no cost" + when + ". It cost " + money(c.A) + " in " + prev + "."
	}
	return label + ": " + name + " costs " + money(abs(c.Change)) + " " + changeWords(c.Change) + in + " than in " + prev + "."
}

// impactShare is a monthly impact as a part of the total of a one-month period, for example "4.5 % of the September 2026 total".
func impactShare(s Snapshot, f Finding) string {
	if f.ImpactLabel == domain.ImpactOneTime || f.Savings != nil || !wholeMonth(s.Period) || partial(s) {
		return ""
	}
	for _, g := range s.Spend {
		if g.Currency == f.Impact.Currency && g.CostKind == domain.CostKindActual && sign(g.Net.Amount) > 0 {
			r := f.Impact.Amount.AbsValue().Quo(g.Net.Amount)
			return strings.TrimPrefix(percentText(&r), "+") + " of the " + PeriodText(s.Period) + " total"
		}
	}
	return ""
}

func spendViewOf(s Snapshot, g SpendGroup) spendView {
	c := g.Compare
	k := g.CostKind
	v := spendView{
		Name: groupText(g.CostGroup),
		Parts: "Gross cost " + kindText(moneyText(g.Gross), k) + ", credits " + kindText(moneyText(g.Credits), k) + ", refunds " +
			kindText(moneyText(g.Refunds), k) + ".",
	}
	a, b := s.Coverage.ComparePeriod, s.Coverage.Period
	if a.DaysWithData == 0 || b.DaysWithData == 0 {
		v.Rows = []spendRow{{"Net cost", dataText(b, kindText(moneyText(c.B), k)), dataText(a, kindText(moneyText(c.A), k)), "–", "", ""}}
		v.Note = noDataSubject(s) + " no data, so the report does not compare the totals."
		return v
	}
	if !partial(s) {
		v.Rows = []spendRow{
			{"Net cost", kindText(moneyText(c.B), k), kindText(moneyText(c.A), k), kindText(changeText(c.Change), k), relativeText(c.A, c.RelativeChange), changeClass(c.Change)},
			{"Daily average", kindText(moneyText(c.DailyAverageB), k), kindText(moneyText(c.DailyAverageA), k), kindText(changeText(c.DailyAverageChange), k), "", changeClass(c.DailyAverageChange)},
		}
		return v
	}
	v.Rows = []spendRow{{"Net cost", kindText(moneyText(c.B), k), kindText(moneyText(c.A), k), "–", "", ""}}
	if d := g.DataDayAverages; d != nil {
		v.Rows = append(v.Rows, spendRow{
			"Each day with data", kindText(moneyText(d.B), k), kindText(moneyText(d.A), k), kindText(changeText(d.Change), k),
			relativeText(d.A, d.RelativeChange), changeClass(d.Change),
		})
	}
	v.Note = partialSubject(s) + " days with no data, so the totals do not compare."
	if g.DataDayAverages != nil {
		v.Note += " The table compares the cost of each day with data."
	}
	return v
}

// dataText is an amount of a period, or "No data" when the period has no day with data.
func dataText(p analytics.PeriodStatus, amount string) string {
	if p.DaysWithData == 0 {
		return noData
	}
	return amount
}

func changeClass(m domain.Money) string {
	switch sign(m.Rounded()) {
	case 1:
		return "up"
	case -1:
		return "down"
	}
	return ""
}

func toFloat(d domain.Decimal) float64 {
	f, _ := d.Float64()
	return f
}

func num(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }

// niceSteps are the round values of the top gridline, as in the charts of the UI.
var niceSteps = []float64{1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10}

// niceCeil is the smallest round value at or above a positive value, for example 300 for 293.09.
func niceCeil(v float64) float64 {
	power := math.Pow(10, math.Floor(math.Log10(v)))
	for _, s := range niceSteps {
		if s*power >= v*(1-1e-9) {
			return s * power
		}
	}
	return 10 * power
}

// dailyViewOf makes the daily chart and its table. A day with no data has no bar, so it does not look like a day with no cost.
func dailyViewOf(g analytics.TrendGroup, cov Coverage) dailyView {
	v := dailyView{Name: groupText(g.CostGroup), Width: dailyWidth, Height: dailyHeight}
	if len(g.Series) == 0 || len(g.Series[0].Points) == 0 {
		return v
	}
	points := g.Series[0].Points
	v.First, v.Last = dayText(points[0].Start), dayText(points[len(points)-1].Start)
	var withData []analytics.TrendPoint
	for _, p := range points {
		if hasData(cov, p.Start) {
			withData = append(withData, p)
		}
	}
	if len(withData) == 0 {
		v.Extremes = "No data in this period."
		for _, p := range points {
			if p.Start.Compare(cov.DataEndDate) <= 0 {
				v.Rows = append(v.Rows, fact{dayText(p.Start), noData})
			}
		}
		return v
	}
	lo, hi := 0.0, 0.0
	high, low := withData[0].Amount, withData[0].Amount
	for _, p := range withData {
		f := toFloat(p.Amount.Amount)
		lo, hi = min(lo, f), max(hi, f)
		if p.Amount.Amount.CmpTo(high.Amount) > 0 {
			high = p.Amount
		}
		if p.Amount.Amount.CmpTo(low.Amount) < 0 {
			low = p.Amount
		}
	}
	if hi > 0 {
		hi = niceCeil(hi)
		grid, _ := domain.ParseMoney(strconv.FormatFloat(hi, 'f', -1, 64), string(g.Currency))
		v.Grid = domain.Grouped(savings.Plain(grid.Amount), minus) + nbsp + string(g.Currency)
	}
	if hi == lo {
		hi = lo + 1
	}
	y := func(f float64) float64 { return (hi - f) / (hi - lo) * dailyHeight }
	band := float64(dailyWidth) / float64(len(points))
	for i, p := range points {
		if !hasData(cov, p.Start) {
			// The days after the data end date are still to come, so the table omits them. The section says where the data ends.
			if p.Start.Compare(cov.DataEndDate) <= 0 {
				v.Rows = append(v.Rows, fact{dayText(p.Start), noData})
			}
			continue
		}
		f := toFloat(p.Amount.Amount)
		top, bottom := y(max(f, 0)), y(min(f, 0))
		amount := kindText(moneyText(p.Amount), g.CostKind)
		if p.Provisional {
			amount += " provisional"
			v.HasProvisional = true
		}
		v.Bars = append(v.Bars, bar{
			X: num(float64(i)*band + band*0.15), X2: num(float64(i)*band + band*0.85), Y: num(top), W: num(band * 0.7), H: num(max(bottom-top, 0.5)),
			Class: "bar-" + string(g.CostKind), Title: dayText(p.Start) + ": " + amount, Provisional: p.Provisional,
		})
		v.Rows = append(v.Rows, fact{dayText(p.Start), amount})
	}
	// The line stays inside the chart when zero is its lowest value.
	v.ZeroY = num(min(y(0), dailyHeight-0.5))
	// An estimated amount ends with "est.", which also ends the sentence.
	v.Extremes = strings.TrimSuffix("Highest day: "+kindText(moneyText(high), g.CostKind), ".") + "."
	if sign(low.Amount) < 0 {
		v.Extremes += " Lowest day: " + kindText(moneyText(low), g.CostKind) + ", below the zero line."
	}
	if len(withData) < len(points) {
		v.Extremes += " Days with no data have no bar."
	}
	return v
}

// zoomBelow is the limit of the waterfall zoom, as on the Overview. When all
// running totals are positive and differ by less than half of the largest, the
// scale starts near the lowest one. Thus the changes do not become slivers.
const zoomBelow = 0.5

// changeViewOf makes the waterfall from the total of the comparison period to the
// total of the period. It also makes its table: each top change, the rest, and the two totals.
func changeViewOf(s Snapshot, g analytics.ContributorsGroup) changeView {
	prev, cur := PeriodText(s.ComparePeriod), PeriodText(s.Period)
	v := changeView{Name: groupText(g.CostGroup), TotalsNotes: totalsNotes(s)}
	// Each amount of an estimated or allocated group has its mark (section 13.3.2).
	money := func(m domain.Money) string { return kindText(moneyText(m), g.CostKind) }
	changed := func(m domain.Money) string { return kindText(changeText(m), g.CostKind) }
	if len(s.ChangesPeriods) == 2 {
		prev, cur = PeriodText(s.ChangesPeriods[0].Period), PeriodText(s.ChangesPeriods[1].Period)
		v.Note = SameDaysNote(s.ComparePeriod, s.Period, s.ChangesPeriods[1].DayCount)
	}
	type span struct{ from, to float64 }
	var spans []span
	a, b := toFloat(g.TotalA.Amount), toFloat(g.TotalB.Amount)
	v.Steps = append(v.Steps, step{Label: prev, Amount: money(g.TotalA), Class: "total"})
	v.Rows = append(v.Rows, changeRow{Label: prev, Before: money(g.TotalA)})
	spans = append(spans, span{0, a})
	run := a
	add := func(label string, change domain.Money, row changeRow) {
		v.Steps = append(v.Steps, step{Label: label, Amount: changed(change), Class: changeClass(change)})
		row.Label, row.Change, row.Class = label, changed(change), changeClass(change)
		v.Rows = append(v.Rows, row)
		next := run + toFloat(change.Amount)
		spans = append(spans, span{run, next})
		run = next
	}
	for _, c := range g.Contributors {
		add(contributorLabel(c), c.Change, changeRow{Before: money(c.A), After: money(c.B), Split: splitText(c.Split)})
	}
	if g.Rest != nil && g.Rest.Count > 0 {
		add(restLabel(s.ChangesBy, g.Rest.Count), g.Rest.Change, changeRow{})
	}
	v.Steps = append(v.Steps, step{Label: cur, Amount: money(g.TotalB), Class: "total"})
	v.Rows = append(v.Rows, changeRow{Label: cur, After: money(g.TotalB), Change: changed(g.Change), Class: changeClass(g.Change)})
	spans = append(spans, span{0, b})

	levels := []float64{a, b}
	for _, sp := range spans[1 : len(spans)-1] {
		levels = append(levels, sp.from, sp.to)
	}
	lo, hi := slices.Min(levels), slices.Max(levels)
	var dmin, dmax float64
	if v.Zoomed = lo > 0 && hi-lo < zoomBelow*hi; v.Zoomed {
		pad := max(hi-lo, hi*0.02)
		dmin, dmax = max(0, lo-pad*0.75), hi+pad*0.1
	} else {
		dmin, dmax = min(0, lo), max(0, hi)
		if dmax == dmin {
			dmax = dmin + 1
		}
	}
	at := func(f float64) float64 { return min(max((f-dmin)/(dmax-dmin)*100, 0), 100) }
	for i, sp := range spans {
		left, right := at(min(sp.from, sp.to)), at(max(sp.from, sp.to))
		v.Steps[i].X, v.Steps[i].W = num(left), num(max(right-left, 0.4))
		if v.Steps[i].Class == "" {
			v.Steps[i].Class = "flat"
		}
		if i > 0 {
			v.Steps[i].In = num(at(spans[i-1].to))
		}
		if i < len(spans)-1 {
			v.Steps[i].Out = num(at(sp.to))
		}
	}
	if changesPartial(s) {
		// The totals do not compare, so a lower total is not a saving: the changes have no up or down color.
		v.Note = partialNotes(s)
		for i := range v.Steps {
			if v.Steps[i].Class != "total" {
				v.Steps[i].Class = "flat"
			}
		}
		for i := range v.Rows {
			v.Rows[i].Class = ""
		}
	}
	return v
}

// totalsNotes are the notes of the accounts whose changes show only their total (TotalsNote).
func totalsNotes(s Snapshot) []string {
	prev, cur := PeriodText(s.ComparePeriod), PeriodText(s.Period)
	if len(s.ChangesPeriods) == 2 {
		prev, cur = PeriodText(s.ChangesPeriods[0].Period), PeriodText(s.ChangesPeriods[1].Period)
	}
	out := make([]string, len(s.ChangesTotals))
	for i, a := range s.ChangesTotals {
		out[i] = TotalsNote(a, prev, cur)
	}
	return out
}

func findingViewOf(s Snapshot, f Finding) findingView {
	days := eventText(f)
	dayLabel := "Days"
	if f.EventStart == nil {
		dayLabel = "First found"
	}
	meta := []fact{{"Where", scopeText(f.Scope)}, {dayLabel, days}, {"Rule", f.RuleName}}
	if r := reviewText(f); r != "" {
		meta = append(meta, fact{"Review", r})
	}
	out := findingView{
		Rank: f.Rank, Title: f.Title, Meta: meta,
		Summary: strings.Join([]string{statusWord(f), impactText(f), sentence(string(f.Confidence)) + " confidence", sentence(string(f.Risk)) + " risk"}, " · "),
		Saw:     f.Observation.Summary, Method: f.Observation.Method, Why: f.WhyItMatters,
		Confidence: f.ConfidenceReasons, Risk: f.RiskReasons, MissingData: f.MissingData,
		Investigate: f.NextSteps.Investigate, Change: f.NextSteps.Change, Generic: f.NextSteps.Generic,
	}
	for _, e := range f.Evidence {
		out.Evidence = append(out.Evidence, evidenceView{ID: e.ID, Label: e.Label, Value: evidenceText(e)})
	}
	return out
}

// evidenceText is the value of an evidence item, with the earlier value before it, for example "10.85 USD → 88.13 USD".
func evidenceText(e domain.EvidenceItem) string {
	if e.Previous == nil {
		return valueText(e.Value)
	}
	return valueText(*e.Previous) + " → " + valueText(e.Value)
}
