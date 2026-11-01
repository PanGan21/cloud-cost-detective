package ai

import (
	"context"
	"strings"
	"testing"
	"unicode"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/redact"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func testValidator(t *testing.T, evidence string) *validator {
	t.Helper()
	w := newWorkspace(t)
	r := redact.New(storage.Identifiers{Accounts: []string{"prod-main"}, ResourceNames: map[string]string{}})
	r.Scan("prod-main")
	if err := r.Assign(context.Background(), w.store, true); err != nil {
		t.Fatal(err)
	}
	v, err := newValidator([]string{evidence}, map[string]bool{"E1": true, "E2": true, "F1": true}, r)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestNumberValidation(t *testing.T) {
	v := testValidator(t, `{"question":"Was it 777.00 USD?","rows":[
		{"id":"E1","key":"Object Storage 2024","amount":"1234.56 USD","share":"40.7 %","records":1520},
		{"id":"E2","key":"m5.2xlarge","amount":"-10.58 EUR","change_percent":"-2.8 %"},
		{"id":"E3","key":"Gadget 2.0 for 888 USD","amount":"5.00 USD"}],
		"error":"The value 555.55 USD is not valid."}`)
	cases := []struct {
		text   string
		marked []string
	}{
		{"Cost rose 1,234.56 USD (+40.7 %).", nil},
		{"Cost rose 1234.6 USD, about 41 %.", nil},
		{"Cost rose 1,235 USD.", nil},
		{"It fell 10.58 EUR, or −2.8 %.", nil},
		{"It fell 10.58 USD.", []string{"10.58 USD"}},
		{"The share is 40.7 USD.", []string{"40.7 USD"}},
		{"The share is 1234.56 %.", []string{"1234.56 %"}},
		{"There were 1,520 records.", nil},
		{"There were 1,521 records and 999 more.", []string{"1,521", "999"}},
		{"Was it 777.00 USD?", []string{"777.00 USD"}},
		{"See E1 and F1 for account-1 in September 2026, from 2026-09-01 to Sep 30, 2026.", nil},
		{"It grew for 3 weeks over 12 days.", nil},
		{"The instance m5.2xlarge and Object Storage 2024 changed.", nil},
		{"Use $1,234.56 now.", nil},
		{"Pay 5.00 EUR.", []string{"5.00 EUR"}},
		{"Gadget 2.0 for 888 USD costs 5.00 USD.", []string{"888 USD"}},
		{"The tool said 555.55 USD.", []string{"555.55 USD"}},
		{"It changed by +10.58 EUR.", []string{"+10.58 EUR"}},
		{"It changed by -10.58 EUR, or −2.8 %, or +2.8 %.", []string{"+2.8 %"}},
		{"Bell \x07and \x1b[31mred\x1b[0m 1234.56 USD.", nil},
		{"Unknown account-9 and known account-1.", []string{"account-9"}},
	}
	for _, c := range cases {
		val := Validation{}
		got := v.text(c.text, &val)
		var marked []string
		for _, p := range got.Parts {
			if p.NotInEvidence {
				marked = append(marked, p.Text)
			}
		}
		if strings.Join(marked, "|") != strings.Join(c.marked, "|") {
			t.Errorf("%q: marked %q, want %q", c.text, marked, c.marked)
		}
		var joined strings.Builder
		for _, p := range got.Parts {
			joined.WriteString(p.Text)
		}
		if joined.String() != got.Text || strings.ContainsFunc(got.Text, unicode.IsControl) {
			t.Errorf("%q: the parts give %q, the text %q", c.text, joined.String(), got.Text)
		}
	}
}

func TestAnswerSchemaAndLimits(t *testing.T) {
	for _, bad := range []string{"", "text", "[1,2]", `{"other":[]}`, `{"facts":"x"}`, `{"facts":[{"evidence":["E1"]}]}`, `{"facts":[{"text":""}]}`, `{"facts":[]} extra`} {
		if _, err := parseAnswer(bad); err == nil {
			t.Errorf("%q: no schema error", bad)
		}
	}
	long := strings.Repeat("a", 500)
	items := make([]string, 12)
	for i := range items {
		items[i] = `"step"`
	}
	raw, err := parseAnswer("```json\n" + `{"facts":[{"text":"` + long + `","evidence":["[e1]","E1"]},{"text":"none","evidence":[]},{"text":"bad","evidence":["E1","E7"]}],` +
		`"possible_causes":[{"text":"cause","evidence":["E2","E9"],"test":"test it"}],"unknowns":[{"text":"u"}],"next_steps":[` + strings.Join(items, ",") + `]}` + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	v := testValidator(t, `{}`)
	a, val := v.validate(raw)
	if len(a.Facts) != 1 || val.LeftOut != 2 || len([]rune(a.Facts[0].Text)) != maxTextRunes || strings.Join(a.Facts[0].Evidence, ",") != "E1" {
		t.Fatalf("facts %+v, left out %d", a.Facts, val.LeftOut)
	}
	if strings.Join(a.PossibleCauses[0].Evidence, ",") != "E2" || a.PossibleCauses[0].Test.Text != "test it" {
		t.Fatalf("got %+v", a.PossibleCauses)
	}
	if len(a.NextSteps) != maxListItems || a.Unknowns[0].Text != "u" {
		t.Fatalf("got %d next steps, unknowns %+v", len(a.NextSteps), a.Unknowns)
	}
}

func TestClassifier(t *testing.T) {
	cases := map[string]QuestionType{
		"Why did spending increase this month?":    QuestionIncrease,
		"Which services explain the change?":       QuestionIncrease,
		"Why did spending change last month?":      QuestionIncrease,
		"What should I look at first?":             QuestionPriority,
		"Which finding is the top priority?":       QuestionPriority,
		"What should I check?":                     QuestionPriority,
		"Where should I start with savings?":       QuestionSavings,
		"Which month was the first with GPU cost?": QuestionBreakdown,
		"How much should I budget?":                QuestionGeneral,
		"What data is missing?":                    QuestionMissingData,
		"How can I save money?":                    QuestionSavings,
		"Show me the savings":                      QuestionSavings,
		"What is the cost per request?":            QuestionUnitCost,
		"What do tokens cost?":                     QuestionUnitCost,
		"Did the token cost rise?":                 QuestionUnitCost,
		"What is the price of a million tokens?":   QuestionUnitCost,
		"What is the cost of a request?":           QuestionUnitCost,
		"Tell me about my bill":                    QuestionGeneral,
		"Does support cost much?":                  QuestionGeneral,
		"Where does the money go?":                 QuestionBreakdown,
		"Did costs rise because of the spikes?":    QuestionIncrease,
	}
	for q, want := range cases {
		if got := classify(q, ""); got != want {
			t.Errorf("%q: got %s, want %s", q, got, want)
		}
	}
	for q, want := range map[string]string{
		"What do tokens cost?": domain.MetricInferenceToks, "What does a million tokens cost?": domain.MetricInferenceToks,
		"What is the cost of a request?": domain.MetricInferenceReqs,
	} {
		if got := unitDriver(strings.ToLower(q)); got != want {
			t.Errorf("%q: driver %s, want %s", q, got, want)
		}
	}
	if classify("What should I save?", "anomaly.spike.0123456789abcdef") != QuestionFinding {
		t.Error("a question on a finding page is not a finding question")
	}
}

func TestStripFence(t *testing.T) {
	for in, want := range map[string]string{
		"```json\n{\"a\":1}\n```": `{"a":1}`,
		"```\n{\"a\":1}```":       `{"a":1}`,
		"```{\"a\":1}```":         `{"a":1}`,
		`{"a":1}`:                 `{"a":1}`,
	} {
		if got := stripFence(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

func TestReportTextHasNoIDsAndMarksWholeTokens(t *testing.T) {
	labels := map[string]string{"E1": "Net cost, Sep 2026", "E5": "Total cost, Aug 2026", "F1": "Idle disk"}
	for in, want := range map[string]string{
		"Cost rose 10.00 USD [E2].":                 "Cost rose 10.00 USD.",
		"Cost rose (E2, E3).":                       "Cost rose.",
		"Storage grew (see E1 and E4), mostly logs": "Storage grew, mostly logs",
		"Storage grew (evidence: E1; finding F1).":  "Storage grew.",
		"The value of E1 is 10.00 USD.":             `The value of "Net cost, Sep 2026" is 10.00 USD.`,
		"Another part of the change is in E5.":      `Another part of the change is in "Total cost, Aug 2026".`,
		"E1 shows it":                               `"Net cost, Sep 2026" shows it`,
		"Cost rose, see finding F1.":                `Cost rose, see finding "Idle disk".`,
		"The E2 instances cost more.":               "The E2 instances cost more.",
		"The EUR total rose.":                       "The EUR total rose.",
	} {
		if got := withoutIDs(in, labels); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	v := testValidator(t, `{"rows":[{"id":"E1","amount":"5.00 USD"}]}`)
	got := v.text("It rose +99 % and 7.77 USD.", &Validation{}).Plain()
	if got != "It rose +99 % (not in evidence) and 7.77 USD (not in evidence)." {
		t.Fatalf("got %q", got)
	}
}

func TestConsentTexts(t *testing.T) {
	one := describe(guidedResult{Tool: "get_summary", Result: map[string]any{"rows": []map[string]any{{}}}})
	if one != "Cost totals for each currency (1 row)" {
		t.Fatalf("got %q", one)
	}
	if got := describe(guidedResult{Tool: "get_breakdown", Result: map[string]any{"dimension": "billing_account", "rows": []map[string]any{{}, {}}}}); got != "Totals, not single records, by billing account (2 rows)" {
		t.Fatalf("got %q", got)
	}
	for _, tl := range tools {
		if tl.label == "" {
			t.Fatalf("the tool %s has no label", tl.name)
		}
	}
}

func TestPlainEvidenceDates(t *testing.T) {
	for p, want := range map[domain.Period]string{
		{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}: "Sep 1 to 30, 2026",
		{From: domain.MustDate("2026-08-25"), To: domain.MustDate("2026-09-07")}: "Aug 25 to Sep 7, 2026",
		{From: domain.MustDate("2025-12-01"), To: domain.MustDate("2026-01-31")}: "Dec 1, 2025 to Jan 31, 2026",
		{From: domain.MustDate("2026-09-03"), To: domain.MustDate("2026-09-03")}: "Sep 3, 2026",
	} {
		if got := days(p); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if got := "Compute, " + days(domain.Period{From: domain.MustDate("2026-09-01"), To: domain.MustDate("2026-09-30")}) + in(analytics.CostGroup{Currency: "EUR", CostKind: domain.CostKindActual}); got != "Compute, Sep 1 to 30, 2026, in EUR" {
		t.Fatalf("got %q", got)
	}
}

// The AI paragraph of a report uses the true minus sign, as the rest of the report does.
func TestReportParagraphUsesTheMinusSign(t *testing.T) {
	text := "Cost fell -10.58 EUR (-2.8 %) on 2026-09-30 in account-1."
	r := AnswerResult{Answer: &Answer{Facts: []AnswerFact{{AnswerText: AnswerText{Text: text, Parts: []TextPart{{Text: text}}}}}}}
	if got := paragraphOf("EUR", "AI", r).Text; got != "Cost fell −10.58 EUR (−2.8 %) on 2026-09-30 in account-1." {
		t.Fatalf("got %q", got)
	}
}

// A finding shows its real title in the evidence and in the answer text, not the title with the stand-in names
// changed back to resource IDs.
func TestResultShowsTheRealFindingTitles(t *testing.T) {
	w := newWorkspace(t)
	r := redact.New(storage.Identifiers{Resources: []string{"arn:x:endpoint/chat-prod"}, ResourceNames: map[string]string{"chat-prod": "arn:x:endpoint/chat-prod"}})
	r.Scan("arn:x:endpoint/chat-prod")
	if err := r.Assign(context.Background(), w.store, true); err != nil {
		t.Fatal(err)
	}
	sent := r.Replace("Cost of chat-prod rose")
	text := "See " + sent + "."
	row := logRow{
		answer:   &Answer{Facts: []AnswerFact{{AnswerText: AnswerText{Text: text, Parts: []TextPart{{Text: text}}}, Evidence: []string{"F1"}}}},
		evidence: []Evidence{{ID: "F1", Label: sent, FindingKey: "k1"}, {ID: "E1", Label: sent + ": Tags", Value: "env=prod"}},
	}
	res := resultOf(row, ModeTool, &redaction{r: r}, map[string]string{"k1": "Cost of chat-prod rose"})
	if res.Evidence[0].Label != "Cost of chat-prod rose" || res.Evidence[1].Label != "Cost of chat-prod rose: Tags" || res.Answer.Facts[0].Text != "See Cost of chat-prod rose." {
		t.Fatalf("got %+v and %q", res.Evidence, res.Answer.Facts[0].Text)
	}
}
