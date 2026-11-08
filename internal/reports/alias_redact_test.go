package reports

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// Redaction knows the aliases and the AttachedTo values. A linked alias gets its own
// pseudonym, and an alias with an IP address never
// stays in a redacted report (section 5.7, section 10.4 item 7).
func TestRedactedReportHasNoAliases(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	ids, err := w.store.Identifiers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ids.Resources, "10.0.3.4:9100") || !slices.Contains(ids.Resources, "i-db-host") {
		t.Fatalf("the unlinked alias and the AttachedTo value must be identifiers: %v", ids.Resources)
	}
	if ids.ResourceNames["i-web-2:9100"] != "i-web-2" || ids.ResourceNames["chat-prod"] != "arn:sample:inference:us-east-1:111122223333:endpoint/chat-prod" {
		t.Fatalf("a linked alias must map to its billing resource: %v", ids.ResourceNames)
	}
	snap := &Snapshot{Findings: []Finding{{Title: "Check 10.0.3.4:9100, i-web-2:9100, i-web-2, and chat-prod"}}}
	if err := w.reports.redact(ctx, snap, true); err != nil {
		t.Fatal(err)
	}
	title := snap.Findings[0].Title
	for _, real := range []string{"10.0.3.4", "i-web-2", "chat-prod"} {
		if strings.Contains(title, real) {
			t.Fatalf("the redacted text has %q: %s", real, title)
		}
	}
	// The alias i-web-2:9100 and the billing ID i-web-2 get two pseudonyms, so that each pseudonym has one real value.
	words := strings.Fields(strings.NewReplacer(",", "").Replace(title))
	if words[2] == words[3] {
		t.Fatalf("got %q", title)
	}
}
