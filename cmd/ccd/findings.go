package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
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
		Short: "Run all rules that are on and update the findings",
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
					return errors.New("the analysis run is done, but it is not in the list of runs")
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
	found := 0
	for _, r := range run.Rules {
		found += r.FindingCount
	}
	out := cmd.OutOrStdout()
	if run.ReferenceDate == nil {
		fmt.Fprintf(out, "Analysis run %d found no cost data, so it ended all findings.\n", run.ID)
		return nil
	}
	fmt.Fprintf(out, "Analysis run %d examined %d days of data up to %s and has %s.\n",
		run.ID, run.Coverage.DataDays, *run.ReferenceDate, count(found, "finding"))
	for _, r := range run.Rules {
		name := r.RuleID
		if i := slices.IndexFunc(rules.Rules, func(x api.Rule) bool { return x.ID == r.RuleID }); i >= 0 {
			name = rules.Rules[i].Name
		}
		if r.Status != domain.RuleEvaluated {
			fmt.Fprintf(out, "Did not run: %s. %s\n", name, r.Reason)
		}
		for _, n := range r.Notes {
			fmt.Fprintf(out, "%s: %s\n", name, n)
		}
	}
	fmt.Fprintln(out, "Run \"ccd findings\" to see the findings.")
	return nil
}

func newFindingsCommand() *cobra.Command {
	var status, minConfidence, failOn string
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
			q := url.Values{"status": {status}, "limit": {strconv.Itoa(findingsPage)}}
			if minConfidence != "" {
				q.Set("min_confidence", minConfidence)
			}
			return withClient(cmd, func(c *client) error {
				var list api.FindingList
				if err := c.do(cmd.Context(), http.MethodGet, "/findings?"+q.Encode(), nil, &list); err != nil {
					return err
				}
				if flagJSON(cmd) {
					err = printJSON(cmd, list)
				} else {
					err = printFindings(cmd, list, tab)
				}
				if err != nil || len(conds) == 0 {
					return err
				}
				all, err := remainingFindings(cmd, c, q, list)
				if err != nil {
					return err
				}
				return failOnError(conds, failOn, all)
			})
		},
	}
	cmd.Flags().StringVar(&status, "status", string(domain.TabOpen), "the list to show: open, acknowledged, dismissed, resolved, or ended")
	cmd.Flags().StringVar(&minConfidence, "min-confidence", "", "show only findings with this confidence or higher: high, medium, or low")
	cmd.Flags().StringVar(&failOn, "fail-on", "", `exit with code 10 when a listed finding matches, for example "confidence>=high and impact>=100"`)
	return cmd
}

// findingsPage is the number of findings that one request reads. It is the maximum of the API.
var findingsPage = 500

// remainingFindings reads the pages of the list after the first page, so that
// --fail-on checks all findings and not only the first page.
func remainingFindings(cmd *cobra.Command, c *client, q url.Values, first api.FindingList) ([]api.FindingSummary, error) {
	all := first.Findings
	for len(all) < first.Total {
		q.Set("offset", strconv.Itoa(len(all)))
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
	domain.ImpactIfItContinues:  "if it continues",
	domain.ImpactOneTime:        "one-time",
	domain.ImpactAddedEachMonth: "added each month",
	domain.ImpactEachMonth:      "each month",
}

func printFindings(cmd *cobra.Command, list api.FindingList, tab domain.FindingTab) error {
	out := cmd.OutOrStdout()
	if len(list.Findings) == 0 {
		fmt.Fprintf(out, "No %s findings. Run \"ccd analyze\" to run the rules again.\n", tab)
		return nil
	}
	t := newTable(out)
	fmt.Fprintln(t, "#\tFINDING\tIMPACT A MONTH\tCONFIDENCE\tRISK\tKEY")
	for i, f := range list.Findings {
		fmt.Fprintf(t, "%d\t%s\t+%s, %s\t%s\t%s\t%s\n", i+1, f.Title, money(f.Impact), impactWords[f.ImpactLabel], f.Confidence, f.Risk, f.Key)
	}
	if err := t.Flush(); err != nil {
		return err
	}
	if list.Total > len(list.Findings) {
		fmt.Fprintf(out, "Showing %d of %d findings.\n", len(list.Findings), list.Total)
	}
	return nil
}

// condition is one part of a --fail-on condition, for example "impact>=100".
type condition struct {
	field, op string
	value     domain.Decimal
	level     int
}

var conditionText = regexp.MustCompile(`^\s*(confidence|risk|impact|priority)\s*(>=|<=|==|!=|=|>|<)\s*(\S+)\s*$`)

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
			return nil, fmt.Errorf("--fail-on: %q is not a condition: use confidence, risk, impact, or priority, an operator such as >=, and a value, for example \"impact>=100\"", part)
		}
		c := condition{field: m[1], op: m[2]}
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
	return &exitError{code: exitFailOn, err: fmt.Errorf("%s match --fail-on %q", count(n, "finding"), text)}
}

func newReviewCommand() *cobra.Command {
	var note, suppress string
	cmd := &cobra.Command{
		Use:   "review KEY ack|dismiss REASON|resolve|undo",
		Short: "Acknowledge, dismiss, or resolve a finding, or undo the last review action",
		Long: "Acknowledge, dismiss, or resolve a finding, or undo its last review action.\n" +
			"A dismissal needs a reason: expected, not_relevant, false_positive, or other (with --note).\n" +
			"The reason expected also hides future findings of the rule for the same costs (see --suppress).",
		Args: cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			key, action := args[0], args[1]
			if action == "undo" {
				if len(args) > 2 {
					return errors.New("undo takes no reason")
				}
				return withClient(cmd, func(c *client) error { return undoLastReview(cmd, c, key) })
			}
			req, err := reviewRequest(action, args[2:], note, suppress)
			if err != nil {
				return err
			}
			return withClient(cmd, func(c *client) error {
				var res api.ReviewResult
				if err := c.do(cmd.Context(), http.MethodPost, "/findings/"+key+"/review", req, &res); err != nil {
					return err
				}
				if flagJSON(cmd) {
					return printJSON(cmd, res)
				}
				printReview(cmd, res)
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&note, "note", "", "the reason in your words, for the reason other")
	cmd.Flags().StringVar(&suppress, "suppress", string(domain.Suppress90Days),
		"with the reason expected, hide future findings of this rule for these costs: 30_days, 90_days, no_expiry, or none")
	return cmd
}

var reviewActions = map[string]domain.ReviewAction{
	"ack": domain.ActionAcknowledge, "dismiss": domain.ActionDismiss, "resolve": domain.ActionResolve,
}

func reviewRequest(action string, rest []string, note, suppress string) (api.ReviewRequest, error) {
	a, ok := reviewActions[action]
	if !ok {
		return api.ReviewRequest{}, fmt.Errorf("%q is not a review action: use ack, dismiss, resolve, or undo", action)
	}
	req := api.ReviewRequest{Action: a}
	if a != domain.ActionDismiss {
		if len(rest) > 0 || note != "" {
			return req, fmt.Errorf("%s takes no reason or note", action)
		}
		return req, nil
	}
	if len(rest) == 0 {
		return req, errors.New("dismiss needs a reason: expected, not_relevant, false_positive, or other")
	}
	req.Reason, req.Note = domain.DismissReason(rest[0]), note
	if !req.Reason.Valid() {
		return req, fmt.Errorf("%q is not a reason: use expected, not_relevant, false_positive, or other", rest[0])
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

func printReview(cmd *cobra.Command, res api.ReviewResult) {
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s: %s\n", reviewDone[res.Event.Action], res.Finding.Title)
	if res.Event.SuppressionID != "" {
		fmt.Fprintln(out, "Future findings of this rule for these costs stay hidden. You can still see them in the dismissed list.")
	}
	fmt.Fprintf(out, "To undo, run \"ccd review %s undo\".\n", res.Finding.Key)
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
		return dataError(errors.New("the finding has no review action to undo"))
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
		Short: "Change one parameter of a rule, or turn a rule on or off with the parameter enabled",
		Long: "Change one parameter of a rule. Use the value default to go back to the default.\n" +
			"Use the parameter enabled with true or false to turn the rule on or off.\nThe change starts an analysis run.",
		Args: cobra.ExactArgs(3),
		RunE: setRule,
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
		out := cmd.OutOrStdout()
		for _, r := range rules {
			state := "on"
			if !r.Enabled {
				state = "off"
			}
			fmt.Fprintf(out, "%s (%s, %s): %s\n", r.ID, r.Name, state, r.Description)
			if r.LastRun != nil {
				line := fmt.Sprintf("  Last run %d: %s, %s.", r.LastRun.RunID, r.LastRun.Status, count(r.LastRun.FindingCount, "finding"))
				fmt.Fprintln(out, strings.TrimRight(line+" "+r.LastRun.Reason, " "))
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

func setRule(cmd *cobra.Command, args []string) error {
	id, name, text := args[0], args[1], args[2]
	return withClient(cmd, func(c *client) error {
		rules, err := fetchRules(cmd, c)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(rules, func(r api.Rule) bool { return r.ID == id })
		if i < 0 {
			return dataError(fmt.Errorf("there is no rule %s: run \"ccd rules\" to see the rule IDs", id))
		}
		req, err := ruleRequest(rules[i], name, text)
		if err != nil {
			return err
		}
		var res api.RuleUpdate
		if err := c.do(cmd.Context(), http.MethodPut, "/rules/"+id+"/params", req, &res); err != nil {
			return err
		}
		if res.Job != nil {
			if _, err := c.wait(cmd, *res.Job); err != nil {
				return err
			}
		}
		if flagJSON(cmd) {
			return printJSON(cmd, res)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Changed %s of %s to %s.\n", name, id, text)
		return nil
	})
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
			return req, fmt.Errorf("enabled must be true or false, not %q", text)
		}
		req.Enabled = on
		return req, nil
	}
	if !slices.ContainsFunc(r.Params, func(p api.RuleParam) bool { return p.Name == name }) {
		names := []string{"enabled"}
		for _, p := range r.Params {
			names = append(names, p.Name)
		}
		return req, fmt.Errorf("rule %s has no parameter %q: use one of %s", r.ID, name, strings.Join(names, ", "))
	}
	if text == "default" {
		delete(req.Params, name)
		return req, nil
	}
	v, err := domain.ParseDecimal(text)
	if err != nil {
		return req, err
	}
	req.Params[name] = v
	return req, nil
}
