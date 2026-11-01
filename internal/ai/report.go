package ai

import (
	"context"
	"regexp"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/reports"
)

// Check fails when the tool cannot make a report with AI text: the assistant
// is not ready, or the endpoint needs consent. With accept, it records the consent.
func (s *Service) Check(ctx context.Context, accept bool) error {
	st, err := s.ready(ctx)
	if err != nil {
		return err
	}
	return s.checkConsent(ctx, st.AssistantSettings, accept)
}

// reportFix is the fix of a report export that the AI provider failed (section 5.7).
const reportFix = "Export without AI explanations, or test the model in Settings."

// invalidReportFix is the fix of a report export with an answer of the model that is not valid.
const invalidReportFix = "Export without AI explanations, or try again."

// Explain writes the AI paragraph of each currency of a report from the
// evidence of a guided Increase question. The paragraph has the real names.
// A redacted report replaces them again with the rest of the snapshot.
func (s *Service) Explain(ctx context.Context, period, compare domain.Period, currencies []domain.Currency) ([]reports.AIParagraph, error) {
	st, err := s.ready(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkConsent(ctx, st.AssistantSettings, false); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, questionTimeout)
	defer cancel()
	label := "AI explanation (model " + st.Model + ", not checked by a person)"
	// A report paragraph is always a guided question, also when the model can call tools.
	guided := st
	test := *st.Test
	test.Mode = ModeGuided
	guided.Test = &test
	out := make([]reports.AIParagraph, 0, len(currencies))
	for _, cur := range currencies {
		q := question{text: reportQuestion + " (" + string(cur) + ", " + fmtPeriod(compare) + " and " + fmtPeriod(period) + ")", turn: 1, source: LogReport,
			report: &reportParams{period: period, compare: compare, currency: cur}}
		res, err := s.answer(ctx, guided, q, func(int, string) {})
		if err != nil {
			if e, ok := domain.AsError(err); ok && e.Kind == domain.KindUpstream {
				e.Fix = reportFix
			}
			return nil, err
		}
		// A report never shows a placeholder for an answer that is not valid. The export stops, as for a failure of the AI provider.
		if res.result.Status != AnswerAnswered || res.result.Answer == nil {
			return nil, domain.Errorf(domain.KindUpstream, invalidReportFix,
				"The model did not return a valid answer for the %s explanation, so the tool did not export the report.", cur)
		}
		out = append(out, paragraphOf(cur, label, res.result))
	}
	return out, nil
}

// paragraphOf writes the facts and the possible causes of a valid answer as plain
// text. A number that is not in the evidence gets the note "(not in evidence)".
func paragraphOf(cur domain.Currency, label string, r AnswerResult) reports.AIParagraph {
	p := reports.AIParagraph{Currency: cur, Label: label}
	labels := make(map[string]string, len(r.Evidence))
	for _, e := range r.Evidence {
		labels[e.ID] = e.Label
	}
	var sentences []string
	for _, f := range r.Answer.Facts {
		sentences = append(sentences, sentence(withoutIDs(f.Plain(), labels)))
	}
	for _, c := range r.Answer.PossibleCauses {
		sentences = append(sentences, "Possible cause: "+sentence(withoutIDs(c.Plain(), labels)))
	}
	if len(sentences) == 0 {
		p.LeftOut = "The report has no AI explanation for " + string(cur) + ", because no statement of the model named evidence."
		return p
	}
	p.Text = minusSign.ReplaceAllString(strings.Join(sentences, " "), "$1−$2")
	return p
}

// minusSign finds a hyphen that is the sign of a number, for example in "-10.58 EUR". A report uses the true minus
// sign (section 5.7), so the AI paragraph uses it too. A hyphen inside a word or a date, as in "account-1", stays.
var minusSign = regexp.MustCompile(`(^|[\s(])-(\d)`)

// idList matches evidence IDs in brackets or parentheses, for example "[E2]", "(E2, E3)", or "(see finding F1)".
var idList = regexp.MustCompile(`\s*[\[(]\s*(?i:(?:see|evidence)\s*:?\s*)?(?i:findings?\s+)?\b[EF][0-9]+\b(?:\s*(?:,|;|(?i:and))\s*(?i:findings?\s+)?\b[EF][0-9]+\b)*\s*[\])]`)

// idRef matches one evidence ID in the text.
var idRef = regexp.MustCompile(`\b[EF][0-9]+\b`)

var spaceBeforeMark = regexp.MustCompile(`\s+([.,;:!?])`)

// withoutIDs removes the evidence IDs from a text, because a report has no evidence links.
// An ID in brackets is a reference, so it goes. An ID in the sentence itself becomes its evidence
// label in quotes, so the sentence stays complete. A word that is not an ID of the evidence stays.
func withoutIDs(s string, labels map[string]string) string {
	s = idList.ReplaceAllString(s, "")
	s = idRef.ReplaceAllStringFunc(s, func(m string) string {
		if l, ok := labels[m]; ok {
			return `"` + l + `"`
		}
		return m
	})
	s = spaceBeforeMark.ReplaceAllString(s, "$1")
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

// sentence ends a text with a full stop.
func sentence(s string) string {
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "!") {
		return s
	}
	return s + "."
}
