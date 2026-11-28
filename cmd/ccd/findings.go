package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// count is a number with its word, for example "1 finding" or "5 findings".
func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// exitFailOn is the exit code when a finding matches the --fail-on condition (section 9).
const exitFailOn = 10

// waitAnalysis waits for the analysis runs that a change of the data started.
func waitAnalysis(cmd *cobra.Command, c *client) error {
	var list api.JobList
	if err := c.do(cmd.Context(), http.MethodGet, "/jobs?status=queued,running&limit=50", nil, &list); err != nil {
		return err
	}
	for _, j := range list.Jobs {
		if j.Kind != domain.JobAnalysisRun {
			continue
		}
		if _, err := c.wait(cmd, j); err != nil {
			return err
		}
	}
	return nil
}

func newAnalyzeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "analyze",
		Short: "Run all enabled rules and update the findings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withClient(cmd, func(c *client) error {
				var accepted api.JobAccepted
				if err := c.do(cmd.Context(), http.MethodPost, "/analysis-runs", nil, &accepted); err != nil {
					return err
				}
				if _, err := c.wait(cmd, accepted.Job); err != nil {
					return err
				}
				var runs api.AnalysisRunList
				if err := c.do(cmd.Context(), http.MethodGet, "/analysis-runs?limit=1", nil, &runs); err != nil {
					return err
				}
				if len(runs.Runs) == 0 {
					return errors.New("The analysis run is done, but it is not in the list of runs")
				}
				if flagJSON(cmd) {
					return printJSON(cmd, runs.Runs[0])
				}
				return printRun(cmd, c, runs.Runs[0])
			})
		},
	}
}

func printRun(cmd *cobra.Command, c *client, run api.AnalysisRun) error {
	var rules api.RuleList
	if err := c.do(cmd.Context(), http.MethodGet, "/rules", nil, &rules); err != nil {
		return err
	}
	var list api.FindingList
	if err := c.do(cmd.Context(), http.MethodGet, "/findings?limit=1", nil, &list); err != nil {
		return err
	}
	out := safeWriter{cmd.OutOrStdout()}
	if run.ReferenceDate == nil {
		fmt.Fprintf(out, "Analysis run %d found no cost data, so it ended all findings.\n", run.ID)
		return nil
	}
	fmt.Fprintf(out, "Analysis run %d examined %s. Findings: %s.\n", run.ID, examinedText(run), countsText(list.Counts))
	for _, r := range run.Rules {
		name, plugin := r.RuleID, ""
		if i := slices.IndexFunc(rules.Rules, func(x api.Rule) bool { return x.ID == r.RuleID }); i >= 0 {
			name, plugin = rules.Rules[i].Name, rules.Rules[i].Plugin
		}
		label := name
		if plugin != "" {
			label = fmt.Sprintf("%s (plugin %s)", name, plugin)
		}
		switch r.Status {
		case domain.RuleEvaluated:
		case domain.RuleFailed:
			fmt.Fprintf(out, "Failed: %s. %s\n", label, pluginFix(r.Reason, plugin))
		default:
			fmt.Fprintf(out, "Did not run: %s. %s\n", label, pluginFix(r.Reason, plugin))
		}
		for _, n := range r.Notes {
			fmt.Fprintf(out, "%s: %s\n", name, n)
		}
	}
	fmt.Fprintln(out, "Run \"ccd findings\" to see the findings.")
	return nil
}

// examinedText says which days the event rules examined: the lookback window, which can be shorter than the data.
func examinedText(run api.AnalysisRun) string {
	if run.Lookback == nil {
		return fmt.Sprintf("%s of data up to %s", count(run.Coverage.DataDays, "day"), *run.ReferenceDate)
	}
	days := run.Lookback.From.DaysUntil(run.Lookback.To) + 1
	return fmt.Sprintf("the %s from %s to %s, with %s of data in all", count(days, "day"), run.Lookback.From, run.Lookback.To,
		count(run.Coverage.DataDays, "day"))
}

// countsText gives the number of findings in each list, for example "1 open, 3 ended".
func countsText(c api.FindingCounts) string {
	var parts []string
	for _, n := range []struct {
		count int
		name  string
	}{{c.Open, "open"}, {c.Acknowledged, "acknowledged"}, {c.Dismissed, "dismissed"}, {c.Resolved, "resolved"}, {c.Ended, "ended"}} {
		if n.count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n.count, n.name))
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

func newFindingsCommand() *cobra.Command {
	var status, minConfidence, failOn string
	var offset int
	cmd := &cobra.Command{
		Use:   "findings",
		Short: "List findings, highest priority first",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			tab := domain.FindingTab(status)
			if !tab.Valid() {
				return fmt.Errorf("--status must be one of %v, not %q", tab.Values(), status)
			}
			if minConfidence != "" && !domain.Confidence(minConfidence).Valid() {
				return fmt.Errorf("--min-confidence must be high, medium, or low, not %q", minConfidence)
			}
			conds, err := parseFailOn(failOn)
			if err != nil {
				return err
			}
			if offset < 0 {
				return errors.New("--offset must be 0 or more")
			}
			q := url.Values{"status": {status}, "limit": {strconv.Itoa(findingsPage)}, "offset": {strconv.Itoa(offset)}}
			if minConfidence != "" {
				q.Set("min_confidence", minConfidence)
			}
			return withClient(cmd, func(c *client) error {
				var list api.FindingList
				if err := c.do(cmd.Context(), http.MethodGet, "/findings?"+q.Encode(), nil, &list); err != nil {
					return err
				}
				if err := knownCurrencies(conds, list.Currencies); err != nil {
					return err
				}
				if flagJSON(cmd) {
					err = printJSON(cmd, list)
				} else {
					err = printFindings(cmd, list, tab, offset)
				}
				if err != nil || len(conds) == 0 {
					return err
				}
				all, err := remainingFindings(cmd, c, q, offset, list)
				if err != nil {
					return err
				}
				return failOnError(conds, failOn, all)
			})
		},
	}
	cmd.Flags().StringVar(&status, "status", string(domain.TabOpen), "the list to show: open, acknowledged, dismissed, resolved, or ended")
	cmd.Flags().StringVar(&minConfidence, "min-confidence", "", "show only findings with this confidence or higher: high, medium, or low")
	cmd.Flags().IntVar(&offset, "offset", 0, "skip this many findings of the list, for the next page")
	cmd.Flags().StringVar(&failOn, "fail-on", "", `exit with code 10 when a listed finding matches, for example "confidence>=high and impact>=100". "savings>=N USD" compares the expected savings of the optimization findings in USD`)
	cmd.AddCommand(newFindingShowCommand())
	return cmd
}

func newFindingShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show KEY",
		Short: "Show one finding with its evidence, next steps, and history",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return errors.New(`Name one finding key, for example "ccd findings show KEY". Run "ccd findings" to see the keys.`)
			}
			// A key is never only digits, so a number comes from the # column of the list.
			if listNumber.MatchString(args[0]) {
				return fmt.Errorf(`%s is the number of the finding in the list. Use the key from the KEY column of "ccd findings".`, args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(cmd, func(c *client) error {
				var f api.FindingDetail
				if err := c.do(cmd.Context(), http.MethodGet, "/findings/"+url.PathEscape(args[0]), nil, &f); err != nil {
					return err
				}
				if flagJSON(cmd) {
					return printJSON(cmd, f)
				}
				printFinding(cmd, f)
				return nil
			})
		},
	}
}

var listNumber = regexp.MustCompile(`^[0-9]+$`)

// printFinding writes the parts of the finding page (section 13.5.6) as plain text.
func printFinding(cmd *cobra.Command, f api.FindingDetail) {
	out := safeWriter{cmd.OutOrStdout()}
	fmt.Fprintln(out, f.Title)
	fmt.Fprintf(out, "%s rule. Status: %s. First found %s.\n", f.RuleName, f.Status, f.FirstSeenAt.Format("2006-01-02"))
	fmt.Fprintf(out, "Scope: %s\n", findingScopeText(f.Scope))
	fmt.Fprintf(out, "\nWhat we saw\n%s\n", f.Observation.Summary)
	fmt.Fprintf(out, "\nWhy it may matter\n%s\n", f.WhyItMatters)
	if len(f.Evidence) > 0 {
		fmt.Fprintln(out, "\nEvidence")
		t := newTable(out)
		for _, e := range f.Evidence {
			value := observedText(e.Value)
			if e.Previous != nil {
				value = observedText(*e.Previous) + " → " + value
			}
			fmt.Fprintf(t, "%s\t%s\t%s\n", e.ID, e.Label, value)
		}
		_ = t.Flush()
	}
	if f.Savings != nil {
		printSavings(out, *f.Savings)
	} else {
		fmt.Fprintf(out, "\nImpact: +%s, %s\n", money(f.Impact), impactWords[f.ImpactLabel])
	}
	printList(out, "Confidence: "+string(f.Confidence), f.ConfidenceReasons)
	printList(out, "Change risk: "+string(f.Risk), f.RiskReasons)
	if len(f.MissingData) > 0 {
		printList(out, "Missing data", f.MissingData)
	}
	printList(out, "Next steps", append(slices.Clone(f.NextSteps.Investigate), f.NextSteps.Change...))
	fmt.Fprintln(out, "\nHistory")
	for _, h := range f.History {
		fmt.Fprintf(out, "%s  %s\n", h.At.Format("2006-01-02 15:04"), historyText(h))
	}
}

func printList(out io.Writer, heading string, lines []string) {
	fmt.Fprintf(out, "\n%s\n", heading)
	for _, l := range lines {
		fmt.Fprintf(out, "- %s\n", l)
	}
}

// observedText shows an evidence value with its unit in the number format of the finding page, for example
// "1.29 USD a week", "5.1 TB", "1,234,567 tokens", or "0.2300 USD per hour".
func observedText(v domain.ObservedValue) string {
	switch {
	case v.Money != nil:
		return strings.TrimSpace(money(*v.Money) + " " + v.Unit)
	case len(v.Tags) > 0:
		return domain.TagsText(v.Tags)
	case v.Number == nil:
		return strings.TrimSpace(v.Text + " " + v.Unit)
	case v.Unit == "bytes":
		return savings.BytesText(*v.Number)
	}
	// A cost for each unit, such as "USD per hour", has 2 more decimal places than its currency, at least 4.
	if m := rateUnit.FindStringSubmatch(v.Unit); m != nil {
		if c, err := domain.ParseCurrency(m[1]); err == nil {
			return domain.Grouped(v.Number.Round(max(4, c.MinorUnits())).String(), "-") + " " + v.Unit
		}
	}
	// Other numbers have at most 4 decimal places and no zeros at the end, as on the finding page.
	return strings.TrimSpace(domain.Grouped(savings.Plain(v.Number.Round(4)), "-") + " " + v.Unit)
}

var rateUnit = regexp.MustCompile(`^([A-Z]{3}) per `)

// dimensionWords are the names of the dimensions in the words of the finding page, for example "cloud provider".
var dimensionWords = map[domain.Dimension]string{
	domain.DimensionProvider: "cloud provider", domain.DimensionBillingAccount: "account", domain.DimensionSubAccount: "sub-account",
	domain.DimensionServiceCategory: "service category", domain.DimensionService: "service", domain.DimensionResource: "resource",
	domain.DimensionRegion: "region", domain.DimensionSKU: "SKU", domain.DimensionChargeCategory: "charge category",
	domain.DimensionChargeFrequency: "charge frequency", domain.DimensionPricingCategory: "pricing category",
}

// dimensionWord names a dimension, for example "account" or "tag env".
func dimensionWord(d domain.Dimension) string {
	if key, ok := d.TagKey(); ok {
		return "tag " + key
	}
	if w, ok := dimensionWords[d]; ok {
		return w
	}
	return string(d)
}

// findingScopeText shows a scope with the words of the finding page, for example
// "cloud provider is Kubernetes, account is prod-eks, currency is USD".
func findingScopeText(s domain.Scope) string {
	var parts []string
	for _, f := range s.Filters {
		parts = append(parts, fmt.Sprintf("%s is %s", dimensionWord(f.Dimension), strings.Join(filterValues(f), " or ")))
	}
	for _, c := range s.Currencies {
		parts = append(parts, "currency is "+string(c))
	}
	if len(parts) == 0 {
		return "all costs"
	}
	return strings.Join(parts, ", ")
}

// filterValues are the values of a filter. An empty value or missing has the words of the finding page, for
// example "(no resource ID)".
func filterValues(f domain.Filter) []string {
	var out []string
	missing := f.Missing
	for _, v := range f.Values {
		if v == "" {
			missing = true
			continue
		}
		out = append(out, v)
	}
	if missing {
		out = append(out, reports.MissingText(f.Dimension))
	}
	return out
}

// limitsNote is the note of a run that ended a finding because it no longer passes the limits of the run.
const limitsNote = "It no longer passes the limits you set."

// historyText is one line of the history in the words of the finding page, for example "Found by analysis run 14".
func historyText(h api.FindingHistoryEntry) string {
	if h.Assumption != nil {
		return h.Assumption.Note
	}
	if h.Run != nil {
		return runText(*h.Run)
	}
	text := reviewHistoryWords[h.Review.Action]
	if h.Review.Action == domain.ActionDismiss {
		// The words of the user stay as they are. The words of a reason are lowercase in the sentence, as on the finding page.
		switch {
		case h.Review.Note != "":
			text += ": " + h.Review.Note
		case dismissWords[h.Review.Reason] != "":
			text += ": " + strings.ToLower(dismissWords[h.Review.Reason])
		}
	}
	if h.Review.UndoneAt != nil {
		text += " (undone on " + h.Review.UndoneAt.Format("2006-01-02") + ")"
	}
	return text
}

var reviewHistoryWords = map[domain.ReviewAction]string{
	domain.ActionAcknowledge: "Acknowledged", domain.ActionDismiss: "Dismissed", domain.ActionResolve: "Marked resolved",
}

func runText(r api.FindingRunChange) string {
	var text string
	switch r.Kind {
	case domain.EventFound:
		text = fmt.Sprintf("Found by analysis run %d", r.RunID)
	case domain.EventUpdated:
		text = fmt.Sprintf("Updated by analysis run %d", r.RunID)
	case domain.EventRuleUpdated:
		text = fmt.Sprintf("Rule updated from version %s to %s", r.FromVersion, r.ToVersion)
	case domain.EventNoLongerDetected:
		text = fmt.Sprintf("No longer detected by analysis run %d", r.RunID)
		if r.Note == limitsNote {
			text = fmt.Sprintf("Ended by analysis run %d", r.RunID)
		}
	case domain.EventDetectedAgain:
		text = fmt.Sprintf("Detected again by analysis run %d", r.RunID)
	case domain.EventSuppressed:
		// The text already says what the note says.
		return fmt.Sprintf("Hidden by a suppression in analysis run %d", r.RunID)
	default:
		text = fmt.Sprintf("Analysis run %d", r.RunID)
	}
	if r.Note != "" {
		text += ": " + r.Note
	}
	return text
}

// dismissText is the reason of a dismissal in plain words, or the words of the user for the reason other.
func dismissText(e api.ReviewEvent) string {
	if e.Note != "" {
		return e.Note
	}
	return dismissWords[e.Reason]
}

// findingsPage is the number of findings that one request reads. It is the maximum of the API.
var findingsPage = 500

// remainingFindings reads the pages of the list after the first page, so that
// --fail-on checks all findings and not only the first page.
func remainingFindings(cmd *cobra.Command, c *client, q url.Values, offset int, first api.FindingList) ([]api.FindingSummary, error) {
	all := first.Findings
	for offset+len(all) < first.Total {
		q.Set("offset", strconv.Itoa(offset+len(all)))
		var page api.FindingList
		if err := c.do(cmd.Context(), http.MethodGet, "/findings?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		if len(page.Findings) == 0 {
			break
		}
		all = append(all, page.Findings...)
	}
	return all, nil
}

var impactWords = map[domain.ImpactLabel]string{
	domain.ImpactIfItContinues:    "a month if it continues",
	domain.ImpactOneTime:          "one-time",
	domain.ImpactAddedEachMonth:   "more each month than 6 weeks ago",
	domain.ImpactEachMonth:        "each month",
	domain.ImpactPotentialSavings: "potential savings",
}

// printFindings prints the list. offset is the number of findings before the list, so the # column continues.
func printFindings(cmd *cobra.Command, list api.FindingList, tab domain.FindingTab, offset int) error {
	out := safeWriter{cmd.OutOrStdout()}
	if len(list.Findings) == 0 && offset > 0 && list.Total > 0 {
		fmt.Fprintf(out, "The list has %d findings. Use a smaller --offset.\n", list.Total)
		return nil
	}
	if len(list.Findings) == 0 {
		if tab == domain.TabOpen {
			fmt.Fprintln(out, "No open findings. Run \"ccd analyze\" to run the rules again.")
		} else {
			fmt.Fprintf(out, "No %s findings.\n", tab)
		}
		return nil
	}
	withReason := tab == domain.TabDismissed || tab == domain.TabEnded
	t := newTable(out)
	header := "#\tFINDING\tIMPACT\tCONFIDENCE\tCHANGE RISK\tKEY"
	if withReason {
		header += "\tREASON"
	}
	fmt.Fprintln(t, header)
	for i, f := range list.Findings {
		line := fmt.Sprintf("%d\t%s\t%s\t%s\t%s\t%s", offset+i+1, f.Title, impactText(f), f.Confidence, f.Risk, f.Key)
		if withReason {
			line += "\t" + reasonText(f)
		}
		fmt.Fprintln(t, line)
	}
	if err := t.Flush(); err != nil {
		return err
	}
	if shown := offset + len(list.Findings); list.Total > shown {
		fmt.Fprintf(out, "The list shows findings %d to %d of %d. To see the next findings, add --offset %d.\n", offset+1, shown, list.Total, shown)
	}
	if tab == domain.TabOpen {
		for _, t := range list.SavingsTotals {
			fmt.Fprintln(out, totalText(t))
		}
	}
	return nil
}

// dismissWords are the dismissal reasons in plain words.
var dismissWords = map[domain.DismissReason]string{
	domain.DismissExpected: "Expected cost", domain.DismissNotRelevant: "Not relevant", domain.DismissFalsePositive: "Wrong finding",
}

// reasonText says why a finding is in the dismissed or the ended list.
func reasonText(f api.FindingSummary) string {
	switch {
	case f.Suppression != nil:
		return "Hidden by a suppression"
	case f.Review != nil && f.Review.Action == domain.ActionDismiss:
		return dismissText(*f.Review)
	case f.EndedByLimits:
		return "No longer passes the limits you set"
	case f.NoLongerDetectedAt != nil:
		return "Not detected since " + f.NoLongerDetectedAt.Format("2006-01-02")
	}
	return ""
}

// condition is one part of a --fail-on condition, for example "impact>=100".
type condition struct {
	field, op string
	value     domain.Decimal
	level     int
	// currency is the currency of a savings condition. It compares only the findings in that currency.
	currency domain.Currency
}

var conditionText = regexp.MustCompile(`^\s*(confidence|risk|impact|priority|savings)\s*(>=|<=|==|!=|=|>|<)\s*(\S+?)(?:\s+(\S+))?\s*$`)

// levels gives confidence and risk an order: low < medium < high.
var levels = []string{"low", "medium", "high"}

// parseFailOn reads conditions joined by "and", for example "confidence>=high and impact>=100".
func parseFailOn(text string) ([]condition, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	var out []condition
	for _, part := range regexp.MustCompile(`(?i)\s+and\s+`).Split(strings.TrimSpace(text), -1) {
		m := conditionText.FindStringSubmatch(part)
		if m == nil {
			return nil, fmt.Errorf("--fail-on: %q is not a condition: use confidence, risk, impact, priority, or savings, an operator such as >=, and a value, for example \"impact>=100\"", part)
		}
		c := condition{field: m[1], op: m[2]}
		if m[4] != "" && c.field != "savings" {
			return nil, fmt.Errorf("--fail-on: %q is not a condition: only savings takes a currency after the number", part)
		}
		switch c.field {
		case "confidence", "risk":
			c.level = slices.Index(levels, strings.ToLower(m[3]))
			if c.level < 0 {
				return nil, fmt.Errorf("--fail-on: %s must be low, medium, or high, not %q", c.field, m[3])
			}
		default:
			v, err := domain.ParseDecimal(m[3])
			if err != nil {
				return nil, fmt.Errorf("--fail-on: %s needs a number: %w", c.field, err)
			}
			c.value = v
		}
		// Savings in different currencies never compare, so a savings condition names its currency (section 5.5).
		if c.field == "savings" {
			cur, err := domain.ParseCurrency(strings.ToUpper(m[4]))
			if m[4] == "" || err != nil {
				return nil, fmt.Errorf(`--fail-on: %q needs a currency after the number, for example "savings>=100 USD"`, part)
			}
			c.currency = cur
		}
		out = append(out, c)
	}
	return out, nil
}

func (c condition) match(f api.FindingSummary) bool {
	var cmp int
	switch c.field {
	case "confidence":
		cmp = slices.Index(levels, string(f.Confidence)) - c.level
	case "risk":
		cmp = slices.Index(levels, string(f.Risk)) - c.level
	case "impact":
		cmp = f.Impact.Amount.CmpTo(c.value)
	case "savings":
		// Only an optimization finding with an estimate in the currency of the condition has expected savings to compare.
		// The comparison uses the shown value, rounded to the minor units of the currency.
		if f.SavingsRange == nil || f.SavingsRange.Expected == nil || f.SavingsRange.Expected.Currency != c.currency {
			return false
		}
		cmp = f.SavingsRange.Expected.Rounded().CmpTo(c.value)
	default:
		cmp = f.Priority.CmpTo(c.value)
	}
	switch c.op {
	case ">=":
		return cmp >= 0
	case "<=":
		return cmp <= 0
	case ">":
		return cmp > 0
	case "<":
		return cmp < 0
	case "!=":
		return cmp != 0
	}
	return cmp == 0
}

// knownCurrencies stops a savings condition whose currency no finding uses, because it can never match,
// for example a typing error such as UDS. With no findings at all, nothing can match, so each currency is accepted.
func knownCurrencies(conds []condition, currencies []domain.Currency) error {
	if len(currencies) == 0 {
		return nil
	}
	for _, c := range conds {
		if c.field == "savings" && !slices.Contains(currencies, c.currency) {
			names := make([]string, len(currencies))
			for i, cur := range currencies {
				names[i] = string(cur)
			}
			return &exitError{code: exitUsage, err: fmt.Errorf("--fail-on: No finding is in %s. The findings use %s", c.currency, strings.Join(names, ", "))}
		}
	}
	return nil
}

// failOnError returns the error with exit code 10 when a finding matches all conditions.
func failOnError(conds []condition, text string, list []api.FindingSummary) error {
	if len(conds) == 0 {
		return nil
	}
	n := 0
	for _, f := range list {
		if !slices.ContainsFunc(conds, func(c condition) bool { return !c.match(f) }) {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	verb := "match"
	if n == 1 {
		verb = "matches"
	}
	return &exitError{code: exitFailOn, err: fmt.Errorf("%s %s --fail-on %q", count(n, "finding"), verb, text)}
}

func newReviewCommand() *cobra.Command {
	var note, suppress string
	cmd := &cobra.Command{
		Use:   "review KEY ack|dismiss REASON|resolve|undo",
		Short: "Acknowledge, dismiss, or resolve a finding, or undo the last review action",
		Long: "Acknowledge, dismiss, or resolve a finding, or undo its last review action. reopen is the same as undo.\n" +
			"A dismissal needs a reason: expected, not_relevant, false_positive, or other (with --note).\n" +
			"The reason expected also hides future findings of the rule for the same costs (see --suppress).",
		Args: reviewArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			key, action := args[0], args[1]
			if action == "undo" || action == "reopen" {
				if len(args) > 2 {
					return fmt.Errorf("%s takes no reason", strings.ToUpper(action[:1])+action[1:])
				}
				return withClient(cmd, func(c *client) error { return undoLastReview(cmd, c, key) })
			}
			req, err := reviewRequest(action, args[2:], note, suppress, cmd.Flags().Changed("suppress"))
			if err != nil {
				return err
			}
			return withClient(cmd, func(c *client) error {
				var res api.ReviewResult
				if err := c.do(cmd.Context(), http.MethodPost, "/findings/"+key+"/review", req, &res); err != nil {
					return invalidAsUsage(err)
				}
				if flagJSON(cmd) {
					return printJSON(cmd, res)
				}
				printReview(cmd, c, res)
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&note, "note", "", "the reason in your words, for the reason other")
	cmd.Flags().StringVar(&suppress, "suppress", string(domain.Suppress90Days),
		"with the reason expected, hide future findings of this rule for these costs: 30_days, 90_days, no_expiry, or none")
	return cmd
}

// reviewArgs asks for a finding key and an action in plain words, not in the words of cobra.
func reviewArgs(_ *cobra.Command, args []string) error {
	if len(args) < 2 {
		return errors.New(`Name a finding key and an action, for example "ccd review KEY ack". ` +
			`The actions are ack, dismiss REASON, resolve, and undo. Run "ccd findings" to see the keys.`)
	}
	if len(args) > 3 {
		return fmt.Errorf("Too many arguments: %q. Put a note in --note, in quotes.", strings.Join(args[3:], " "))
	}
	return nil
}

// invalidAsUsage gives the exit code of a usage error to a review that the API
// rejects as invalid. An invalid reason that the CLI finds gets the same code.
func invalidAsUsage(err error) error {
	var e *apiError
	if errors.As(err, &e) && e.problem.Status == http.StatusUnprocessableEntity {
		return &exitError{code: exitUsage, err: e}
	}
	return err
}

var reviewActions = map[string]domain.ReviewAction{
	"ack": domain.ActionAcknowledge, "dismiss": domain.ActionDismiss, "resolve": domain.ActionResolve,
}

// reviewRequest makes the request of a review action. suppressSet tells that the user gave --suppress.
func reviewRequest(action string, rest []string, note, suppress string, suppressSet bool) (api.ReviewRequest, error) {
	a, ok := reviewActions[action]
	if !ok {
		return api.ReviewRequest{}, fmt.Errorf("The action %q does not exist: use ack, dismiss, resolve, or undo", action)
	}
	req := api.ReviewRequest{Action: a}
	if a != domain.ActionDismiss {
		if len(rest) > 0 || note != "" || suppressSet {
			return req, fmt.Errorf("The action %s takes no reason, --note, or --suppress", action)
		}
		return req, nil
	}
	if len(rest) == 0 {
		return req, errors.New("A dismissal needs a reason: expected, not_relevant, false_positive, or other")
	}
	req.Reason, req.Note = domain.DismissReason(rest[0]), note
	if !req.Reason.Valid() {
		return req, fmt.Errorf("The reason %q does not exist: use expected, not_relevant, false_positive, or other", rest[0])
	}
	// Only an expected cost hides future findings, so --suppress with another reason is a mistake, not a choice.
	if req.Reason != domain.DismissExpected && suppressSet {
		return req, fmt.Errorf("--suppress works only with the reason expected, not with %s", req.Reason)
	}
	if req.Reason == domain.DismissExpected && suppress != "none" {
		req.Suppress = domain.SuppressionDuration(suppress)
		if !req.Suppress.Valid() {
			return req, fmt.Errorf("--suppress must be 30_days, 90_days, no_expiry, or none, not %q", suppress)
		}
	}
	return req, nil
}

var reviewDone = map[domain.ReviewAction]string{
	domain.ActionAcknowledge: "Acknowledged", domain.ActionDismiss: "Dismissed", domain.ActionResolve: "Resolved",
}

func printReview(cmd *cobra.Command, c *client, res api.ReviewResult) {
	out := safeWriter{cmd.OutOrStdout()}
	fmt.Fprintf(out, "%s: %s\n", reviewDone[res.Event.Action], res.Finding.Title)
	if res.Event.SuppressionID != "" {
		// The server stored the dismissal, so a failed lookup only removes the end date from the line.
		if until, ok := suppressionEnd(cmd, c, res.Event.SuppressionID); ok {
			fmt.Fprintf(out, "Future findings of this rule for these costs stay hidden %s. You can still see them in the dismissed list.\n", until)
		} else {
			fmt.Fprintln(out, "Future findings of this rule for these costs stay hidden. You can still see them in the dismissed list.")
		}
	}
	fmt.Fprintf(out, "To undo, run \"ccd review %s undo\".\n", res.Finding.Key)
}

// suppressionEnd says until when a suppression hides findings, for example "until 2027-01-23".
// It returns false when it cannot read the list of suppressions or the list does not hold the suppression.
func suppressionEnd(cmd *cobra.Command, c *client, id string) (string, bool) {
	var list api.SuppressionList
	if err := c.do(cmd.Context(), http.MethodGet, "/suppressions", nil, &list); err != nil {
		return "", false
	}
	i := slices.IndexFunc(list.Suppressions, func(s api.Suppression) bool { return s.ID == id })
	switch {
	case i < 0:
		return "", false
	case list.Suppressions[i].ExpiresAt == nil:
		return "with no expiry", true
	}
	return "until " + list.Suppressions[i].ExpiresAt.Format("2006-01-02"), true
}

// undoLastReview undoes the latest review action of the finding that is not undone yet.
func undoLastReview(cmd *cobra.Command, c *client, key string) error {
	var f api.FindingDetail
	if err := c.do(cmd.Context(), http.MethodGet, "/findings/"+key, nil, &f); err != nil {
		return err
	}
	var last *api.ReviewEvent
	for _, h := range f.History {
		if h.Review != nil && h.Review.UndoneAt == nil {
			last = h.Review
		}
	}
	if last == nil {
		return dataError(errors.New("The finding has no review action to undo"))
	}
	if err := c.do(cmd.Context(), http.MethodDelete, "/findings/"+key+"/review/"+last.ID, nil, &f); err != nil {
		return err
	}
	if flagJSON(cmd) {
		return printJSON(cmd, f)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Undid the %s action. The finding is %s again.\n", last.Action, f.Status)
	return nil
}

func newRulesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rules",
		Short: "Show or change rule parameters",
		Args:  cobra.NoArgs,
		RunE:  listRules,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "Show the rules with their parameters and their last result",
		Args:  cobra.NoArgs,
		RunE:  listRules,
	}, &cobra.Command{
		Use:   "set ID PARAM VALUE",
		Short: "Change one parameter of a rule, or enable or disable a rule with the parameter enabled",
		Long: "Change one parameter of a rule. Use the value default to return to the default.\n" +
			"Use the parameter enabled with true or false to enable or disable the rule.\nThe change starts an analysis run.",
		// The command parses its flags itself, so that a negative value such as -1 is a value, not a flag.
		DisableFlagParsing: true,
		RunE:               setRule,
	})
	return cmd
}

func fetchRules(cmd *cobra.Command, c *client) ([]api.Rule, error) {
	var list api.RuleList
	err := c.do(cmd.Context(), http.MethodGet, "/rules", nil, &list)
	return list.Rules, err
}

func listRules(cmd *cobra.Command, _ []string) error {
	return withClient(cmd, func(c *client) error {
		rules, err := fetchRules(cmd, c)
		if err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, api.RuleList{Rules: rules})
		}
		out := safeWriter{cmd.OutOrStdout()}
		for _, r := range rules {
			fmt.Fprintf(out, "%s (%s, %s): %s\n", r.ID, r.Name, ruleState(r), r.Description)
			if r.LastRun != nil {
				line := fmt.Sprintf("  Last run %d: %s, %s.", r.LastRun.RunID, r.LastRun.Status, count(r.LastRun.FindingCount, "finding"))
				fmt.Fprintln(out, strings.TrimRight(line+" "+pluginFix(r.LastRun.Reason, r.Plugin), " "))
				for _, n := range r.LastRun.Notes {
					fmt.Fprintln(out, "  "+n)
				}
			}
			for _, p := range r.Params {
				fmt.Fprintf(out, "  %s = %s (default %s, %s). %s\n", p.Name, p.Value, p.Default, p.Unit, p.Explanation)
			}
		}
		return nil
	})
}

// pluginRuleStates are the words of a plugin rule whose plugin is not on. Such a rule does not run.
var pluginRuleStates = map[api.PluginState]string{
	api.PluginOff:     "plugin off",
	api.PluginChanged: "plugin files changed",
	api.PluginInvalid: "plugin not valid",
}

// ruleState says if the rule runs: on, off, or the state of its plugin.
func ruleState(r api.Rule) string {
	if words, ok := pluginRuleStates[r.PluginState]; ok && r.Plugin != "" {
		return words
	}
	if !r.Enabled {
		return "off"
	}
	return "on"
}

func setRule(cmd *cobra.Command, raw []string) error {
	args, err := setArgs(cmd, raw, 3, `Name a rule, a parameter, and a value, for example "ccd rules set anomaly.spike min_z 4".`)
	if err != nil || args == nil {
		return err
	}
	id, name, text := args[0], args[1], args[2]
	return withClient(cmd, func(c *client) error {
		rules, err := fetchRules(cmd, c)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(rules, func(r api.Rule) bool { return r.ID == id })
		if i < 0 {
			return dataError(errors.New("No rule has this ID. Run \"ccd rules\" to see the rule IDs"))
		}
		req, err := ruleRequest(rules[i], name, text)
		if err != nil {
			return err
		}
		var res api.RuleUpdate
		if err := c.do(cmd.Context(), http.MethodPut, "/rules/"+id+"/params", req, &res); err != nil {
			return invalidAsUsage(err)
		}
		if res.Job != nil {
			if _, err := c.wait(cmd, *res.Job); err != nil {
				return err
			}
		}
		if flagJSON(cmd) {
			return printJSON(cmd, res)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Changed %s of %s to %s.\n", name, id, ruleValueText(rules[i], name, text))
		return nil
	})
}

// ruleValueText is the new value of a rule setting. The word default becomes the default value, for example "its default, 3.5".
func ruleValueText(r api.Rule, name, text string) string {
	i := slices.IndexFunc(r.Params, func(p api.RuleParam) bool { return p.Name == name })
	if text != "default" || i < 0 {
		return text
	}
	return "its default, " + r.Params[i].Default.String()
}

// ruleRequest keeps the current settings of the rule and changes one of them.
func ruleRequest(r api.Rule, name, text string) (api.RuleSettingsRequest, error) {
	req := api.RuleSettingsRequest{Enabled: r.Enabled, Params: map[string]domain.Decimal{}}
	for _, p := range r.Params {
		if p.Value.CmpTo(p.Default) != 0 {
			req.Params[p.Name] = p.Value
		}
	}
	if name == "enabled" {
		on, err := strconv.ParseBool(text)
		if err != nil {
			return req, errors.New("The value of enabled must be true or false")
		}
		req.Enabled = on
		return req, nil
	}
	if !slices.ContainsFunc(r.Params, func(p api.RuleParam) bool { return p.Name == name }) {
		names := []string{"enabled"}
		for _, p := range r.Params {
			names = append(names, p.Name)
		}
		return req, fmt.Errorf("The rule %s has no parameter with this name. Use one of %s", r.ID, strings.Join(names, ", "))
	}
	if text == "default" {
		delete(req.Params, name)
		return req, nil
	}
	v, err := domain.ParseDecimal(text)
	if err != nil {
		return req, fmt.Errorf("The value of %s must be a number, for example 20 or 3.5, or the word default", name)
	}
	req.Params[name] = v
	return req, nil
}
