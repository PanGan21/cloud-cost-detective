package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
)

// referenceDate returns the reference date of the workspace. An empty workspace is a data error.
func referenceDate(cmd *cobra.Command, c *client) (domain.Date, error) {
	var cov analytics.Coverage
	if err := c.do(cmd.Context(), http.MethodGet, "/coverage", nil, &cov); err != nil {
		return domain.Date{}, err
	}
	if cov.Empty || cov.ReferenceDate == nil {
		return domain.Date{}, dataError(errors.New("The workspace has no cost data. Run \"ccd sample\" or \"ccd import PATH\" first"))
	}
	return *cov.ReferenceDate, nil
}

// queryFlags checks the --measure and --by flags of a query command.
func queryFlags(measure, by string) (domain.Measure, error) {
	m := domain.Measure(measure)
	if !m.Valid() {
		return "", fmt.Errorf("--measure must be effective, billed, or list, not %q", measure)
	}
	if by != "" {
		if err := domain.Dimension(by).Validate(); err != nil {
			return "", err
		}
	}
	return m, nil
}

func newSummaryCommand() *cobra.Command {
	var period, by, measure string
	cmd := &cobra.Command{
		Use:   "summary",
		Short: "Print a spend summary",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			m, err := queryFlags(measure, by)
			if err != nil {
				return err
			}
			return withClient(cmd, func(c *client) error {
				ref, err := referenceDate(cmd, c)
				if err != nil {
					return err
				}
				p, err := parsePeriod(period, ref)
				if err != nil {
					return err
				}
				opts := analytics.QueryOptions{Measure: m}
				if by != "" {
					return breakdown(cmd, c, analytics.BreakdownRequest{QueryOptions: opts, Period: p, Dimension: domain.Dimension(by)})
				}
				return summary(cmd, c, analytics.SummaryRequest{QueryOptions: opts, Period: p})
			})
		},
	}
	cmd.Flags().StringVar(&period, "period", "last-30-days", "the period: "+periodHelp)
	cmd.Flags().StringVar(&by, "by", "", "show the cost of each value of a dimension, for example service, billing_account, or tag:env")
	cmd.Flags().StringVar(&measure, "measure", string(domain.MeasureEffective), "the cost to sum: effective, billed, or list")
	return cmd
}

func summary(cmd *cobra.Command, c *client, req analytics.SummaryRequest) error {
	var res analytics.SummaryResponse
	if err := c.do(cmd.Context(), http.MethodPost, "/query/summary", req, &res); err != nil {
		return err
	}
	if flagJSON(cmd) {
		return printJSON(cmd, res)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s cost from %s to %s\n\n", capitalized(string(res.Measure)), res.Period.Period.From, res.Period.Period.To)
	if len(res.Groups) == 0 {
		fmt.Fprintln(out, "No cost in this period.")
		return nil
	}
	t := newTable(out)
	fmt.Fprintln(t, "CURRENCY\tCOST KIND\tGROSS\tCREDITS\tREFUNDS\tNET\tRECORDS")
	for _, g := range res.Groups {
		fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", g.Currency, g.CostKind, money(g.Gross), money(g.Credits),
			money(g.Refunds), money(g.Net), domain.Grouped(strconv.FormatInt(g.RecordCount, 10), "-"))
	}
	if err := t.Flush(); err != nil {
		return err
	}
	for _, g := range res.Groups {
		missingListNote(out, g.MissingListCost, "")
	}
	periodNote(out, res.Period)
	return nil
}

// missingListNote tells that the list cost sums do not include the records with no list cost.
func missingListNote(out io.Writer, m *analytics.MissingListCost, prefix string) {
	if m != nil {
		fmt.Fprintf(out, "%s%s of costs have no list cost and are not in the totals.\n", prefix, money(m.EffectiveCost))
	}
}

func breakdown(cmd *cobra.Command, c *client, req analytics.BreakdownRequest) error {
	var res analytics.BreakdownResponse
	if err := c.do(cmd.Context(), http.MethodPost, "/query/breakdown", req, &res); err != nil {
		return err
	}
	if flagJSON(cmd) {
		return printJSON(cmd, res)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s cost by %s from %s to %s\n", capitalized(string(res.Measure)), res.Dimension, res.Period.Period.From, res.Period.Period.To)
	if len(res.Groups) == 0 {
		fmt.Fprintln(out, "\nNo cost in this period.")
		return nil
	}
	for _, g := range res.Groups {
		fmt.Fprintf(out, "\n%s, %s: %s\n", g.Currency, g.CostKind, money(g.Total))
		t := newTable(out)
		for _, r := range g.Rows {
			fmt.Fprintf(t, "  %s\t%s\t%s\n", reports.KeyText(res.Dimension, r.Key), money(r.Amount), percent(r.Share))
		}
		if err := t.Flush(); err != nil {
			return err
		}
		missingListNote(out, g.MissingListCost, "")
	}
	periodNote(out, res.Period)
	return nil
}

// periodNote tells when a period has days with no data or provisional days (section 5.3.4, rule 8).
func periodNote(out io.Writer, p analytics.PeriodStatus) {
	if p.DaysWithData < p.DayCount {
		fmt.Fprintf(out, "\nThe period has data on %d of %d days.\n", p.DaysWithData, p.DayCount)
	}
	if p.ProvisionalDays > 0 {
		fmt.Fprintf(out, "The last %d days can still change.\n", p.ProvisionalDays)
	}
}

func capitalized(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]-'a'+'A') + s[1:]
}
