// Command weekend_cost is the example WASM rule of section 5.11.8. It finds accounts whose average weekend day
// costs almost as much as the average weekday. Build it with:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o rule.wasm .
package main

import (
	"fmt"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/sdk/rule"
)

// days is the period of the rule: the 4 weeks that end at the reference date of the account.
const days = 28

func init() { rule.Register(evaluate) }

func main() {}

func evaluate(ctx *rule.Context, in rule.Input) (rule.Result, error) {
	minShare, err := strconv.ParseFloat(in.Params["min_weekend_share"], 64)
	if err != nil {
		return rule.Result{}, fmt.Errorf("min_weekend_share is not a number")
	}
	res := rule.Result{Status: rule.Evaluated, Notes: []string{}, Findings: []rule.Finding{}}
	for _, a := range in.Accounts {
		if a.ReferenceDate < a.FirstDate || daysBetween(a.FirstDate, a.ReferenceDate) < days {
			res.Notes = append(res.Notes, "The rule did not examine "+a.BillingAccountID+" in "+a.Currency+". It needs 28 days of data.")
			continue
		}
		f, ok, err := examine(ctx, a, minShare)
		if err != nil {
			return rule.Result{}, err
		}
		if ok {
			res.Findings = append(res.Findings, f)
		}
	}
	return res, nil
}

// trendRequest and trendResponse are the parts of the JSON of POST /query/trend that the rule uses.
type trendRequest struct {
	Scope  rule.Scope  `json:"scope"`
	Period rule.Period `json:"period"`
	Grain  string      `json:"grain"`
}

type trendResponse struct {
	Groups []struct {
		CostKind string `json:"cost_kind"`
		Series   []struct {
			Points []struct {
				Start  string     `json:"start"`
				Amount rule.Money `json:"amount"`
			} `json:"points"`
		} `json:"series"`
	} `json:"groups"`
}

// examine returns the finding of one account, and false when its weekend cost is lower than the limit.
func examine(ctx *rule.Context, a rule.Account, minShare float64) (rule.Finding, bool, error) {
	ref, err := time.Parse(time.DateOnly, a.ReferenceDate)
	if err != nil {
		return rule.Finding{}, false, err
	}
	period := rule.Period{From: ref.AddDate(0, 0, 1-days).Format(time.DateOnly), To: a.ReferenceDate}
	scope := rule.Scope{
		Filters: []rule.Filter{
			{Dimension: "provider", Values: []string{a.Provider}},
			{Dimension: "billing_account", Values: []string{a.BillingAccountID}},
		},
		Currencies: []string{a.Currency},
	}
	usage := scope
	usage.Filters = append(usage.Filters[:2:2], rule.Filter{Dimension: "charge_category", Values: []string{"usage"}})
	usage.CostKinds = []string{"actual", "estimated"}
	req := trendRequest{Scope: usage, Period: period, Grain: "day"}
	var trend trendResponse
	if err := ctx.Analytics("trend", req, &trend); err != nil {
		return rule.Finding{}, false, err
	}
	// Each point is one day. A trend has one point for each day of the period in each group.
	var weekend, weekday float64
	weekendDays, weekdays := map[string]bool{}, map[string]bool{}
	for _, g := range trend.Groups {
		for _, s := range g.Series {
			for _, p := range s.Points {
				day, err := time.Parse(time.DateOnly, p.Start)
				if err != nil {
					return rule.Finding{}, false, err
				}
				amount, err := strconv.ParseFloat(p.Amount.Amount, 64)
				if err != nil {
					return rule.Finding{}, false, err
				}
				if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
					weekend += amount
					weekendDays[p.Start] = true
				} else {
					weekday += amount
					weekdays[p.Start] = true
				}
			}
		}
	}
	if len(weekendDays) == 0 || len(weekdays) == 0 {
		return rule.Finding{}, false, nil
	}
	weekendAvg, weekdayAvg := weekend/float64(len(weekendDays)), weekday/float64(len(weekdays))
	if weekdayAvg <= 0 {
		return rule.Finding{}, false, nil
	}
	share := weekendAvg / weekdayAvg * 100
	if share < minShare {
		return rule.Finding{}, false, nil
	}
	return finding(a, scope, req, share, minShare, weekendAvg, weekdayAvg, ref), true, nil
}

// monthWeekendDays is the number of weekend days in a month of 30.44 days.
const monthWeekendDays = 30.44 * 2 / 7

func finding(a rule.Account, scope rule.Scope, trend trendRequest, share, minShare, weekendAvg, weekdayAvg float64, ref time.Time) rule.Finding {
	money := func(v float64) rule.Money {
		return rule.Money{Amount: strconv.FormatFloat(v, 'f', 2, 64), Currency: a.Currency}
	}
	shareText := strconv.FormatFloat(share, 'f', 1, 64)
	minShareText := strconv.FormatFloat(minShare, 'f', -1, 64)
	// The possible saving: the weekend cost above min_weekend_share of the weekday cost, for the weekend days of a month.
	saving := (weekendAvg - weekdayAvg*minShare/100) * monthWeekendDays
	records := &rule.QueryRef{Function: "records", Params: map[string]any{"scope": trend.Scope, "period": trend.Period}}
	weekendMoney, weekdayMoney := money(weekendAvg), money(weekdayAvg)
	return rule.Finding{
		Scope: scope,
		Title: "Weekend cost of " + a.BillingAccountID + " is " + shareText + " % of the weekday cost",
		Observation: rule.Observation{
			Summary: fmt.Sprintf("In the 4 weeks to %s, an average weekend day cost %s %s. An average weekday cost %s %s.",
				ref.Format("Jan 2, 2006"), weekendMoney.Amount, a.Currency, weekdayMoney.Amount, a.Currency),
			Observed: rule.Value{Number: &shareText, Unit: "%"},
			Period:   trend.Period,
			Method:   "Average daily cost on weekends compared with weekdays",
			Chart:    &rule.QueryRef{Function: "trend", Params: trend},
		},
		Why: "Resources for development and tests often run on weekends when nobody uses them.",
		Evidence: []rule.Evidence{
			{ID: "E1", Label: "Average weekend day", Value: rule.Value{Money: &weekendMoney}, QueryRef: records},
			{ID: "E2", Label: "Average weekday", Value: rule.Value{Money: &weekdayMoney}, QueryRef: records},
		},
		Impact:      money(saving),
		ImpactLabel: rule.EachMonth,
		Confidence:  rule.Medium,
		ConfidenceReasons: []string{
			"The rule uses the cost only. It does not know which resources must run on weekends.",
			"The impact is the possible saving: the weekend cost above " + minShareText + " % of the weekday cost, for the weekend days of a month.",
		},
		Risk:        rule.Low,
		RiskReasons: []string{"Production workloads can need the same capacity on weekends."},
		NextSteps: rule.NextSteps{
			Investigate: []string{"Find the resources whose cost does not decrease on weekends."},
			Change:      []string{"Stop development and test resources on weekends with a schedule."},
		},
	}
}

// daysBetween returns the number of days from the first date to the last date, both included.
func daysBetween(first, last string) int {
	a, errA := time.Parse(time.DateOnly, first)
	b, errB := time.Parse(time.DateOnly, last)
	if errA != nil || errB != nil {
		return 0
	}
	return int(b.Sub(a).Hours()/24) + 1
}
