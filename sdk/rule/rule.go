// Package rule is the Go SDK for the WASM rules of Cloud Cost Detective. Add it to the module of the rule:
//
//	go get github.com/PanGan21/cloud-cost-detective/sdk/rule
//
// A rule registers its function in init and has an empty main:
//
//	func init() { rule.Register(evaluate) }
//	func main() {}
//
// Build the module with Go 1.25 or later:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o rule.wasm .
//
// The ABI ccd-rule/1 in brief: the module exports memory, ccd_alloc, and ccd_evaluate. The tool writes the input
// JSON (Input) into the buffer that ccd_alloc gives, and calls ccd_evaluate. The module returns the result JSON
// (Result, or {"error": "<text>"}). The module can import only ccd.analytics_call, ccd.analytics_result, and the
// WASI functions. This package does these steps. The types of this file are the JSON of the ABI. They also compile
// on other systems, so go test can test the function of the rule.
//
// Limits: each evaluation has 10 seconds, at most 1,000 analytics calls, and at most 16 MB for each response.
//
// Context.Analytics calls the analytics functions of the tool. The request and the response of each function are
// the JSON bodies of POST /api/v1/query/<function> of the local API. The OpenAPI document of the server,
// /api/v1/openapi.json, gives their schemas.
package rule

import (
	"encoding/json"
	"errors"
)

// ABI is the name of the interface between the tool and the module.
const ABI = "ccd-rule/1"

// Input is what the tool gives the rule.
type Input struct {
	ABI    string `json:"abi"`
	RuleID string `json:"rule_id"`
	// ReferenceDate is the latest reference date of all accounts. Use the reference date of each account.
	ReferenceDate string    `json:"reference_date"`
	LookbackDays  int       `json:"lookback_days"`
	Accounts      []Account `json:"accounts"`
	// Params holds the value of each parameter of the rule as a decimal string, for example "80".
	Params    map[string]string `json:"params"`
	Available []string          `json:"available"`
}

// Account is the data of one billing account in one currency. Dates have the form 2026-10-31.
type Account struct {
	Provider         string   `json:"provider"`
	BillingAccountID string   `json:"billing_account_id"`
	Currency         string   `json:"currency"`
	FirstDate        string   `json:"first_date"`
	DataEndDate      string   `json:"data_end_date"`
	ReferenceDate    string   `json:"reference_date"`
	MissingDays      []string `json:"missing_days"`
	TotalsDays       []string `json:"totals_days"`
}

// Status is the status of a result.
type Status string

const (
	Evaluated        Status = "evaluated"
	NotEnoughHistory Status = "not_enough_history"
	MissingData      Status = "missing_data"
)

// Result is what the rule found. A status other than Evaluated needs a Reason.
type Result struct {
	Status              Status    `json:"status"`
	Reason              string    `json:"reason"`
	Notes               []string  `json:"notes"`
	HistoryDays         int       `json:"history_days"`
	RequiredHistoryDays int       `json:"required_history_days"`
	Findings            []Finding `json:"findings"`
}

// Finding is one finding. Its scope names exactly one provider, one billing account, and one currency.
type Finding struct {
	Scope Scope `json:"scope"`
	// EventStart and EventEnd are set for an event rule only.
	EventStart        *string     `json:"event_start"`
	EventEnd          *string     `json:"event_end"`
	Title             string      `json:"title"`
	Observation       Observation `json:"observation"`
	Why               string      `json:"why"`
	Evidence          []Evidence  `json:"evidence"`
	Impact            Money       `json:"impact"`
	ImpactLabel       ImpactLabel `json:"impact_label"`
	Confidence        Level       `json:"confidence"`
	ConfidenceReasons []string    `json:"confidence_reasons"`
	Risk              Level       `json:"risk"`
	RiskReasons       []string    `json:"risk_reasons"`
	MissingData       []string    `json:"missing_data"`
	NextSteps         NextSteps   `json:"next_steps"`
}

// ImpactLabel tells how to read the impact of a finding.
type ImpactLabel string

const (
	IfItContinues  ImpactLabel = "if_it_continues"
	OneTime        ImpactLabel = "one_time"
	AddedEachMonth ImpactLabel = "added_each_month"
	EachMonth      ImpactLabel = "each_month"
)

// Level is a confidence or a risk.
type Level string

const (
	High   Level = "high"
	Medium Level = "medium"
	Low    Level = "low"
)

// Scope selects the cost records of a finding.
type Scope struct {
	Filters    []Filter `json:"filters,omitempty"`
	CostKinds  []string `json:"cost_kinds,omitempty"`
	Currencies []string `json:"currencies,omitempty"`
}

// Filter selects the records whose value of a dimension is in Values, for example the dimension "provider".
type Filter struct {
	Dimension string   `json:"dimension"`
	Values    []string `json:"values,omitempty"`
	Missing   bool     `json:"missing,omitempty"`
	Exclude   bool     `json:"exclude,omitempty"`
}

// Observation is what the rule saw.
type Observation struct {
	Summary        string    `json:"summary"`
	Observed       Value     `json:"observed"`
	Baseline       *Value    `json:"baseline,omitempty"`
	Difference     *Value    `json:"difference,omitempty"`
	ChangeRatio    *string   `json:"change_ratio,omitempty"`
	Period         Period    `json:"period"`
	BaselinePeriod *Period   `json:"baseline_period,omitempty"`
	Method         string    `json:"method"`
	Chart          *QueryRef `json:"chart,omitempty"`
	ChartBaseline  *Money    `json:"chart_baseline,omitempty"`
}

// Value is an amount of money, a number with a unit, or a text.
type Value struct {
	Money  *Money  `json:"money,omitempty"`
	Number *string `json:"number,omitempty"`
	Unit   string  `json:"unit,omitempty"`
	Text   string  `json:"text,omitempty"`
}

// Money is a decimal amount, for example "12.5", and a currency code.
type Money struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

// Period is the days from From to To.
type Period struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Evidence is one fact that supports a finding. IDs are E1, E2, and so on.
type Evidence struct {
	ID           string    `json:"id"`
	Label        string    `json:"label"`
	Value        Value     `json:"value"`
	Previous     *Value    `json:"previous,omitempty"`
	QueryRef     *QueryRef `json:"query_ref,omitempty"`
	ValueIsTotal bool      `json:"value_is_total,omitempty"`
}

// QueryRef is an analytics function and its request, for example the records query of the evidence.
type QueryRef struct {
	Function string `json:"function"`
	Params   any    `json:"params"`
}

// NextSteps are the steps to investigate a finding and then to make the change.
type NextSteps struct {
	Investigate []string `json:"investigate"`
	Change      []string `json:"change"`
}

// Context lets the rule call the analytics functions of the tool.
type Context struct {
	call func(request []byte) []byte
}

// Analytics runs one analytics function. request and response are the JSON bodies of POST /query/<function>, or
// an empty request and the body of GET /coverage for "coverage". A request that is not valid gives an error.
func (c *Context) Analytics(function string, request, response any) error {
	req, err := json.Marshal(struct {
		Function string `json:"function"`
		Request  any    `json:"request"`
	}{function, request})
	if err != nil {
		return err
	}
	var res struct {
		Result json.RawMessage `json:"result"`
		Error  *string         `json:"error"`
	}
	if err := json.Unmarshal(c.call(req), &res); err != nil {
		return err
	}
	if res.Error != nil {
		return errors.New(*res.Error)
	}
	return json.Unmarshal(res.Result, response)
}

// Func is the function of a rule. An error becomes the result {"error": ...}.
type Func func(ctx *Context, in Input) (Result, error)

var registered Func

// Register sets the function of the rule. Call it in init.
func Register(f Func) { registered = f }

// evaluate runs the registered function with the input JSON and returns the result JSON.
func evaluate(input []byte, call func([]byte) []byte) []byte {
	var in Input
	if err := json.Unmarshal(input, &in); err != nil {
		return errorJSON("the input is not valid JSON")
	}
	if in.ABI != ABI {
		return errorJSON("the module needs the ABI " + ABI)
	}
	if registered == nil {
		return errorJSON("the module does not call rule.Register")
	}
	res, err := registered(&Context{call: call}, in)
	if err != nil {
		return errorJSON(err.Error())
	}
	out, err := json.Marshal(res)
	if err != nil {
		return errorJSON(err.Error())
	}
	return out
}

func errorJSON(text string) []byte {
	// A struct with one string field always marshals.
	out, _ := json.Marshal(struct {
		Error string `json:"error"`
	}{text})
	return out
}
