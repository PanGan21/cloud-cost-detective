package redact

import (
	"context"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

func openStore(t *testing.T) *storage.Store {
	t.Helper()
	store, err := storage.OpenWorkspace(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestRedactorMatchesWholeWords(t *testing.T) {
	r := New(storage.Identifiers{
		Accounts:      []string{"prod", "prod-main", "123456789012"},
		Resources:     []string{"db", "i-0abc"},
		ResourceNames: map[string]string{"web server": "i-0abc"},
	})
	text := "prod-main and prod, db in mongodb, arn:aws:iam::123456789012:role/x, i-0abc is the web server, prod-mainx"
	r.Scan(text)
	r.pseudonyms = map[storage.PseudonymKind]map[string]string{
		storage.PseudonymAccount:  {"prod": "account-1", "prod-main": "account-2", "123456789012": "account-3"},
		storage.PseudonymResource: {"db": "resource-1", "i-0abc": "resource-2", "web server": "resource-3"},
	}
	want := "account-2 and account-1, resource-1 in mongodb, arn:aws:iam::account-3:role/x, resource-2 is the resource-3, account-1-mainx"
	if got := r.Replace(text); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// The name of a BigQuery export table has the Google billing account ID with "_" in place of "-".
func TestGoogleBillingAccountInATableName(t *testing.T) {
	store := openStore(t)
	r := New(storage.Identifiers{Accounts: []string{"01A2B3-C4D5E6-F7A8B9"}, ResourceNames: map[string]string{}})
	q := "Is gcp_billing_export_resource_v1_01a2b3_c4d5e6_f7a8b9 of 01A2B3-C4D5E6-F7A8B9 or 01A2B3_C4D5E6_F7A8B9 complete?"
	r.ScanFold(q)
	if err := r.Assign(context.Background(), store, true); err != nil {
		t.Fatal(err)
	}
	want := "Is gcp_billing_export_resource_v1_account-1 of account-2 or account-1 complete?"
	if got := r.ReplaceFold(q); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	if got := r.Reverse("account-1"); got != "01A2B3_C4D5E6_F7A8B9" {
		t.Fatalf("reverse: got %q", got)
	}
}

func TestQuestionMatchIgnoresCase(t *testing.T) {
	store := openStore(t)
	r := New(storage.Identifiers{Accounts: []string{"Prod-Main"}, Resources: []string{"i-0ABC"}, ResourceNames: map[string]string{}})
	q := "Why did prod-main and I-0abc cost more? Not prod-mainframe."
	r.ScanFold(q)
	if err := r.Assign(context.Background(), store, true); err != nil {
		t.Fatal(err)
	}
	want := "Why did account-1 and resource-1 cost more? Not prod-mainframe."
	if got := r.ReplaceFold(q); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	// Data from the database uses the exact match.
	if got := r.Replace("prod-main"); got != "prod-main" {
		t.Fatalf("an exact match changed text with other case: %q", got)
	}
	if got := r.Reverse(want); got != "Why did Prod-Main and i-0ABC cost more? Not prod-mainframe." {
		t.Fatalf("reverse: got %q", got)
	}
}

// A text of a plugin rule can change an ID: upper case, "_" in place of "-", or a suffix. The fold match finds each one.
func TestFoldMatchFindsChangedIDs(t *testing.T) {
	store := openStore(t)
	r := New(storage.Identifiers{Accounts: []string{"prod-main"}, Resources: []string{"i-web-2"}, ResourceNames: map[string]string{}})
	text := "Leak PROD-MAIN i_web_2 i-web-2.example I_WEB_2, not xi_web_2 or i-web-20"
	r.ScanFold(text)
	if err := r.Assign(context.Background(), store, true); err != nil {
		t.Fatal(err)
	}
	want := "Leak account-1 resource-1 resource-1.example resource-1, not xi_web_2 or i-web-20"
	if got := r.ReplaceFold(text); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestReverseKeepsUnknownPseudonyms(t *testing.T) {
	store := openStore(t)
	r := New(storage.Identifiers{Accounts: []string{"prod"}, ResourceNames: map[string]string{}})
	r.Scan("prod")
	if err := r.Assign(context.Background(), store, true); err != nil {
		t.Fatal(err)
	}
	got := r.Reverse("account-1 and account-9, xaccount-1, account-1_x")
	if got != "prod and account-9, xaccount-1, account-1_x" {
		t.Fatalf("got %q", got)
	}
	if _, ok := r.Real("account-9"); ok {
		t.Fatal("account-9 is not in the table")
	}
}

// TestReplaceThenReverseGivesOriginal is the property of section 10.4: a
// redaction followed by the reverse map gives the original text. A resource
// name gets the pseudonym of its resource ID, so the reverse gives the ID, and
// the property uses account IDs and resource IDs.
func TestReplaceThenReverseGivesOriginal(t *testing.T) {
	store := openStore(t)
	word := rapid.StringMatching(`[a-z0-9]{1,6}(-[a-z0-9]{1,4})?`)
	rapid.Check(t, func(rt *rapid.T) {
		accounts := rapid.SliceOfNDistinct(word, 0, 5, rapid.ID[string]).Draw(rt, "accounts")
		resources := rapid.SliceOfNDistinct(word, 0, 5, rapid.ID[string]).Draw(rt, "resources")
		parts := rapid.SliceOfN(rapid.OneOf(word, rapid.SampledFrom(append(append([]string{"x"}, accounts...), resources...))), 0, 12).Draw(rt, "parts")
		seps := rapid.SliceOfN(rapid.SampledFrom([]string{" ", "-", ":", "/", ", ", "_", ""}), len(parts), len(parts)).Draw(rt, "separators")
		var b strings.Builder
		for i, p := range parts {
			b.WriteString(p)
			b.WriteString(seps[i])
		}
		text := b.String()
		if len(Pseudonyms(text)) > 0 {
			rt.Skip("the text already has a pseudonym")
		}
		r := New(storage.Identifiers{Accounts: accounts, Resources: resources, ResourceNames: map[string]string{}})
		r.Scan(text)
		if err := r.Assign(context.Background(), store, false); err != nil {
			rt.Fatal(err)
		}
		redacted := r.Replace(text)
		if got := r.Reverse(redacted); got != text {
			rt.Fatalf("text     %q\nredacted %q\nreverse  %q", text, redacted, got)
		}
	})
}

func TestReverseCleansRealValues(t *testing.T) {
	store := openStore(t)
	r := New(storage.Identifiers{Accounts: []string{"acct\x1b[31m-1"}, ResourceNames: map[string]string{}})
	r.Scan("acct\x1b[31m-1")
	if err := r.Assign(context.Background(), store, true); err != nil {
		t.Fatal(err)
	}
	if got := r.Reverse("account-1 grew"); got != "acct[31m-1 grew" {
		t.Fatalf("got %q", got)
	}
	if got := Clean("prod​-main­\x07"); got != "prod-main" {
		t.Fatalf("got %q", got)
	}
}

// A resource name and its resource ID get two pseudonyms, so that Reverse gives each text back (section 5.8.3).
func TestNameAndIDReverseExactly(t *testing.T) {
	store := openStore(t)
	id := "prod-eks/shop/deployment/checkout"
	r := New(storage.Identifiers{Resources: []string{id}, ResourceNames: map[string]string{"checkout": id}})
	text := "app=checkout costs more. checkout (" + id + ")"
	r.Scan(text)
	if err := r.Assign(context.Background(), store, true); err != nil {
		t.Fatal(err)
	}
	sent := r.Replace(text)
	if strings.Contains(sent, "checkout") {
		t.Fatalf("got %q", sent)
	}
	if got := r.Reverse(sent); got != text {
		t.Fatalf("got  %q\nwant %q", got, text)
	}
	if r.ResourceID("checkout") != id || r.ResourceID(id) != id {
		t.Fatalf("got %q and %q", r.ResourceID("checkout"), r.ResourceID(id))
	}
}
