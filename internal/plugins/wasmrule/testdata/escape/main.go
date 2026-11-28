// Command escape is a test WASM rule. The parameter mode selects an action that the sandbox must stop or make
// harmless. The rule gives what it saw as notes.
package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/sdk/rule"
)

func init() { rule.Register(evaluate) }

func main() {}

var keep [][]byte

func evaluate(ctx *rule.Context, in rule.Input) (rule.Result, error) {
	res := rule.Result{Status: rule.Evaluated}
	switch in.Params["mode"] {
	case "1":
		// The test gives the paths to read in the list of available data.
		for _, path := range append([]string{"/etc/hosts", "host.go"}, in.Available...) {
			_, err := os.ReadFile(path)
			res.Notes = append(res.Notes, fmt.Sprintf("read %s: %v", path, err))
		}
		_, err := os.ReadDir("/")
		res.Notes = append(res.Notes, fmt.Sprintf("list /: %v", err))
	case "2":
		res.Notes = []string{"HOME=" + os.Getenv("HOME"), "CCD_SECRET_AI_API_KEY=" + os.Getenv("CCD_SECRET_AI_API_KEY"),
			"environment=" + strconv.Itoa(len(os.Environ()))}
	case "3":
		res.Notes = []string{"now=" + time.Now().UTC().Format(time.RFC3339Nano), "random=" + strconv.FormatUint(rand.Uint64(), 10)}
	case "4":
		for {
		}
	case "5":
		for {
			keep = append(keep, make([]byte, 16<<20))
		}
	case "6":
		res.Findings = []rule.Finding{finding("E1", "summary")}
		res.Findings[0].Scope.Currencies = nil
	case "7":
		for i := range 1001 {
			f := finding("E1", "summary")
			f.Scope.Filters[1].Values = []string{"acct-" + strconv.Itoa(i)}
			res.Findings = append(res.Findings, f)
		}
	case "8":
		res.Findings = []rule.Finding{finding("E1", "no_such_function")}
	case "9":
		var out map[string]any
		for _, req := range []struct {
			function string
			request  any
		}{
			{"no_such_function", map[string]any{}},
			{"summary", map[string]any{"period": map[string]string{"from": "2026-09-30", "to": "2026-09-01"}}},
			{"summary", map[string]any{"period": map[string]string{"from": "2026-09-01", "to": "2026-09-30"}, "measure": "nope"}},
			{"summary", map[string]any{"period": map[string]string{"from": "2026-09-01", "to": "2026-09-30"}}},
			{"coverage", map[string]any{}},
		} {
			err := ctx.Analytics(req.function, req.request, &out)
			res.Notes = append(res.Notes, fmt.Sprintf("%s: %v", req.function, err))
		}
	case "10":
		return rule.Result{}, errors.New("the rule found no data")
	case "11":
		// An unknown function answers at once, so the limit of calls comes before the time limit on a slow computer.
		var out map[string]any
		for range 1001 {
			_ = ctx.Analytics("no_such_function", map[string]any{}, &out)
		}
	case "12":
		res.Findings = []rule.Finding{finding("E1", "summary")}
	case "13":
		fmt.Fprintln(os.Stderr, "the rule wrote this line")
		res.Findings = []rule.Finding{finding("E1", "summary")}
		res.Findings[0].Scope.Currencies = nil
	}
	return res, nil
}

// finding is a valid finding of the account acct-flat with one evidence item.
func finding(id, function string) rule.Finding {
	period := rule.Period{From: "2026-09-01", To: "2026-09-30"}
	amount := "1.00"
	return rule.Finding{
		Scope: rule.Scope{
			Filters: []rule.Filter{
				{Dimension: "provider", Values: []string{"Test Cloud"}},
				{Dimension: "billing_account", Values: []string{"acct-flat"}},
			},
			Currencies: []string{"USD"},
		},
		Title:       "Test finding",
		Observation: rule.Observation{Summary: "A test.", Observed: rule.Value{Number: &amount}, Period: period, Method: "Test"},
		Why:         "A test.",
		Evidence: []rule.Evidence{{ID: id, Label: "Test", Value: rule.Value{Number: &amount},
			QueryRef: &rule.QueryRef{Function: function, Params: map[string]any{"period": period}}}},
		Impact:      rule.Money{Amount: "1.00", Currency: "USD"},
		ImpactLabel: rule.EachMonth,
		Confidence:  rule.Low,
		Risk:        rule.Low,
		NextSteps:   rule.NextSteps{Investigate: []string{"Look."}, Change: []string{}},
	}
}
