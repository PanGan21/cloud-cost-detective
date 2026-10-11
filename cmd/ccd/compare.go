package main

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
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
				return compare(cmd, c, a, b, domain.Dimension(by), m)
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

func compare(cmd *cobra.Command, c *client, a, b domain.Period, by domain.Dimension, m domain.Measure) error {
	opts := analytics.QueryOptions{Measure: m}
	var res comparison
	if err := c.do(cmd.Context(), http.MethodPost, "/query/compare",
		analytics.CompareRequest{QueryOptions: opts, PeriodA: a, PeriodB: b, Dimension: by}, &res.Compare); err != nil {
		return err
	}
	if err := c.do(cmd.Context(), http.MethodPost, "/query/contributors",
		analytics.ContributorsRequest{QueryOptions: opts, PeriodA: a, PeriodB: b, Dimension: by, Limit: 10}, &res.Contributors); err != nil {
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
	for _, g := range res.Compare.Groups {
		v := g.Total
		fmt.Fprintf(out, "\n%s, %s: %s, then %s. Change %s (%s).\n", g.Currency, g.CostKind, money(v.A), money(v.B), money(v.Change), percent(v.RelativeChange))
		if a.Days() != b.Days() {
			fmt.Fprintf(out, "Each day: %s, then %s. Change %s.\n", money(v.DailyAverageA), money(v.DailyAverageB), money(v.DailyAverageChange))
		}
		for _, cg := range res.Contributors.Groups {
			if cg.CostGroup == g.CostGroup {
				if err := printContributors(cmd, cg); err != nil {
					return err
				}
			}
		}
	}
	periodNote(out, res.Compare.PeriodB)
	return nil
}

func printContributors(cmd *cobra.Command, g analytics.ContributorsGroup) error {
	t := newTable(cmd.OutOrStdout())
	for _, c := range g.Contributors {
		label := keyText(c.Key)
		if c.Status == analytics.ContributorNew {
			label = "New: " + label
		}
		fmt.Fprintf(t, "  %s %s\t%s\t%s\n", c.Dimension, label, money(c.Change), splitText(c.Split))
	}
	if g.Rest != nil && g.Rest.Count > 0 {
		fmt.Fprintf(t, "  %d other values\t%s\t\n", g.Rest.Count, money(g.Rest.Change))
	}
	return t.Flush()
}

func splitText(s analytics.PriceVolumeSplit) string {
	if !s.Available {
		if s.Reason == analytics.SplitUnitMismatch {
			return "No split: the unit of a SKU changed"
		}
		return "No split: no usage quantity in the file"
	}
	text := "Usage " + money(*s.Volume) + ", price " + money(*s.Price)
	if !s.NewOrRemoved.Amount.IsZero() {
		text += ", new or deleted items " + money(*s.NewOrRemoved)
	}
	return text
}
