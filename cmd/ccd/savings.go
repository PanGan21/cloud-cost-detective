package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/PanGan21/cloud-cost-detective/internal/api"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// rangeText shows a savings range with the minor units of its currency, for example "90.00–150.00 USD" (section 10.3).
func rangeText(low, high domain.Money) string {
	return domain.Grouped(low.Rounded().String(), "-") + "–" + money(high)
}

// impactText shows the impact of a finding in a list: the cost increase, or the savings range of an optimization finding.
func impactText(f api.FindingSummary) string {
	r := f.SavingsRange
	switch {
	case r == nil:
		return "+" + money(f.Impact) + ", " + impactWords[f.ImpactLabel]
	case r.Low == nil || r.High == nil:
		return savings.NotEstimatedText
	}
	return rangeText(*r.Low, *r.High) + " a month, potential"
}

// totalText is the potential savings total of one currency, for example "Potential savings: 430.00–780.00 USD a month.".
func totalText(t api.SavingsTotal) string {
	text := fmt.Sprintf("Potential savings: %s a month.", rangeText(t.Low, t.High))
	if t.FindingsCounted == 0 {
		text = fmt.Sprintf("Potential savings in %s: none estimated.", t.Currency)
	}
	switch t.NotEstimated {
	case 0:
	case 1:
		text += " 1 finding is not estimated."
	default:
		text += fmt.Sprintf(" %d findings are not estimated.", t.NotEstimated)
	}
	if t.Overlap {
		text += " " + savings.OverlapText
	}
	return text
}

var sourceWords = map[savings.Source]string{
	savings.SourceObserved: "Observed", savings.SourceUserSetting: "Your setting", savings.SourceDefault: "Default",
}

var priceWords = map[savings.PriceSource]string{
	savings.PriceObserved: "from your bill", savings.PriceUser: "your price", savings.PriceList: "list price in your bill",
}

// printSavings writes the savings range, the formula, the assumptions with their sources, and the measured savings.
func printSavings(out io.Writer, s api.Savings) {
	if s.Expected == nil {
		fmt.Fprintln(out, "\nSavings not estimated. The tool has no price data for this resource. Add a price with \"ccd prices add\" to get an estimate.")
		return
	}
	fmt.Fprintf(out, "\nPotential savings: %s a month, expected %s\n", rangeText(*s.Low, *s.High), money(*s.Expected))
	fmt.Fprintln(out, "\nHow we estimated this")
	for _, line := range strings.Split(s.Formula, "\n") {
		fmt.Fprintln(out, "  "+line)
	}
	fmt.Fprintln(out, "  Assumptions")
	t := newTable(out)
	for _, a := range s.Assumptions {
		fmt.Fprintf(t, "    %s\t%s\t%s\n", a.Text, savings.ValueText(a), sourceWords[a.Source])
	}
	_ = t.Flush()
	price := "Price: " + priceWords[s.PriceSource]
	switch {
	// The detail of the allocated cost starts with "Allocated cost of", so it goes alone.
	case s.PriceSource == savings.PriceAllocated:
		price = "Price: " + s.PriceSourceDetail
	case s.PriceSourceDetail != "":
		price += " (" + s.PriceSourceDetail + ")"
	}
	fmt.Fprintln(out, "  "+price)
	if m := s.Measured; m != nil {
		fmt.Fprintln(out, "\n"+measuredText(*m))
	}
}

// measuredText is the line of the measured savings of a resolved finding.
func measuredText(m api.MeasuredSavings) string {
	switch m.Status {
	case savings.MeasuredWaiting:
		return fmt.Sprintf("Measured savings need complete data up to %s.", m.NeedsDataTo.Time().Format("Jan 2, 2006"))
	case savings.MeasuredNotMeasurable:
		return "Not measurable: " + m.Reason
	}
	text := fmt.Sprintf("Measured savings: %s a month, measured. Confidence: %s.", money(*m.Value), m.Confidence)
	if m.ValuePerUnit != nil {
		text += fmt.Sprintf(" From the cost for each %s: %s a month. This value ignores the change in usage.", m.Unit, money(*m.ValuePerUnit))
	}
	for _, c := range m.Caveats {
		text += "\n- " + c
	}
	return text
}

func newPricesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prices [list|add|delete ID]",
		Short: "Show and change your unit prices for savings estimates",
		Long: "Show and change your unit prices. A savings estimate uses your price only when the bill has no unit rate.\n" +
			"Each change starts an analysis run.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return listPrices(cmd) },
	}
	cmd.AddCommand(&cobra.Command{
		Use: "list", Short: "List your prices", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return listPrices(cmd) },
	}, newPriceAddCommand(), &cobra.Command{
		Use: "delete ID", Short: "Delete a price", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withClient(cmd, func(c *client) error {
				var res api.PriceChange
				if err := c.do(cmd.Context(), http.MethodDelete, "/prices/"+url.PathEscape(args[0]), nil, &res); err != nil {
					return noPrice(err)
				}
				return priceDone(cmd, c, res, "Deleted the price.")
			})
		},
	})
	return cmd
}

func newPriceAddCommand() *cobra.Command {
	var req api.PriceRequest
	var amount, currency string
	cmd := &cobra.Command{
		Use:   "add --provider P --sku S --unit U --amount A --currency C [--region R] [--note N]",
		Short: "Add a price",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := domain.ParseDecimal(strings.TrimSpace(amount))
			if err != nil {
				return &exitError{code: exitUsage, err: errors.New("--amount must be a decimal number, for example 0.1150")}
			}
			c, err := domain.ParseCurrency(strings.ToUpper(strings.TrimSpace(currency)))
			if err != nil {
				return &exitError{code: exitUsage, err: errors.New("--currency must be an ISO 4217 code, for example USD")}
			}
			req.Amount = domain.Money{Amount: a, Currency: c}
			return withClient(cmd, func(c *client) error {
				var res api.PriceChange
				if err := c.do(cmd.Context(), http.MethodPost, "/prices", req, &res); err != nil {
					return samePrice(cmd, c, req, invalidAsUsage(err))
				}
				return priceDone(cmd, c, res, "Added the price "+res.Price.ID+".")
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Provider, "provider", "", "the cloud provider, as in the bill")
	f.StringVar(&req.SKUOrType, "sku", "", "the SKU ID or the instance type, for example vm-standard-2")
	f.StringVar(&req.Unit, "unit", "", "the consumed unit, for example Hours")
	f.StringVar(&amount, "amount", "", "the price for each unit, for example 0.1150")
	f.StringVar(&currency, "currency", "", "the ISO 4217 currency code, for example USD")
	f.StringVar(&req.RegionID, "region", "", "the region; empty for all regions")
	f.StringVar(&req.Note, "note", "", "a note")
	for _, name := range []string{"provider", "sku", "unit", "amount", "currency"} {
		_ = cmd.MarkFlagRequired(name)
	}
	return cmd
}

// priceDone prints the result of a change and waits for the analysis run that it started.
func priceDone(cmd *cobra.Command, c *client, res api.PriceChange, text string) error {
	if res.Job != nil {
		if _, err := c.wait(cmd, *res.Job); err != nil {
			return err
		}
	}
	if flagJSON(cmd) {
		return printJSON(cmd, res)
	}
	fmt.Fprintln(cmd.OutOrStdout(), text)
	return nil
}

func listPrices(cmd *cobra.Command) error {
	return withClient(cmd, func(c *client) error {
		var list api.PriceList
		if err := c.do(cmd.Context(), http.MethodGet, "/prices", nil, &list); err != nil {
			return err
		}
		if flagJSON(cmd) {
			return printJSON(cmd, list)
		}
		out := cmd.OutOrStdout()
		if len(list.Prices) == 0 {
			fmt.Fprintln(out, "No prices yet. Add a price when a finding says that savings are not estimated.")
			return nil
		}
		t := newTable(out)
		fmt.Fprintln(t, "ID\tPROVIDER\tSKU OR TYPE\tREGION\tUNIT\tAMOUNT\tNOTE")
		for _, p := range list.Prices {
			region := p.RegionID
			if region == "" {
				region = "all"
			}
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s %s\t%s\n", p.ID, p.Provider, p.SKUOrType, region, p.Unit,
				priceText(p.Amount), p.Amount.Currency, p.Note)
		}
		return t.Flush()
	})
}

// priceText shows a price for each unit with 2 more decimal places than its currency, the same as the finding pages, for example "0.1150".
func priceText(m domain.Money) string {
	return domain.Grouped(m.Amount.Round(m.Currency.MinorUnits()+2).String(), "-")
}

// samePrice gives the error of a second price with the same key the fix of the CLI, with the ID of the price that exists.
// It is a usage error, the same as the other errors of the values of a price.
func samePrice(cmd *cobra.Command, c *client, req api.PriceRequest, err error) error {
	var e *apiError
	if !errors.As(err, &e) || e.problem.Status != http.StatusConflict {
		return err
	}
	text := `A price with this provider, SKU or type, region, unit, and currency exists. Run "ccd prices list" to see its ID. Delete it with "ccd prices delete ID", then add it again`
	var list api.PriceList
	if c.do(cmd.Context(), http.MethodGet, "/prices", nil, &list) == nil {
		key := func(p api.Price) savings.Price {
			return savings.Price{Provider: p.Provider, SKUOrType: p.SKUOrType, Region: p.RegionID, Unit: p.Unit, Amount: p.Amount}
		}
		mine := key(api.Price{Provider: req.Provider, SKUOrType: req.SKUOrType, RegionID: req.RegionID, Unit: req.Unit, Amount: req.Amount})
		for _, p := range list.Prices {
			if savings.SameKey(key(p), mine) {
				text = fmt.Sprintf(`A price with this provider, SKU or type, region, unit, and currency exists. Delete it with "ccd prices delete %s", then add it again`, p.ID)
			}
		}
	}
	return &exitError{code: exitUsage, err: errors.New(text)}
}

// noPrice gives the error of a price ID that names no price the fix of the CLI.
func noPrice(err error) error {
	var e *apiError
	if errors.As(err, &e) && e.problem.Status == http.StatusNotFound {
		return &exitError{code: exitUsage, err: errors.New(`This price does not exist. Run "ccd prices list" to see the IDs`)}
	}
	return err
}
