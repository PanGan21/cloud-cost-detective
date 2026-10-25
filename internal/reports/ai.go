package reports

import (
	"context"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// AIParagraph is the AI explanation of one currency (section 5.7, "AI text").
type AIParagraph struct {
	Currency domain.Currency `json:"currency"`
	// Label is "AI explanation (model <name>, not checked by a person)".
	Label string `json:"label"`
	// Text is plain text. Each format escapes it the same as billing text.
	Text string `json:"text,omitempty"`
	// LeftOut says why the report has no paragraph for the currency: no statement of the model named evidence.
	LeftOut string `json:"left_out,omitempty"`
}

// Explainer writes the AI paragraphs of a report. The AI assistant implements it.
type Explainer interface {
	// Check fails when the assistant is not ready, or when the endpoint needs consent. With accept, it records the consent.
	Check(ctx context.Context, accept bool) error
	// Explain writes one paragraph for each currency from the evidence of a
	// guided Increase question for the period and the comparison period. It
	// fails with a KindUpstream error when the AI provider fails.
	Explain(ctx context.Context, period, compare domain.Period, currencies []domain.Currency) ([]AIParagraph, error)
}

// aiPreviewNote is the note of the preview of a report with AI text. The preview never calls the model.
const aiPreviewNote = "The model writes the AI explanations at export."
