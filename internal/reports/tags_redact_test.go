package reports

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// A redacted report applies the tag allowlist of the AI settings in each format (section 5.7). The allowlist applies
// to exact keys: a tag with a key on the list keeps its value, and another tag keeps its key with the value "hidden".
// A key with "=" or a value that looks like an allowed tag never shares a value. A finding of an older version stored
// its tags as one text, which a redacted report hides whole. A report that is not redacted keeps all tags.
func TestRedactedReportHidesTagsOutsideTheAllowlist(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		value domain.ObservedValue
		want  []string
	}{
		{"pairs", domain.ObservedValue{Tags: []domain.Tag{
			{Key: "env", Value: "prod"}, {Key: "owner", Value: "alice@example.com, team=evil"}, {Key: "team=x", Value: "SECRET1"},
			{Key: "=team", Value: "SECRET2"}, {Key: "app=", Value: "SECRET3"}, {Key: "team", Value: "web, a"},
		}}, []string{"env=prod", "owner=hidden", "team=web, a"}},
		{"older text", domain.ObservedValue{Text: "owner=alice@example.com, team=evil"}, []string{"Tags"}},
	} {
		value, _ := json.Marshal(c.value)
		res, err := w.store.DB().ExecContext(ctx, `UPDATE evidence_item SET "value" = ? WHERE label = 'Tags'`, string(value))
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			t.Fatal("the sample has no finding with tags")
		}
		for _, format := range []domain.ReportFormat{domain.ReportHTML, domain.ReportMarkdown, domain.ReportCSV, domain.ReportJSON} {
			// Markdown escapes "@" and "=", so the checks use words with no such characters, or remove the escapes.
			text := strings.ReplaceAll(string(w.download(t, w.create(t, Options{Format: format, Redact: true}).ID).Body), `\`, "")
			for _, secret := range []string{"alice", "evil", "SECRET"} {
				if strings.Contains(text, secret) {
					t.Errorf("%s, %s: the redacted report has %q", c.name, format, secret)
				}
			}
			wants := c.want
			if format == domain.ReportJSON && c.name == "pairs" {
				// The JSON snapshot keeps the tags as pairs.
				text = strings.Join(strings.Fields(strings.ReplaceAll(text, `": "`, `":"`)), "")
				wants = []string{`{"key":"env","value":"prod"}`, `{"key":"owner","value":"hidden"}`, `{"key":"team","value":"web,a"}`}
			}
			for _, want := range wants {
				if !strings.Contains(text, want) {
					t.Errorf("%s, %s: the redacted report has no %q", c.name, format, want)
				}
			}
			if plain := string(w.download(t, w.create(t, Options{Format: format}).ID).Body); !strings.Contains(plain, "alice") {
				t.Errorf("%s, %s: the report that is not redacted lost a tag", c.name, format)
			}
		}
	}
}

// The value of a shared tag that is also a hidden name shows the stand-in of that name in each format (section 5.7).
func TestSharedTagWithAHiddenNameShowsTheStandIn(t *testing.T) {
	w := sampleWorkspace(t)
	value, _ := json.Marshal(domain.ObservedValue{Tags: []domain.Tag{{Key: "team", Value: "shop"}}})
	if _, err := w.store.DB().ExecContext(context.Background(), `UPDATE evidence_item SET "value" = ? WHERE label = 'Tags'`, string(value)); err != nil {
		t.Fatal(err)
	}
	for _, format := range []domain.ReportFormat{domain.ReportHTML, domain.ReportMarkdown, domain.ReportCSV, domain.ReportJSON} {
		text := strings.ReplaceAll(string(w.download(t, w.create(t, Options{Format: format, Redact: true}).ID).Body), `\`, "")
		want := "team=account-"
		if format == domain.ReportJSON {
			text = strings.Join(strings.Fields(strings.ReplaceAll(text, `": "`, `":"`)), "")
			want = `{"key":"team","value":"account-`
		}
		if strings.Contains(text, "team=shop") || strings.Contains(text, `"value":"shop"`) || !strings.Contains(text, want) {
			t.Errorf("%s: the redacted report shows the hidden name, or has no %q", format, want)
		}
	}
}

// The label of the largest change by a tag key that is not shared names no value in a redacted report, also a value
// shorter than the free-text limit, and also for a change of an older version with no dimension.
func TestRedactedReportHidesTheLargestChangeByTag(t *testing.T) {
	w := sampleWorkspace(t)
	ctx := context.Background()
	for _, c := range []struct{ name, ref, want string }{
		{"tag owner", `{"function":"contributors","params":{"dimension":"tag:owner","limit":1,"scope":{"filters":[{"dimension":"tag:owner","values":["QZ"]}]}}}`,
			"Largest change: tag owner hidden"},
		{"older version", `{"function":"contributors","params":{"limit":1}}`, "Largest change: hidden"},
	} {
		res, err := w.store.DB().ExecContext(ctx, `UPDATE evidence_item SET label = 'Largest change: tag owner QZ', query_ref = ?
			WHERE evidence_id = 'E1'`, c.ref)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			t.Fatal("the sample has no evidence")
		}
		for _, format := range []domain.ReportFormat{domain.ReportHTML, domain.ReportMarkdown, domain.ReportCSV, domain.ReportJSON} {
			text := string(w.download(t, w.create(t, Options{Format: format, Redact: true}).ID).Body)
			if strings.Contains(text, "QZ") || !strings.Contains(text, c.want) {
				t.Errorf("%s, %s: the redacted report names the value, or has no %q", c.name, format, c.want)
			}
			if plain := string(w.download(t, w.create(t, Options{Format: format}).ID).Body); !strings.Contains(plain, "QZ") {
				t.Errorf("%s, %s: the report that is not redacted lost the value", c.name, format)
			}
		}
	}
}

// The values of a tag key that is not shared also leave the scopes, the query references, the changes, and the texts.
func TestHideTagsInScopesQueriesAndTexts(t *testing.T) {
	ref, err := domain.NewQueryRef(domain.QueryCompare, map[string]any{
		"scope": map[string]any{"filters": []any{map[string]any{"dimension": "tag:owner", "values": []string{"alice@example.com"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	snap := &Snapshot{
		Changes: []analytics.ContributorsGroup{{Contributors: []analytics.Contributor{
			{Dimension: "tag:cost_center", Key: analytics.DimensionKey{Kind: analytics.KeyValue, Value: "cc-secret", Label: "cc-secret"}},
			{Dimension: "tag:env", Key: analytics.DimensionKey{Kind: analytics.KeyValue, Value: "prod", Label: "prod"}},
		}}},
		Findings: []Finding{{
			Title: "Cost of tag owner alice@example.com rose",
			Scope: domain.Scope{Filters: []domain.Filter{{Dimension: "tag:owner", Values: []string{"alice@example.com"}}}},
		}},
	}
	snap.Findings[0].Evidence = []domain.EvidenceItem{{ID: "E1", Label: "Largest change: tag owner alice@example.com", QueryRef: &ref}}
	if err := hideTags(snap, []string{"env"}); err != nil {
		t.Fatal(err)
	}
	f := snap.Findings[0]
	got := f.Title + " " + f.Evidence[0].Label + " " + string(f.Evidence[0].QueryRef.Params) + " " + f.Scope.Filters[0].Values[0] + " " +
		snap.Changes[0].Contributors[0].Key.Label + " " + snap.Changes[0].Contributors[1].Key.Label
	if strings.Contains(got, "alice") || strings.Contains(got, "cc-secret") || !strings.HasSuffix(got, " hidden hidden prod") {
		t.Fatalf("got %s", got)
	}
}
