package main

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
)

// comparison is the JSON output of ccd compare.
type comparison struct {
	Compare      analytics.CompareResponse      `json:"compare"`
	Contributors analytics.ContributorsResponse `json:"contributors"`
}

func newCompareCommand() *cobra.Command {
	var from, to, by, measure string
	cmd := &cobra.Command{
		Use:   "compare --from P1 --to P2",
		Short: "Print a period comparison with the price and volume split",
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
				a, err := parsePeriod(from, ref)
				if err != nil {
					return err
				}
				b, err := parsePeriod(to, ref)
				if err != nil {
					return err
				}
				return compare(cmd, c, a, b, ref, domain.Dimension(by), m)
			})
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "the earlier period: "+periodHelp)
	cmd.Flags().StringVar(&to, "to", "", "the later period, in the same forms as --from")
	cmd.Flags().StringVar(&by, "by", "", "compare each value of a dimension, for example service. Without it, the largest changes come from all dimensions")
	cmd.Flags().StringVar(&measure, "measure", string(domain.MeasureEffective), "the cost to sum: effective, billed, or list")
	_ = cmd.MarkFlagRequired("from")
	_ = cmd.MarkFlagRequired("to")
	return cmd
}

func compare(cmd *cobra.Command, c *client, a, b domain.Period, ref domain.Date, by domain.Dimension, m domain.Measure) error {
	opts := analytics.QueryOptions{Measure: m}
	var res comparison
	if err := c.do(cmd.Context(), http.MethodPost, "/query/compare",
		analytics.CompareRequest{QueryOptions: opts, PeriodA: a, PeriodB: b, Dimension: by}, &res.Compare); err != nil {
		return err
	}
	// A later period that is not complete compares its settled days with the same days of the earlier period, as the UI does.
	changesA, changesB, sameDays := analytics.SameDays(a, b, ref)
	if err := c.do(cmd.Context(), http.MethodPost, "/query/contributors",
		analytics.ContributorsRequest{QueryOptions: opts, PeriodA: changesA, PeriodB: changesB, Dimension: by, Limit: 10}, &res.Contributors); err != nil {
		return err
	}
	if flagJSON(cmd) {
		return printJSON(cmd, res)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s cost, %s to %s compared with %s to %s\n", capitalized(string(m)), b.From, b.To, a.From, a.To)
	if len(res.Compare.Groups) == 0 {
		fmt.Fprintln(out, "\nNo cost in these periods.")
		return nil
	}
	pa, pb := res.Compare.PeriodA, res.Compare.PeriodB
	// With missing days the totals do not compare, so the daily averages use the days with data only, as the UI does.
	partial := pa.DaysWithData < pa.DayCount || pb.DaysWithData < pb.DayCount
	// The usage and price split divides a change of the totals. So it shows only when both periods of the changes have
	// data on the same share of their days, as in the UI.
	ca, cb := res.Contributors.PeriodA, res.Contributors.PeriodB
	comparable := ca.DaysWithData*cb.DayCount == cb.DaysWithData*ca.DayCount
	if sameDays {
		fmt.Fprintln(out, reports.SameDaysNote(a, b, cb.DayCount))
	}
	for _, g := range res.Compare.Groups {
		v := g.Total
		fmt.Fprintf(out, "\n%s, %s: %s, then %s. Change %s%s.\n", g.Currency, g.CostKind, money(v.A), money(v.B), money(v.Change), changeRatio(v.A, v.RelativeChange))
		switch {
		case partial && g.DataDayAverages != nil:
			d := g.DataDayAverages
			fmt.Fprintf(out, "Each day with data: %s, then %s. Change %s%s.\n", money(d.A), money(d.B), money(d.Change), changeRatio(d.A, d.RelativeChange))
			// The averages do not include the provisional days (section 5.3.4, rule 8).
			switch days := pa.ProvisionalDays + pb.ProvisionalDays; {
			case days == 1:
				fmt.Fprintln(out, "The averages do not include the last day, which can still change.")
			case days > 1:
				fmt.Fprintf(out, "The averages do not include the last %d days, which can still change.\n", days)
			}
		case !partial && a.Days() != b.Days():
			fmt.Fprintf(out, "Each day: %s, then %s. Change %s%s.\n", money(v.DailyAverageA), money(v.DailyAverageB), money(v.DailyAverageChange),
				changeRatio(v.DailyAverageA, v.DailyAverageRelativeChange))
		}
		missingListNote(out, g.MissingListCostA, "The earlier period: ")
		missingListNote(out, g.MissingListCostB, "The later period: ")
		for _, cg := range res.Contributors.Groups {
			if cg.CostGroup == g.CostGroup {
				if err := printContributors(cmd, cg, ca.DaysWithData < ca.DayCount, comparable); err != nil {
					return err
				}
			}
		}
	}
	for _, n := range totalsNotes(res.Contributors.TotalsAccounts, changesA, changesB) {
		fmt.Fprintln(out, n)
	}
	if !comparable && len(res.Contributors.Groups) > 0 {
		fmt.Fprintln(out, "No usage and price split: the periods have data on different shares of their days.")
	}
	periodNote(out, pb)
	if pa.DaysWithData < pa.DayCount {
		fmt.Fprintf(out, "The earlier period has data on %d of %d days.\n", pa.DaysWithData, pa.DayCount)
	}
	return nil
}

// totalsNotes name the accounts whose changes show only their total, as in the report (section 5.3.3, rule 8).
func totalsNotes(accounts []analytics.TotalsAccount, a, b domain.Period) []string {
	out := make([]string, len(accounts))
	for i, t := range accounts {
		out[i] = reports.TotalsNote(t, reports.PeriodText(a), reports.PeriodText(b))
	}
	return out
}

// changeRatio shows the relative change in parentheses. Without an earlier amount there is no ratio, and a cost is new.
// An earlier amount below zero gives a percent with no clear meaning, so the line has no percent, as in the report.
func changeRatio(a domain.Money, ratio *domain.Decimal) string {
	if ratio != nil && a.Amount.Sign() > 0 {
		return " (" + percent(ratio) + ")"
	}
	if a.Amount.IsZero() {
		return " (new)"
	}
	return ""
}

// printContributors prints the largest changes. A value is "new" only when the
// earlier period has data on all its days, because a missing day can hide its cost.
func printContributors(cmd *cobra.Command, g analytics.ContributorsGroup, earlierPartial, withSplit bool) error {
	t := newTable(cmd.OutOrStdout())
	for _, c := range g.Contributors {
		label := reports.KeyText(c.Dimension, c.Key)
		if c.Status == analytics.ContributorNew && !earlierPartial {
			label = "New: " + label
		}
		split := ""
		if withSplit {
			split = splitText(c.Split)
		}
		fmt.Fprintf(t, "  %s %s\t%s\t%s\n", c.Dimension, label, money(c.Change), split)
	}
	if g.Rest != nil && g.Rest.Count > 0 {
		fmt.Fprintf(t, "  %d other values\t%s\t\n", g.Rest.Count, money(g.Rest.Change))
	}
	return t.Flush()
}

// splitText names the parts of a change. The sum of the parts is equal to the change.
func splitText(s analytics.PriceVolumeSplit) string {
	if !s.Available {
		if s.Reason == analytics.SplitUnitMismatch {
			return "No split: the unit of a SKU changed"
		}
		return "No split: " + reports.WithoutQuantityReason(s.Reason)
	}
	text := "Usage " + money(*s.Volume) + ", price " + money(*s.Price)
	if !s.NewOrRemoved.Amount.IsZero() {
		text += ", new or removed items " + money(*s.NewOrRemoved)
	}
	if s.WithoutQuantity != nil && !s.WithoutQuantity.Amount.IsZero() {
		text += ", without usage quantity " + money(*s.WithoutQuantity) + " (" + reports.WithoutQuantityReason(s.WithoutQuantityReason) + ")"
	}
	return text
}
