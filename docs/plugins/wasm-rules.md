# WASM rules

A WASM rule is a rule with its own logic. You write it in Go or in another language that compiles to WebAssembly (`wasm32-wasip1`). The tool runs the module in a sandbox with no file system, no network, and no environment variables. The rule reads the cost data only through the analytics functions of the tool.

Use a WASM rule when one SQL query cannot find the pattern. For a pattern that one query can find, a [YAML rule](yaml-rules.md) is simpler.

A WASM rule has two files in its folder:

- `plugin.yaml`: the manifest with the rule definition. The tool reads it with no code.
- `rule.wasm`: the module. It uses the interface `ccd-rule/1`.

## Tutorial: write a rule in Go

In this tutorial, you write a rule that finds accounts where one service has a large share of the cost. You build it with the Go SDK and test it on the sample data.

### Before you start

- Install Go 1.25 or later. TinyGo is not necessary.
- Install `ccd`, and make a test workspace with the sample data:

    ```bash
    ccd workspace create plugin-test
    ccd workspace use plugin-test
    ccd sample
    ```

### Step 1: make the module

```bash
mkdir service_share
cd service_share
go mod init example.com/service_share
go get github.com/PanGan21/cloud-cost-detective/sdk/rule
```

The SDK is the package `sdk/rule` of the main module. It has the same version as the tool.

### Step 2: write the rule

Make the file `main.go`:

```go title="service_share/main.go"
// Command service_share is a WASM rule. It finds accounts where one service has a large share of the cost.
package main

import (
	"fmt"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/sdk/rule"
)

func init() { rule.Register(evaluate) }

func main() {}

// breakdownRequest and breakdownResponse are the parts of POST /api/v1/query/breakdown that the rule uses.
type breakdownRequest struct {
	Scope     rule.Scope  `json:"scope"`
	Period    rule.Period `json:"period"`
	Dimension string      `json:"dimension"`
	TopN      int         `json:"top_n"`
}

type breakdownResponse struct {
	Groups []struct {
		Rows []struct {
			Key struct {
				Kind  string `json:"kind"`
				Value string `json:"value"`
			} `json:"key"`
			Amount rule.Money `json:"amount"`
			Share  string     `json:"share"`
		} `json:"rows"`
	} `json:"groups"`
}

func evaluate(ctx *rule.Context, in rule.Input) (rule.Result, error) {
	maxShare, err := strconv.ParseFloat(in.Params["max_share"], 64)
	if err != nil {
		return rule.Result{}, fmt.Errorf("max_share is not a number")
	}
	res := rule.Result{Status: rule.Evaluated, Notes: []string{}, Findings: []rule.Finding{}}
	for _, a := range in.Accounts {
		ref, err := time.Parse(time.DateOnly, a.ReferenceDate)
		if err != nil {
			return rule.Result{}, err
		}
		scope := rule.Scope{
			Filters: []rule.Filter{
				{Dimension: "provider", Values: []string{a.Provider}},
				{Dimension: "billing_account", Values: []string{a.BillingAccountID}},
			},
			Currencies: []string{a.Currency},
		}
		period := rule.Period{From: ref.AddDate(0, 0, -29).Format(time.DateOnly), To: a.ReferenceDate}
		req := breakdownRequest{Scope: scope, Period: period, Dimension: "service", TopN: 1}
		var out breakdownResponse
		if err := ctx.Analytics("breakdown", req, &out); err != nil {
			return rule.Result{}, err
		}
		for _, g := range out.Groups {
			for _, row := range g.Rows {
				share, err := strconv.ParseFloat(row.Share, 64)
				if row.Key.Kind != "value" || err != nil || share*100 < maxShare {
					continue
				}
				percent := strconv.FormatFloat(share*100, 'f', 1, 64)
				res.Findings = append(res.Findings, rule.Finding{
					Scope: scope,
					Title: row.Key.Value + " is " + percent + " % of the cost of " + a.BillingAccountID,
					Observation: rule.Observation{
						Summary:  row.Key.Value + " cost " + row.Amount.Amount + " " + row.Amount.Currency + " in the 30 days to " + a.ReferenceDate + ".",
						Observed: rule.Value{Number: &percent, Unit: "%"},
						Period:   period,
						Method:   "The share of the largest service in the last 30 days",
					},
					Why: "A large share of one service is the first place to look for savings.",
					Evidence: []rule.Evidence{{
						ID: "E1", Label: "Cost of " + row.Key.Value, Value: rule.Value{Money: &row.Amount},
						QueryRef: &rule.QueryRef{Function: "breakdown", Params: req},
					}},
					Impact:      rule.Money{Amount: "0", Currency: a.Currency},
					ImpactLabel: rule.EachMonth,
					Confidence:  rule.High,
					Risk:        rule.Low,
					NextSteps:   rule.NextSteps{Investigate: []string{"Break down the cost of " + row.Key.Value + " by resource."}},
				})
			}
		}
	}
	return res, nil
}
```

The parts of the code:

- `rule.Register` in `init` sets the function of the rule. `main` is empty.
- `in.Accounts` has one item for each billing account and currency. Use the reference date of each account for the period.
- `ctx.Analytics("breakdown", req, &out)` calls the analytics function `breakdown`. The request and the response are the JSON bodies of `POST /api/v1/query/breakdown` of the [local API](../reference/api.md).
- `in.Params` holds each limit as a decimal string, for example `"30"`.
- Each finding has a scope with exactly one provider, one billing account, and one currency.

### Step 3: write the manifest

Make the file `plugin.yaml` in the same folder:

```yaml title="service_share/plugin.yaml"
format: ccd-plugin/1
name: service_share
type: wasm_rule
version: 1.0.0
description: Finds accounts where one service has a large share of the cost.
module: rule.wasm
rule:
  name: Large service share
  description: Accounts where one service has a large share of the cost.
  kind: continuous
  requires: [cost_daily]
  min_history_days: 30
  params:
    - name: max_share
      label: Maximum share
      explanation: A smaller share of one service is normal.
      unit: percent
      default: 30
      min: 1
      max: 100
```

The keys of `rule` are the keys of a [YAML rule](yaml-rules.md#rule-keys), with no `window_days`, `query`, or `finding`. The module makes the findings.

### Step 4: build the module

```bash
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o rule.wasm .
```

The mode `c-shared` is necessary. It exports `_initialize`, so the module does not stop at the end of `main`.

### Step 5: install and enable the rule

Install the folder, not the `plugin.yaml` file. A WASM rule needs its module.

```bash
cd ..
ccd plugins install service_share
ccd plugins enable service_share
```

```text
Installed service_share 1.0.0 (WASM rule). Enable it with: ccd plugins enable service_share
Enable service_share?
Type: WASM rule
Version: 1.0.0
Fingerprint: ...
This rule runs in a sandbox. It can read your cost data but cannot send it anywhere.
Enable? [y/N] y
Enabled service_share. An analysis run starts now.
```

The install copies all files of the folder, also `main.go` and `go.mod`. A folder can have at most 200 files.

### Step 6: see the findings

```bash
ccd findings
```

```text
#   FINDING                                         IMPACT                 CONFIDENCE  CHANGE RISK  KEY
...
13  GPU Compute is 34.0 % of the cost of prod-main  +0.00 USD, each month  high        low          custom.service_share.239d669e8a7ee757
14  Kubernetes is 100.0 % of the cost of prod-eks   +0.00 USD, each month  high        low          custom.service_share.5695d115b4f038f6
18  Compute is 40.8 % of the cost of eu-prod        +0.00 EUR, each month  high        low          custom.service_share.d7adb2bf1f74f439
```

The rule gives no money impact, so the impact is 0. To change the limit, run `ccd rules set custom.service_share max_share 50`.

After each change of the code, build the module again. Then run `ccd plugins install --replace service_share` and enable the rule again. The new module has a new fingerprint.

### Test the rule

The types of `sdk/rule` also compile on your computer. Thus `go test` can test the functions of your rule that do not call the tool. To test the full rule with data, use a test workspace and `ccd analyze`. `ccd analyze` names a rule that failed, with the reason:

```text
Failed: Large service share (plugin service_share). The rule stopped with an error: max_share is not a number
```

The tool writes the last 4 KB of the standard error of the module to the server log at each failed run.

## Example

The repository has the example [weekend_cost](https://github.com/PanGan21/cloud-cost-detective/tree/master/examples/plugins/weekend_cost). It finds accounts whose weekend cost is close to the weekday cost. It uses the function `trend`. From the root of a clone of the repository:

```bash
mkdir weekend_cost
cp examples/plugins/weekend_cost/plugin.yaml weekend_cost/
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o weekend_cost/rule.wasm ./examples/plugins/weekend_cost
ccd plugins install weekend_cost
ccd plugins enable weekend_cost
```

On the sample data, it gives two findings, for example "Weekend cost of prod-main is 88.6 % of the weekday cost".

## The interface ccd-rule/1

You need this part only for a language other than Go, or to write the module with no SDK. The SDK does all these steps.

All numbers are 32-bit addresses and lengths in the linear memory of the module. All texts are UTF-8 JSON.

| Name | Direction | Signature | Job |
|---|---|---|---|
| `memory` | Export | | The linear memory. |
| `_initialize` | Export, optional | `() → ()` | Starts the language runtime. The tool calls it once after it makes the instance. |
| `ccd_alloc` | Export | `(size: i32) → i32` | Gives the address of a new buffer of `size` bytes. The module keeps the buffer until the next `ccd_alloc` or the end of `ccd_evaluate`. |
| `ccd_evaluate` | Export | `(input_len: i32) → i64` | Evaluates the rule. The input is in the buffer of the last `ccd_alloc`. The result is the address in the high 32 bits and the length in the low 32 bits of a JSON buffer. 0 means "no result". |
| `ccd.analytics_call` | Import | `(req_ptr: i32, req_len: i32) → i64` | Runs one analytics function. It returns the length of the response. The tool keeps the response. |
| `ccd.analytics_result` | Import | `(buf_ptr: i32, buf_len: i32) → i32` | Copies the kept response into the buffer of the module. It returns 0, or 1 when `buf_len` is not the length of the response. |

The module can import only these two functions and the functions of `wasi_snapshot_preview1`. The two imports never call into the module.

The call sequence:

1. The tool makes a new instance and calls `_initialize`.
2. The tool calls `ccd_alloc(n)` and writes the input JSON at the address.
3. The tool calls `ccd_evaluate(n)`. To read data, the module calls `analytics_call`, allocates a buffer of the returned length, and calls `analytics_result`.
4. The tool reads the result JSON and closes the instance.

### Input

```json
{
  "abi": "ccd-rule/1",
  "rule_id": "custom.weekend_cost",
  "reference_date": "2026-10-31",
  "lookback_days": 90,
  "accounts": [{"provider": "AWS", "billing_account_id": "111122223333", "currency": "USD",
                "first_date": "2026-01-01", "data_end_date": "2026-11-02", "reference_date": "2026-10-31",
                "missing_days": [], "totals_days": []}],
  "params": {"min_weekend_share": "80"},
  "available": ["cost_daily", "resource_id"]
}
```

- `reference_date` is the latest reference date of all accounts. Each account has its own `reference_date`. Days after it can still change in the bill, so a rule must not use them.
- `params` holds each limit as a decimal string.
- `available` lists the data needs that the workspace has.

### Analytics functions

The request of `analytics_call` is `{"function": "<name>", "request": {...}}`. The response is `{"result": {...}}` or `{"error": "<text>"}`. An error does not stop the rule.

| Function | Request and response |
|---|---|
| `summary` | `POST /api/v1/query/summary` |
| `breakdown` | `POST /api/v1/query/breakdown` |
| `trend` | `POST /api/v1/query/trend` |
| `compare` | `POST /api/v1/query/compare` |
| `contributors` | `POST /api/v1/query/contributors` |
| `records` | `POST /api/v1/query/records` |
| `unit_cost` | `POST /api/v1/query/unit-cost` |
| `metric_summary` | `POST /api/v1/query/metric-summary` |
| `metric_samples` | `POST /api/v1/query/metric-samples` |
| `metric_daily` | `POST /api/v1/query/metric-daily` |
| `inventory_records` | `POST /api/v1/query/inventory-records` |
| `coverage` | `GET /api/v1/coverage`. The request is `{}`. |

The [local API](../reference/api.md) gives the schema of each request and response. The tool checks each request like the API does. A request with a field that the schema does not have is an error.

The analytics functions also show the days after the reference date of an account. Use the reference date of each account, the same as a built-in rule.

### Result

```json
{
  "status": "evaluated",
  "reason": "",
  "notes": [],
  "history_days": 0,
  "required_history_days": 0,
  "findings": [{
    "scope": {"filters": [{"dimension": "provider", "values": ["AWS"]},
                          {"dimension": "billing_account", "values": ["111122223333"]}],
              "currencies": ["USD"]},
    "event_start": null, "event_end": null,
    "title": "Weekend cost of 111122223333 is 96.0 % of the weekday cost",
    "observation": {"summary": "...", "observed": {}, "period": {}, "method": "..."},
    "why": "...",
    "evidence": [{"id": "E1", "label": "...", "value": {}, "query_ref": {}, "value_is_total": true}],
    "impact": {"amount": "120.0000000000", "currency": "USD"},
    "impact_label": "each_month",
    "confidence": "medium", "confidence_reasons": [],
    "risk": "low", "risk_reasons": [],
    "missing_data": [],
    "next_steps": {"investigate": ["..."], "change": ["..."]}
  }]
}
```

- `status` is `evaluated`, `not_enough_history`, or `missing_data`. A status other than `evaluated` needs a `reason`.
- `impact_label` is `if_it_continues`, `one_time`, `added_each_month`, or `each_month`.
- An event rule (`kind: event`) gives `event_start` and `event_end` for each finding. A continuous rule gives none.
- The result can be `{"error": "<text>"}`. The rule then has the status "failed" with the text "The rule stopped with an error: <text>".

The tool checks the result. A result that fails a check makes the rule fail with a text such as "The rule gave a result that is not valid: finding 3 has no currency." The checks are:

- The JSON is at most 16 MB and has at most 1,000 findings.
- Each scope has exactly one provider, one billing account, and one currency.
- The impact is 0 or more, in the currency of the scope.
- Each evidence item has a unique ID of the form `E<n>`. Each query reference names an analytics function, and its `params` are a valid request of that function.
- Texts and scope values are at most 500 characters. Lists have at most 20 items.
- Each number of the impact, the observed value, and the evidence has an absolute value less than 10^28.
- No two findings have the same finding key.

The tool removes control characters from the texts before the checks. It rounds each number that is not money: a percent to 1 decimal place, another number to at most 2 decimal places.

## Limits of a run

| Limit | Value |
|---|---|
| Memory | 256 MB (4,096 pages of 64 KB) |
| Time of an evaluation | 10 seconds, with the analytics calls |
| Analytics calls | 1,000 for each evaluation |
| Response of an analytics call | 16 MB |
| Size of the module | 64 MB |

The module has no file system, no arguments, and no environment variables. The clocks and the random source give fixed values. Thus the same input always gives the same result. Standard output goes nowhere.

The install and the enable compile the module. A compile runs no code of the module. A module that imports another function is not valid, for example:

```text
rule.wasm imports env.http_get. A WASM rule can import only the functions of ccd-rule/1 and WASI.
```

| Cause | Reason in `ccd analyze` |
|---|---|
| The evaluation takes more than 10 seconds | "The rule took more than 10 seconds." |
| A trap or the memory limit | "The rule stopped with an error." |
| A result that is not valid | "The rule gave a result that is not valid: <check>." |
| More than 1,000 analytics calls | "The rule made more than 1,000 analytics calls." |
