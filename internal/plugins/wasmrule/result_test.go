package wasmrule

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// validFinding returns the JSON of a valid finding of a continuous rule as a map, so that a test can change it.
func validFinding() map[string]any {
	return map[string]any{
		"scope": map[string]any{
			"filters": []any{
				map[string]any{"dimension": "provider", "values": []any{"AWS"}},
				map[string]any{"dimension": "billing_account", "values": []any{"111122223333"}},
			},
			"currencies": []any{"USD"},
		},
		"event_start": nil, "event_end": nil,
		"title": "Weekend cost is high",
		"observation": map[string]any{
			"summary": "A summary.", "observed": map[string]any{"number": "96"},
			"period": map[string]any{"from": "2026-10-01", "to": "2026-10-28"}, "method": "A method.",
		},
		"why": "A reason.",
		"evidence": []any{map[string]any{
			"id": "E1", "label": "Weekend cost", "value": map[string]any{"number": "96"},
			"query_ref": map[string]any{"function": "records", "params": map[string]any{"period": map[string]any{"from": "2026-10-01", "to": "2026-10-28"}}},
		}},
		"impact":       map[string]any{"amount": "120.00", "currency": "USD"},
		"impact_label": "each_month",
		"confidence":   "medium", "confidence_reasons": []any{},
		"risk": "low", "risk_reasons": []any{},
		"missing_data": []any{},
		"next_steps":   map[string]any{"investigate": []any{"Look."}, "change": []any{"Change."}},
	}
}

func resultJSON(t *testing.T, findings ...map[string]any) map[string]any {
	t.Helper()
	list := make([]any, len(findings))
	for i, f := range findings {
		list[i] = f
	}
	return map[string]any{"status": "evaluated", "reason": "", "notes": []any{}, "history_days": 0, "required_history_days": 0, "findings": list}
}

func parse(t *testing.T, v any, kind domain.RuleKind) (string, error) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	_, err = parseResult(b, "custom.weekend_cost", kind)
	var f *failure
	if errors.As(err, &f) {
		return f.Reason, nil
	}
	return "", err
}

func TestFailedCheckSaysItsReasonOnce(t *testing.T) {
	f := validFinding()
	delete(f["scope"].(map[string]any), "currencies")
	b, err := json.Marshal(resultJSON(t, f))
	if err != nil {
		t.Fatal(err)
	}
	_, err = parseResult(b, "custom.weekend_cost", domain.RuleContinuous)
	want := "The rule gave a result that is not valid: finding 1 has no currency."
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %q", err, want)
	}
}

func TestResultChecks(t *testing.T) {
	invalid := "The rule gave a result that is not valid: "
	for _, tc := range []struct {
		name   string
		change func(r, f map[string]any)
		kind   domain.RuleKind
		want   string
	}{
		{"valid", func(r, f map[string]any) {}, domain.RuleContinuous, ""},
		{"unknown key", func(r, f map[string]any) { r["extra"] = 1 }, domain.RuleContinuous, invalid + "the JSON does not match ccd-rule/1."},
		{"status", func(r, f map[string]any) { r["status"] = "turned_off" }, domain.RuleContinuous,
			invalid + "the status must be evaluated, not_enough_history, or missing_data."},
		{"no reason", func(r, f map[string]any) { r["status"], r["findings"] = "missing_data", []any{} }, domain.RuleContinuous,
			invalid + "the status missing_data has no reason."},
		{"no currency", func(r, f map[string]any) { delete(f["scope"].(map[string]any), "currencies") }, domain.RuleContinuous,
			invalid + "finding 1 has no currency."},
		{"two currencies", func(r, f map[string]any) { f["scope"].(map[string]any)["currencies"] = []any{"USD", "EUR"} }, domain.RuleContinuous,
			invalid + "finding 1 has more than one currency."},
		{"no account", func(r, f map[string]any) { f["scope"].(map[string]any)["filters"] = []any{} }, domain.RuleContinuous,
			invalid + "finding 1 must have one provider and one billing account."},
		{"event dates of a continuous rule", func(r, f map[string]any) { f["event_start"], f["event_end"] = "2026-10-01", "2026-10-02" },
			domain.RuleContinuous, invalid + "finding 1 has event dates, but the rule is continuous."},
		{"no event dates", func(r, f map[string]any) {}, domain.RuleEvent, invalid + "finding 1 has no event_start or event_end."},
		{"negative impact", func(r, f map[string]any) { f["impact"] = map[string]any{"amount": "-1", "currency": "USD"} },
			domain.RuleContinuous, invalid + "finding 1 has an impact below 0."},
		{"impact currency", func(r, f map[string]any) { f["impact"] = map[string]any{"amount": "1", "currency": "EUR"} },
			domain.RuleContinuous, invalid + "finding 1 has an impact in another currency than its scope."},
		{"savings label", func(r, f map[string]any) { f["impact_label"] = "potential_savings" }, domain.RuleContinuous,
			invalid + "finding 1 has no valid impact_label."},
		{"evidence ID", func(r, f map[string]any) { f["evidence"].([]any)[0].(map[string]any)["id"] = "X1" }, domain.RuleContinuous,
			invalid + "finding 1 has an evidence ID that is not E1, E2, and so on, or that is not unique."},
		{"query params", func(r, f map[string]any) {
			f["evidence"].([]any)[0].(map[string]any)["query_ref"] = map[string]any{"function": "records", "params": map[string]any{"periods": 1}}
		}, domain.RuleContinuous, invalid + "finding 1 has evidence with a query that is not valid."},
		{"long text", func(r, f map[string]any) { f["why"] = strings.Repeat("a", 501) }, domain.RuleContinuous,
			invalid + "finding 1 has a text longer than 500 characters."},
		{"long scope value", func(r, f map[string]any) {
			f["scope"].(map[string]any)["filters"].([]any)[1].(map[string]any)["values"] = []any{strings.Repeat("a", 501)}
		}, domain.RuleContinuous, invalid + "finding 1 has a scope value longer than 500 characters."},
		{"large impact", func(r, f map[string]any) {
			f["impact"] = map[string]any{"amount": "1" + strings.Repeat("0", 28), "currency": "USD"}
		},
			domain.RuleContinuous, invalid + "finding 1 has a number that is too large."},
		{"large evidence", func(r, f map[string]any) {
			f["evidence"].([]any)[0].(map[string]any)["value"] = map[string]any{"number": "-1" + strings.Repeat("0", 30)}
		}, domain.RuleContinuous, invalid + "finding 1 has a number that is too large."},
		{"long list", func(r, f map[string]any) { f["risk_reasons"] = make([]any, 21) }, domain.RuleContinuous,
			invalid + "finding 1 has a list with more than 20 items."},
		{"same scope", func(r, f map[string]any) { r["findings"] = []any{f, f} }, domain.RuleContinuous,
			invalid + "finding 2 has the same scope as finding 1."},
		{"error", func(r, f map[string]any) { r["error"] = strings.Repeat("é", 301) }, domain.RuleContinuous,
			"The rule stopped with an error: " + strings.Repeat("é", 300)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := validFinding()
			r := resultJSON(t, f)
			tc.change(r, f)
			got, err := parse(t, r, tc.kind)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResultFields(t *testing.T) {
	f := validFinding()
	f["event_start"], f["event_end"] = "2026-10-01", "2026-10-03"
	b, err := json.Marshal(resultJSON(t, f))
	if err != nil {
		t.Fatal(err)
	}
	res, err := parseResult(b, "custom.weekend_cost", domain.RuleEvent)
	if err != nil {
		t.Fatal(err)
	}
	got := res.Findings[0]
	if res.Status != domain.RuleEvaluated || got.WhyItMatters != "A reason." || got.EventStart.String() != "2026-10-01" ||
		got.Impact.Amount.String() != "120.00" || got.Evidence[0].QueryRef.Function != domain.QueryRecords {
		t.Errorf("got %+v", res)
	}
}

// The numbers of the evidence show as in the UI: a percent with 1 decimal place, another number with 2.
func TestResultRoundsNumbers(t *testing.T) {
	f := validFinding()
	f["evidence"] = []any{
		map[string]any{"id": "E1", "label": "Share", "value": map[string]any{"number": "88.6237", "unit": "%"}},
		map[string]any{"id": "E2", "label": "Size", "value": map[string]any{"number": "12.3456", "unit": "GB"}},
	}
	b, err := json.Marshal(resultJSON(t, f))
	if err != nil {
		t.Fatal(err)
	}
	res, err := parseResult(b, "custom.weekend_cost", domain.RuleContinuous)
	if err != nil {
		t.Fatal(err)
	}
	e := res.Findings[0].Evidence
	if e[0].Value.Number.String() != "88.6" || e[1].Value.Number.String() != "12.35" {
		t.Errorf("got %s and %s", e[0].Value.Number, e[1].Value.Number)
	}
}

func TestResultTextsLoseControlCharacters(t *testing.T) {
	f := validFinding()
	f["title"] = "Weekend\x1b[2J cost​ is high"
	f["next_steps"] = map[string]any{"investigate": []any{"Look\x07."}, "change": []any{}}
	f["evidence"].([]any)[0].(map[string]any)["value"] = map[string]any{"text": "vol\x1b]0;x\x07-1"}
	f["scope"].(map[string]any)["filters"] = append(f["scope"].(map[string]any)["filters"].([]any),
		map[string]any{"dimension": "service", "values": []any{"\x1b[2J\u202eEC2\x07"}})
	b, err := json.Marshal(resultJSON(t, f))
	if err != nil {
		t.Fatal(err)
	}
	res, err := parseResult(b, "custom.weekend_cost", domain.RuleContinuous)
	if err != nil {
		t.Fatal(err)
	}
	got := res.Findings[0]
	if got.Title != "Weekend[2J cost is high" || got.NextSteps.Investigate[0] != "Look." || got.Evidence[0].Value.Text != "vol]0;x-1" {
		t.Errorf("got %q, %q, %q", got.Title, got.NextSteps.Investigate[0], got.Evidence[0].Value.Text)
	}
	if v := got.Scope.Filters[2].Values[0]; v != "[2JEC2" {
		t.Errorf("scope value %q", v)
	}
	f["title"] = "\x1b​"
	if reason, _ := parse(t, resultJSON(t, f), domain.RuleContinuous); reason != invalidPrefix+"finding 1 has no title." {
		t.Errorf("a title of only control characters: got %q", reason)
	}
}
