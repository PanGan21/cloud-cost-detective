package reports

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// The texts of this file follow the number rules of the app (section 10.3):
//   - amounts in the minor units of their currency with the round-half-even method
//   - a comma between groups of thousands
//   - the currency code after the number
//   - the true minus sign
//   - percentages with 1 decimal place

const minus = "−"

// nbsp keeps a number and its unit on one line.
const nbsp = "\u00a0"

// FileName is the default file name of a report, for example "report-2026-09.html",
// or "report-2026-09-ids-hidden.html" for a redacted report.
func FileName(p domain.Period, f domain.ReportFormat, redacted bool) string {
	stem := p.From.String() + "-to-" + p.To.String()
	if wholeMonth(p) {
		stem = p.From.String()[:7]
	}
	if redacted {
		stem += "-ids-hidden"
	}
	return "report-" + stem + "." + string(f)
}

// Title is the title of a report, for example "Cost report, September 2026".
func Title(p domain.Period) string { return "Cost report, " + PeriodText(p) }

// PeriodText is "September 2026" for a whole month, else for example "Sep 1 to Sep 15, 2026".
func PeriodText(p domain.Period) string {
	from, to := p.From.Time(), p.To.Time()
	switch {
	case wholeMonth(p):
		return from.Format("January 2006")
	case p.Days() == 1:
		return from.Format("Jan 2, 2006")
	case from.Year() == to.Year():
		return from.Format("Jan 2") + " to " + to.Format("Jan 2, 2006")
	}
	return from.Format("Jan 2, 2006") + " to " + to.Format("Jan 2, 2006")
}

func dayText(d domain.Date) string { return d.Time().Format("Jan 2, 2006") }

// spanText names days inside a named period, with no year, for example "Oct 1 to 10" or "Sep 28 to Oct 3".
func spanText(p domain.Period) string {
	from, to := p.From.Time(), p.To.Time()
	switch {
	case p.Days() == 1:
		return from.Format("Jan 2")
	case from.Year() == to.Year() && from.Month() == to.Month():
		return from.Format("Jan 2") + " to " + to.Format("2")
	}
	return from.Format("Jan 2") + " to " + to.Format("Jan 2")
}

// instantText shows a time in the reporting time zone of the report, for example "Oct 18, 2026, 13:22 Europe/Berlin".
func instantText(s Snapshot, t time.Time) string {
	name := s.TimeZone
	if name == "" {
		name = "UTC"
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		loc, name = time.UTC, "UTC"
	}
	return t.In(loc).Format("Jan 2, 2006, 15:04") + " " + name
}

// moneyText shows an amount, for example "4,812.40 USD" or "−25.00 USD".
func moneyText(m domain.Money) string {
	return domain.Grouped(m.Rounded().String(), minus) + nbsp + string(m.Currency)
}

func abs(m domain.Money) domain.Money {
	return domain.Money{Amount: m.Amount.AbsValue(), Currency: m.Currency}
}

// changeText shows a change with its sign, for example "+412.20 USD".
func changeText(m domain.Money) string {
	if sign(m.Rounded()) > 0 {
		return "+" + moneyText(m)
	}
	return moneyText(m)
}

// kindText marks an amount with its cost kind (section 13.3.2): "≈ 310.00 USD est." or "1,200.00 USD alloc.".
func kindText(text string, k domain.CostKind) string {
	switch k {
	case domain.CostKindEstimated:
		return "≈ " + text + " est."
	case domain.CostKindAllocated:
		return text + " alloc."
	}
	return text
}

// percentText shows a ratio as a percent with 1 decimal place and its sign, for example "+27.0 %".
func percentText(r *domain.Decimal) string {
	if r == nil {
		return "–"
	}
	p := r.Mul(domain.DecimalOf(100)).Round(1)
	text := domain.Grouped(p.String(), minus) + nbsp + "%"
	if sign(p) > 0 {
		return "+" + text
	}
	return text
}

// changeWords is "more" for an increase and "less" for a decrease, so that color never carries meaning alone.
func changeWords(m domain.Money) string {
	switch sign(m.Rounded()) {
	case 1:
		return "more"
	case -1:
		return "less"
	}
	return "no change"
}

// valueText shows an observed value of a finding.
func valueText(v domain.ObservedValue) string {
	switch {
	case v.Money != nil:
		return withUnit(moneyText(*v.Money), v.Unit)
	case v.Number != nil:
		return withUnit(numberText(*v.Number, v.Unit), v.Unit)
	case len(v.Tags) > 0:
		return domain.TagsText(v.Tags)
	}
	return v.Text
}

func withUnit(text, unit string) string {
	if unit == "" {
		return text
	}
	return text + nbsp + unit
}

var rateUnit = regexp.MustCompile(`^([A-Z]{3}) per `)

// numberText shows a number that is not money as the app does. A cost for
// each unit has 4 decimal places, or the minor units of its currency if more.
// Other numbers have up to 4 decimal places.
func numberText(d domain.Decimal, unit string) string {
	if m := rateUnit.FindStringSubmatch(unit); m != nil {
		return domain.Grouped(d.Round(max(4, domain.Currency(m[1]).MinorUnits())).String(), minus)
	}
	return domain.Grouped(savings.Plain(d.Round(4)), minus)
}

var impactWords = map[domain.ImpactLabel]string{
	domain.ImpactIfItContinues:  "a month if it continues",
	domain.ImpactOneTime:        "one-time",
	domain.ImpactAddedEachMonth: "more each month than 6 weeks ago",
	domain.ImpactEachMonth:      "each month",
}

// impactText is the impact of an anomaly finding, for example "+190.00 USD, a month if it continues", or
// the savings range of an optimization finding.
func impactText(f Finding) string {
	if f.Savings != nil {
		return rangeText(f.Savings)
	}
	return changeText(f.Impact) + ", " + impactWords[f.ImpactLabel]
}

// statusWord is the review status, or for an open finding that the latest
// run no longer detects, why it ended, as on the Findings screen.
func statusWord(f Finding) string {
	if f.Status != domain.ReviewOpen || f.DetectionState != domain.DetectionNoLongerDetected {
		return sentence(string(f.Status))
	}
	if f.EndedByLimits {
		return "Ended: no longer passes the limits you set"
	}
	if f.NoLongerDetectedAt != nil {
		return "Not detected since " + f.NoLongerDetectedAt.Format("Jan 2, 2006")
	}
	return "Ended"
}

var reasonWords = map[domain.DismissReason]string{
	domain.DismissExpected: "expected cost", domain.DismissNotRelevant: "not relevant", domain.DismissFalsePositive: "wrong finding",
}

// reviewText is the latest review action, for example "Dismissed, expected cost". Empty for an open finding.
func reviewText(f Finding) string {
	r := f.Review
	if r == nil || f.Status == domain.ReviewOpen {
		return ""
	}
	text := map[domain.ReviewAction]string{
		domain.ActionAcknowledge: "Acknowledged", domain.ActionDismiss: "Dismissed", domain.ActionResolve: "Resolved",
	}[r.Action] + " on " + r.At.Format("Jan 2, 2006")
	switch {
	case r.Reason == domain.DismissOther && r.Note != "":
		text += ", " + r.Note
	case reasonWords[r.Reason] != "":
		text += ", " + reasonWords[r.Reason]
	}
	return text
}

// eventText is the days of an event, or the date when an analysis first found a continuous condition.
func eventText(f Finding) string {
	switch {
	case f.EventStart != nil && f.EventEnd != nil:
		return PeriodText(domain.Period{From: *f.EventStart, To: *f.EventEnd})
	case f.EventStart != nil:
		return "From " + dayText(*f.EventStart)
	}
	return "By the analysis on " + f.FirstSeenAt.Format("Jan 2, 2006")
}

var scopeWords = map[domain.Dimension]string{
	domain.DimensionBillingAccount: "Account ", domain.DimensionSubAccount: "Sub-account ", domain.DimensionResource: "Resource ",
	domain.DimensionRegion: "Region ", domain.DimensionSKU: "SKU ",
}

// scopeText shows a finding scope in plain words, for example "Account prod-main · Data Transfer".
// It omits the cloud provider, because the account names it.
func scopeText(s domain.Scope) string {
	parts := make([]string, 0, len(s.Filters))
	for _, f := range s.Filters {
		if f.Dimension == domain.DimensionProvider {
			continue
		}
		values := strings.Join(f.Values, ", ")
		if f.Missing {
			values = strings.TrimPrefix(values+", "+MissingText(f.Dimension), ", ")
		}
		if f.Exclude {
			values = "not " + values
		}
		prefix := scopeWords[f.Dimension]
		if named(values, prefix) {
			prefix = ""
		}
		if key, ok := f.Dimension.TagKey(); ok {
			prefix = "Tag " + key + ": "
		}
		parts = append(parts, prefix+values)
	}
	return strings.Join(parts, " · ")
}

// named reports whether values already start with the word of their label,
// for example the stand-in name "account-2" after "Account ". Then the text does not repeat the label.
func named(values, prefix string) bool {
	word := strings.ToLower(strings.TrimSpace(prefix))
	return word != "" && strings.HasPrefix(values, word+"-")
}

var missingWords = map[domain.Dimension]string{
	domain.DimensionProvider: "(no cloud provider)", domain.DimensionBillingAccount: "(no account)", domain.DimensionSubAccount: "(no sub-account)",
	domain.DimensionServiceCategory: "(no service category)", domain.DimensionService: "(no service)", domain.DimensionResource: "(no resource ID)",
	domain.DimensionRegion: "(no region)", domain.DimensionSKU: "(no SKU)",
}

// MissingText names the missing value of a dimension with the words of the UI, for example "(no tag)" or "(no resource ID)".
func MissingText(d domain.Dimension) string {
	if _, ok := d.TagKey(); ok {
		return "(no tag)"
	}
	if w, ok := missingWords[d]; ok {
		return w
	}
	return "(no value)"
}

// KeyText names a value of a dimension, with the words of the UI for a missing value.
func KeyText(d domain.Dimension, k analytics.DimensionKey) string {
	if k.Kind == analytics.KeyMissing {
		return MissingText(d)
	}
	return k.Text()
}

// contributorLabel names a top change as on the Overview, for example "New: Vector DB".
func contributorLabel(c analytics.Contributor) string {
	switch c.Status {
	case analytics.ContributorNew:
		return "New: " + KeyText(c.Dimension, c.Key)
	case analytics.ContributorRemoved:
		return "Removed: " + KeyText(c.Dimension, c.Key)
	}
	return KeyText(c.Dimension, c.Key)
}

var restWords = map[domain.Dimension][2]string{
	domain.DimensionService: {"service", "services"}, domain.DimensionResource: {"resource", "resources"},
	domain.DimensionBillingAccount: {"account", "accounts"},
}

// restLabel names the other changes, for example "9 other services".
func restLabel(d domain.Dimension, n int) string {
	words, ok := restWords[d]
	if !ok {
		words = [2]string{"value", "values"}
	}
	if n == 1 {
		return "1 other " + words[0]
	}
	return strconv.Itoa(n) + " other " + words[1]
}

// splitText is the price and volume split of a change, or why it is not available.
// The sum of the parts that it names is equal to the change.
func splitText(s analytics.PriceVolumeSplit) string {
	if !s.Available {
		if s.Reason == analytics.SplitUnitMismatch {
			return "Not available: a SKU has different units in the two periods."
		}
		return "Not available: " + WithoutQuantityReason(s.Reason) + "."
	}
	parts := []string{"Usage " + changeText(*s.Volume), "price " + changeText(*s.Price)}
	if s.NewOrRemoved != nil && !s.NewOrRemoved.Amount.IsZero() {
		parts = append(parts, "new or removed items "+changeText(*s.NewOrRemoved))
	}
	if s.WithoutQuantity != nil && !s.WithoutQuantity.Amount.IsZero() {
		parts = append(parts, "without usage quantity "+changeText(*s.WithoutQuantity)+" ("+WithoutQuantityReason(s.WithoutQuantityReason)+")")
	}
	return strings.Join(parts, ", ")
}

// WithoutQuantityReason says why some charges have no usage and price split, in the words of the UI.
func WithoutQuantityReason(r analytics.SplitUnavailableReason) string {
	switch r {
	case analytics.SplitCredits:
		return "credits have no usage quantity"
	case analytics.SplitTotals:
		return "a period has only the totals of a quick start"
	}
	return "no usage quantity in the file"
}

// TotalsNote says which period of an account has only the totals of a quick start, for example "September 2026 has
// totals only, from AWS cost totals. The changes show only the total of account 111122223333." The names of the
// totals and of line items can differ, so the changes do not compare them (section 5.4.2, "Origin kind").
func TotalsNote(a analytics.TotalsAccount, periodA, periodB string) string {
	var periods []string
	if a.TotalsA {
		periods = append(periods, periodA)
	}
	if a.TotalsB {
		periods = append(periods, periodB)
	}
	verb := " has"
	if len(periods) > 1 {
		verb = " have"
	}
	from := ""
	if a.Connection != "" {
		from = ", from " + a.Connection
	}
	return strings.Join(periods, " and ") + verb + " totals only" + from + ". The changes show only the total of account " +
		a.BillingAccountID + "."
}

// groupText names a currency and cost kind group, for example "USD" or "USD, estimated".
func groupText(g analytics.CostGroup) string {
	if g.CostKind == domain.CostKindActual {
		return string(g.Currency)
	}
	return string(g.Currency) + ", " + string(g.CostKind)
}

// dataSpan is the days from the first day with data to the data end date of the workspace.
func dataSpan(c Coverage) domain.Period { return domain.Period{From: c.FirstDate, To: c.DataEndDate} }

// hasData reports whether a day has data in any account.
func hasData(c Coverage, d domain.Date) bool {
	return d.Compare(c.FirstDate) >= 0 && d.Compare(c.DataEndDate) <= 0 &&
		!slices.ContainsFunc(c.MissingDays, func(m domain.Date) bool { return m.Compare(d) == 0 })
}

// coveredDays is p from its first to its last day with data. It is false when p has no day with data.
func coveredDays(c Coverage, p domain.Period) (domain.Period, bool) {
	from, to := p.From, p.To
	if from.Compare(c.FirstDate) < 0 {
		from = c.FirstDate
	}
	if to.Compare(c.DataEndDate) > 0 {
		to = c.DataEndDate
	}
	for from.Compare(to) <= 0 && !hasData(c, from) {
		from = from.AddDays(1)
	}
	for to.Compare(from) >= 0 && !hasData(c, to) {
		to = to.AddDays(-1)
	}
	return domain.Period{From: from, To: to}, from.Compare(to) <= 0
}

// coverageText is one line about the data of the period, for example "Data: September 2026, 2 accounts."
// or "Data: Oct 1 to Oct 10, 2026, 2 accounts.". The answer notes tell about days with no data and days that can still change.
func coverageText(s Snapshot) string {
	days, ok := coveredDays(s.Coverage, s.Period)
	if !ok {
		return "No data in " + PeriodText(s.Period) + "."
	}
	return "Data: " + PeriodText(days) + ", " + plural(len(s.Coverage.Accounts), "account") + "."
}

// compareText names the comparison period, and says so when it has no data.
func compareText(s Snapshot) string {
	text := "Compared with " + PeriodText(s.ComparePeriod)
	if s.Coverage.ComparePeriod.DaysWithData == 0 {
		text += ", which has no data"
	}
	return text + "."
}

// spentText names the period of an answer, with the days with data when they are not the whole period,
// for example "October 2026 so far (Oct 1 to 10)".
func spentText(s Snapshot) string {
	text := PeriodText(s.Period)
	days, ok := coveredDays(s.Coverage, s.Period)
	if !ok || days.Equal(s.Period) {
		return text
	}
	if days.To.Compare(s.Coverage.DataEndDate) == 0 && days.To.Compare(s.Period.To) < 0 {
		text += " so far"
	}
	return text + " (" + spanText(days) + ")"
}

// noDataSubject names the periods with no day with data, with the verb, for example "May 2026 has".
func noDataSubject(s Snapshot) string {
	a, b := s.Coverage.ComparePeriod.DaysWithData == 0, s.Coverage.Period.DaysWithData == 0
	switch {
	case a && b:
		return PeriodText(s.ComparePeriod) + " and " + PeriodText(s.Period) + " have"
	case a:
		return PeriodText(s.ComparePeriod) + " has"
	}
	return PeriodText(s.Period) + " has"
}

// partialSubject names the periods that have days with no data, with the verb, for example "October 2026 has".
func partialSubject(s Snapshot) string {
	var names []string
	for _, p := range []struct {
		period domain.Period
		status analytics.PeriodStatus
	}{{s.ComparePeriod, s.Coverage.ComparePeriod}, {s.Period, s.Coverage.Period}} {
		if p.status.DaysWithData < p.status.DayCount {
			names = append(names, PeriodText(p.period))
		}
	}
	if len(names) == 1 {
		return names[0] + " has"
	}
	return strings.Join(names, " and ") + " have"
}

// sameLimit is the relative change below which the answer says "about the same", as on the Overview.
var sameLimit = domain.MustDecimal("0.02")

// explainingChanges is the most changes that the answer names in its share sentence, as on the Overview.
const explainingChanges = 3

// answerOf is the answer for one currency and cost kind, with the rules and
// the words of the Overview. A period with missing days compares only the cost
// of each day with data. changes are the top changes of the group, or nil.
func answerOf(s Snapshot, g SpendGroup, changes *analytics.ContributorsGroup) answerView {
	a, b := s.Coverage.ComparePeriod, s.Coverage.Period
	prev := PeriodText(s.ComparePeriod)
	text := "You spent " + kindText(moneyText(g.Net), g.CostKind) + " in " + spentText(s) + "."
	// Allocated cost is a share of the actual cost, so the answer does not call it spending (section 5.7).
	if g.CostKind == domain.CostKindAllocated {
		text = "Allocated cost in " + spentText(s) + ": " + kindText(moneyText(g.Net), g.CostKind)
	}
	direction, same, sentence := sign(g.Compare.Change.Amount), false, ""
	switch {
	case a.DaysWithData == 0:
		sentence = "There is no data for " + prev + ". Import it to compare."
	case b.DaysWithData == 0:
		sentence = "There is no data for " + PeriodText(s.Period) + ". Import it to compare."
	case partial(s):
		if d := g.DataDayAverages; d != nil {
			direction, same = sign(d.Change.Amount), aboutSame(d.RelativeChange)
			sentence = dataDaysComparison(d, g.CostKind, prev)
		}
	default:
		same, sentence = totalComparison(g.Compare, g.CostKind, prev, a.DayCount != b.DayCount)
	}
	if sentence != "" {
		text += " " + sentence
	}
	// The top changes explain the change of the totals, so they say nothing when the totals do not compare.
	if !partial(s) && !same && direction != 0 && changes != nil {
		if e := explanation(*changes, direction); e != "" {
			text += " " + e
		}
	}
	if g.CostKind == domain.CostKindAllocated {
		text += " " + allocatedNote
	}
	return answerView{Text: text}
}

// allocatedNote says that allocated cost is no more spending.
const allocatedNote = "Allocated cost is a share of the actual cost, not more spending."

func aboutSame(ratio *domain.Decimal) bool {
	return ratio != nil && ratio.AbsValue().CmpTo(sameLimit) < 0
}

// moreOrLess is "more" for a positive direction and "less" for the others.
func moreOrLess(direction int) string {
	if direction > 0 {
		return "more"
	}
	return "less"
}

// inBrackets is " (+2.6 %)", or "" for no text.
func inBrackets(text string) string {
	if text == "" {
		return ""
	}
	return " (" + text + ")"
}

// dataDaysComparison compares the averages of the days with data, for example
// "On the days with data, that is 12.00 USD more each day than September 2026 (+8.1 %)."
func dataDaysComparison(d *analytics.DataDayAverages, k domain.CostKind, prev string) string {
	direction := sign(d.Change.Amount)
	switch {
	case d.RelativeChange == nil:
		if direction == 0 {
			return ""
		}
		return "There was no cost in " + prev + "."
	case aboutSame(d.RelativeChange):
		return "On the days with data, that is about the same each day as " + prev + "."
	}
	return "On the days with data, that is " + kindText(moneyText(abs(d.Change)), k) + " " + moreOrLess(direction) +
		" each day than " + prev + inBrackets(relativeText(d.A, d.RelativeChange)) + "."
}

// totalComparison compares the totals. With different day counts, the total and the
// daily average can change in different directions, so the sentence tells both.
// It also tells whether the totals are about the same.
func totalComparison(c analytics.CompareValues, k domain.CostKind, prev string, showDaily bool) (bool, string) {
	direction, dailyDirection := sign(c.Change.Amount), sign(c.DailyAverageChange.Amount)
	same := aboutSame(c.RelativeChange)
	dailySame := !showDaily || aboutSame(c.DailyAverageRelativeChange)
	daily := kindText(moneyText(abs(c.DailyAverageChange)), k)
	switch {
	case c.RelativeChange == nil:
		if direction == 0 {
			return false, ""
		}
		return false, "There was no cost in " + prev + "."
	case same && dailySame:
		return true, "That is about the same as " + prev + "."
	case same:
		return true, "That is about the same as " + prev + " in total, but " + daily + " " + moreOrLess(dailyDirection) + " each day" +
			inBrackets(relativeText(c.DailyAverageA, c.DailyAverageRelativeChange)) + "."
	}
	text := "That is " + kindText(moneyText(abs(c.Change)), k) + " " + moreOrLess(direction) + " than " + prev + inBrackets(relativeText(c.A, c.RelativeChange))
	switch {
	case !showDaily:
	case dailySame:
		text += ", but about the same each day"
	case dailyDirection == 0:
	case dailyDirection == direction:
		text += ", or " + daily + " " + moreOrLess(dailyDirection) + " each day"
	default:
		text += ", but " + daily + " " + moreOrLess(dailyDirection) + " each day"
	}
	return false, text + "."
}

var changeCountWords = [...]string{"", "One change explains", "Two changes explain", "Three changes explain"}

// explanation is the share of the change that the largest changes in its direction explain,
// for example "Three changes explain 94.7 % of the decrease.". It is "" when no change has a share.
func explanation(g analytics.ContributorsGroup, direction int) string {
	explained, n := domain.DecimalOf(0), 0
	for _, c := range g.Contributors {
		if n == explainingChanges {
			break
		}
		if c.ShareOfChange == nil || sign(c.Change.Amount) != direction {
			continue
		}
		explained, n = explained.Add(*c.ShareOfChange), n+1
	}
	if n == 0 {
		return ""
	}
	what := " of the increase."
	if direction < 0 {
		what = " of the decrease."
	}
	if explained.CmpTo(domain.DecimalOf(1)) >= 0 {
		return changeCountWords[n] + " all" + what
	}
	return changeCountWords[n] + " " + strings.TrimPrefix(percentText(&explained), "+") + what
}

// answerNotes says which period has days with no data or days that can still change. The notes are the same for each currency.
func answerNotes(s Snapshot) []string {
	var out []string
	b := s.Coverage.Period
	if b.DaysWithData > 0 && b.DaysWithData < b.DayCount {
		word := "period"
		if wholeMonth(s.Period) {
			word = "month"
		}
		out = append(out, "This "+word+" is not complete. It has "+strconv.Itoa(b.DaysWithData)+" of "+strconv.Itoa(b.DayCount)+" days.")
	}
	// A partial period compares daily averages, and they do not include the provisional days, as on the Overview.
	averages := "."
	if partial(s) {
		averages = ". The daily averages do not include them."
	}
	if b.ProvisionalDays == 1 {
		out = append(out, "The last day can still change"+strings.Replace(averages, "them", "it", 1))
	} else if b.ProvisionalDays > 1 {
		out = append(out, "The last "+strconv.Itoa(b.ProvisionalDays)+" days can still change"+averages)
	}
	if a := s.Coverage.ComparePeriod; a.DaysWithData > 0 && a.DaysWithData < a.DayCount {
		out = append(out, PeriodText(s.ComparePeriod)+" has data on "+strconv.Itoa(a.DaysWithData)+" of "+strconv.Itoa(a.DayCount)+" days.")
	}
	return out
}

// SameDaysNote says that the changes compare the first days of a period that
// is not complete with the same days of the earlier period. It uses the words of the UI.
func SameDaysNote(earlier, later domain.Period, days int) string {
	first := "day"
	if days != 1 {
		first = strconv.Itoa(days) + " days"
	}
	return PeriodText(later) + " is not complete, so the changes compare its first " + first + " with the same days of " + PeriodText(earlier) + "."
}

// partialNotes says which periods have days with no data, for the notes under the totals.
func partialNotes(s Snapshot) string {
	var out []string
	for _, p := range []struct {
		period domain.Period
		status analytics.PeriodStatus
	}{{s.ComparePeriod, s.Coverage.ComparePeriod}, {s.Period, s.Coverage.Period}} {
		if p.status.DaysWithData < p.status.DayCount {
			out = append(out, PeriodText(p.period)+" has data on "+strconv.Itoa(p.status.DaysWithData)+" of "+strconv.Itoa(p.status.DayCount)+" days.")
		}
	}
	return strings.Join(out, " ")
}

// relativeText is a relative change, or "" when the earlier amount is zero or
// negative. A percent of a negative amount has the wrong sign.
func relativeText(earlier domain.Money, ratio *domain.Decimal) string {
	if ratio == nil || sign(earlier.Amount) <= 0 {
		return ""
	}
	return percentText(ratio)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
