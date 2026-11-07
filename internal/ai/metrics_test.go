package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/ai/aitest"
	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// guidedResults asks a guided question and returns the tool results of its evidence bundle.
func guidedResults(t *testing.T, w *workspace, question string) (AnswerResult, []map[string]any) {
	t.Helper()
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	var results []map[string]any
	fake.Push(aitest.Step{Reply: func(body []byte) aitest.Step {
		for _, r := range aitest.Evidence(body)["evidence"].(map[string]any)["results"].([]any) {
			results = append(results, r.(map[string]any))
		}
		return aitest.Text(aitest.Answer("The tool has the data.", "F1"))
	}})
	res, job := w.ask(t, AskRequest{Question: question})
	if job.Status != domain.JobSucceeded {
		t.Fatalf("job %+v", job)
	}
	return res, results
}

func TestGuidedUnitCostQuestion(t *testing.T) {
	w := sampleWorkspace(t)
	res, results := guidedResults(t, w, "What is the cost per token?")
	if res.QuestionType != QuestionUnitCost || len(results) != 2 {
		t.Fatalf("got type %s with %d results", res.QuestionType, len(results))
	}
	for _, r := range results {
		args := r["arguments"].(map[string]any)
		if r["tool"] != "get_unit_cost" || args["driver"] != domain.MetricInferenceToks {
			t.Fatalf("got %v", r)
		}
	}
	rows := results[0]["result"].(map[string]any)["rows"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["scale"] != "per 1 million tokens" {
		t.Fatalf("got %v", results[0])
	}
}

func TestUnitCostQuestionWithNoSamplesNeedsNoModel(t *testing.T) {
	w := sampleWorkspace(t)
	if _, err := w.store.DB().Exec("DELETE FROM metric_sample WHERE metric_name = ?", domain.MetricInferenceReqs); err != nil {
		t.Fatal(err)
	}
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	before := len(fake.Requests())
	res, _ := w.ask(t, AskRequest{Question: "What is the cost per request?"})
	if res.Answer == nil || len(res.Answer.Unknowns) != 1 || res.Answer.Unknowns[0].Text != unitCostAnswer || len(fake.Requests()) != before {
		t.Fatalf("got %+v with %d requests", res, len(fake.Requests())-before)
	}
}

func TestGuidedSavingsQuestionHasTheRanges(t *testing.T) {
	w := sampleWorkspace(t)
	res, results := guidedResults(t, w, "How can I save money?")
	if res.QuestionType != QuestionSavings || len(results) != 1 || results[0]["tool"] != "list_findings" {
		t.Fatalf("got type %s with %v", res.QuestionType, results)
	}
	if results[0]["arguments"].(map[string]any)["with_savings"] != true {
		t.Fatalf("the question asks for all findings: %v", results[0]["arguments"])
	}
	// Only the findings with an estimate come, so the idle server in EUR is there too, below the anomalies in USD.
	rules := map[string]bool{}
	for _, f := range results[0]["result"].(map[string]any)["findings"].([]any) {
		row := f.(map[string]any)
		// The Kubernetes workload has the allocated cost as its baseline (section 5.5).
		source := "observed_unit_rate"
		if row["rule"] == "optimize.k8s_requests" {
			source = "allocated_cost"
		}
		if !strings.Contains(row["savings"].(string), "a month, expected") || row["price_source"] != source {
			t.Fatalf("got %v", row)
		}
		rules[row["rule"].(string)] = true
	}
	if !rules["optimize.idle_compute"] || !rules["optimize.inference_unit_cost"] || !rules["optimize.k8s_requests"] {
		t.Fatalf("got the rules %v", rules)
	}
	// Each finding shows its title as the Findings screen does, not with the resource IDs of the stand-in names.
	titles, err := w.ai.findingTitles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range res.Evidence {
		if e.FindingKey != "" && e.Label != titles[e.FindingKey] {
			t.Errorf("%s: got %q, want %q", e.ID, e.Label, titles[e.FindingKey])
		}
	}
}

// A tool call that returns no evidence rows, for example a unit cost of a month with no samples, adds no period to "Data used".
func TestDataUsedNeedsEvidenceRows(t *testing.T) {
	w := sampleWorkspace(t)
	res, results := guidedResults(t, w, "What is the cost per token in January 2026?")
	if len(results) != 2 || res.QuestionType != QuestionUnitCost {
		t.Fatalf("got %+v with %v", res, results)
	}
	if len(res.Periods) != 0 {
		t.Fatalf("the unit costs with no rows give the periods %v", res.Periods)
	}
}

// The savings formula reaches the model whole, with its lines joined, inside the limit of rule texts.
func TestSavingsFormulaGoesWhole(t *testing.T) {
	w := sampleWorkspace(t)
	titles, err := w.ai.findingTitles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var key string
	for k := range titles {
		if strings.HasPrefix(k, "optimize.log_retention.") {
			key = k
		}
	}
	fake := aitest.New(t)
	w.configure(t, fake, aitest.GuidedTest(), nil)
	fake.Push(aitest.Text(aitest.Answer("See F1.", "F1")))
	res, _ := w.ask(t, AskRequest{Question: "How did you estimate the savings?", FindingKey: key})
	var formula string
	for _, e := range res.Evidence {
		if strings.HasSuffix(e.Label, ": Savings formula") {
			formula = e.Value
		}
	}
	if len(formula) <= maxDataRunes || !strings.Contains(formula, " a month (observed, scaled to 30.44 days); avoidable_expected = ") || !strings.HasSuffix(formula, "(Logs kept for 7 days)") {
		t.Fatalf("got %q", formula)
	}
	if sent := allRequests(fake); !strings.Contains(sent, formula) {
		t.Fatalf("the model did not get the whole formula %q", formula)
	}
}

func TestToolModeCallsTheMetricsTools(t *testing.T) {
	w := sampleWorkspace(t)
	fake := aitest.New(t)
	w.configure(t, fake, aitest.PassingTest(), func(s *AssistantSettings) { s.ShareResourceIDs = true })
	period := `{"from":"2026-09-09","to":"2026-10-08"}`
	fake.Push(
		aitest.Calls(
			aitest.ToolCall{Name: "get_unit_cost", Arguments: `{"period":` + period + `,"driver":"inference_tokens"}`},
			aitest.ToolCall{Name: "get_metric_summary", Arguments: `{"resource":"i-web-2","metric":"cpu_utilization_pct","period":` + period + `}`},
			aitest.ToolCall{Name: "get_metric_summary", Arguments: `{"resource":"i-web-2","metric":"disk_io","period":` + period + `}`},
		),
		aitest.Text(aitest.Answer("The CPU p95 is low.", "E1")),
	)
	res, job := w.ask(t, AskRequest{Question: "Is i-web-2 too large?"})
	if job.Status != domain.JobSucceeded || res.Status != AnswerAnswered {
		t.Fatalf("job %+v result %+v", job, res)
	}
	reqs := fake.Requests()
	msgs := reqs[len(reqs)-1].Messages()
	results := map[string]map[string]any{}
	for _, m := range msgs {
		if m.Role == "tool" {
			var out map[string]any
			if err := json.Unmarshal([]byte(m.Content), &out); err != nil {
				t.Fatal(err)
			}
			results[m.ToolCallID] = out
		}
	}
	if rows := results["call_1"]["rows"].([]any); len(rows) != 1 || rows[0].(map[string]any)["unit_cost"] != "1.56 USD" {
		t.Fatalf("unit cost: got %v", results["call_1"])
	}
	// The evidence link of the unit cost opens the usage records of the resources with token samples, not all records.
	var req analytics.UnitCostRequest
	if err := json.Unmarshal(res.Evidence[0].QueryRef.Params, &req); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(req.Scope.Filters); !strings.Contains(got, "charge_category [usage]") || !strings.Contains(got, "endpoint/chat-prod") {
		t.Fatalf("the unit cost evidence has the scope %s", got)
	}
	if r := results["call_2"]; r["p95"] != "18 %" || r["id"] == nil {
		t.Fatalf("metric summary: got %v", r)
	}
	if r := results["call_3"]; !strings.Contains(r["error"].(string), "metric name") {
		t.Fatalf("an unknown metric: got %v", r)
	}
}

// With sharing off, a resource of get_metric_summary must be a known stand-in name.
func TestMetricSummaryNeedsAStandInName(t *testing.T) {
	w := sampleWorkspace(t)
	env := &toolEnv{engine: w.engine, findings: w.findings, set: DefaultSettings(), ev: newEvidenceIndex(nil)}
	red, err := newRedaction(context.Background(), w.store, env.set, false)
	if err != nil {
		t.Fatal(err)
	}
	env.red = red
	_, err = runMetricSummary(context.Background(), env, json.RawMessage(`{"resource":"i-web-2","metric":"cpu_utilization_pct","period":{"from":"2026-09-09","to":"2026-10-08"}}`))
	if err == nil || !strings.Contains(err.Error(), "stand-in name") {
		t.Fatalf("got %v", err)
	}
}
