package identity

import (
	"math/rand/v2"
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

var billing = []Resource{
	{ID: "i-web-1", Name: "web one"},
	{ID: "i-web-2"},
	{ID: "arn:aws:sagemaker:us-east-1:1:endpoint/chat-prod"},
	{ID: "arn:x:volume/data"},
	{ID: "arn:y:volume/data"},
	{ID: "db-1", Name: "shared"},
	{ID: "db-2", Name: "shared"},
	{ID: "arn:aws:ec2:us-east-1:1:instance/i-abc"},
}

var nodePattern = domain.IdentityPattern{Source: domain.SourceMetrics, From: "*:9100", To: "*"}

func TestMatchMethods(t *testing.T) {
	x := NewIndex(billing)
	arn := domain.IdentityPattern{Source: domain.SourceMetrics, From: "node-*", To: "arn:aws:ec2:us-east-1:1:instance/*"}
	for _, c := range []struct {
		alias  string
		method domain.MatchMethod
		id     string
		reason string
	}{
		{"i-web-2", domain.MatchExact, "i-web-2", ""},
		{"chat-prod", domain.MatchSuffix, "arn:aws:sagemaker:us-east-1:1:endpoint/chat-prod", ""},
		{"web one", domain.MatchName, "i-web-1", ""},
		{"i-web-2:9100", domain.MatchPattern, "i-web-2", ""},
		{"node-i-abc", domain.MatchPattern, "arn:aws:ec2:us-east-1:1:instance/i-abc", ""},
		{"data", domain.MatchNone, "", "Matches 2 billing resources"},
		{"shared", domain.MatchNone, "", "Matches 2 billing resources"},
		{"10.0.3.4:9100", domain.MatchNone, "", ReasonNoMatch},
		// The character before the alias must be "/" or ":".
		{"prod", domain.MatchNone, "", ReasonNoMatch},
		{"web-2", domain.MatchNone, "", ReasonNoMatch},
	} {
		got := x.Match(Alias{domain.SourceMetrics, c.alias}, []domain.IdentityPattern{nodePattern, arn})
		if got.Method != c.method || got.BillingResourceID != c.id || got.Reason != c.reason {
			t.Errorf("%s: got %+v", c.alias, got)
		}
	}
}

func TestAmbiguousMatchListsCandidatesAndNextMethodRuns(t *testing.T) {
	x := NewIndex(append(slices.Clone(billing), Resource{ID: "i-data", Name: "data"}))
	got := x.Match(Alias{domain.SourceMetrics, "data"}, nil)
	if got.Method != domain.MatchName || got.BillingResourceID != "i-data" {
		t.Fatalf("the name method must run after an ambiguous suffix: %+v", got)
	}
	got = NewIndex(billing).Match(Alias{domain.SourceMetrics, "data"}, nil)
	if !slices.Equal(got.Candidates, []string{"arn:x:volume/data", "arn:y:volume/data"}) {
		t.Fatalf("got candidates %v", got.Candidates)
	}
}

func TestAllocatedResourcesMatchByTheExactMethodOnly(t *testing.T) {
	const workload = "prod-eks/shop/deployment/checkout"
	x := NewIndex(append(slices.Clone(billing), Resource{ID: workload, Name: "checkout", Allocated: true}))
	if got := x.Match(Alias{domain.SourceMetrics, workload}, nil); got.Method != domain.MatchExact || got.BillingResourceID != workload {
		t.Fatalf("the workload ID must link by the exact method: %+v", got)
	}
	// Neither the suffix nor the name gives a link, also not after a pattern.
	k8s := domain.IdentityPattern{Source: domain.SourceMetrics, From: "k8s-*", To: "*"}
	for _, alias := range []string{"checkout", "k8s-checkout"} {
		if got := x.Match(Alias{domain.SourceMetrics, alias}, []domain.IdentityPattern{k8s}); got.Method != domain.MatchNone {
			t.Errorf("%s: an allocated resource must not match by suffix or name: %+v", alias, got)
		}
	}
	full := domain.IdentityPattern{Source: domain.SourceMetrics, From: "k8s-*", To: "prod-eks/shop/deployment/*"}
	if got := x.Match(Alias{domain.SourceMetrics, "k8s-checkout"}, []domain.IdentityPattern{full}); got.Method != domain.MatchPattern || got.BillingResourceID != workload {
		t.Fatalf("a pattern whose result equals the workload ID must link: %+v", got)
	}
}

func TestPatternsApplyOnlyToTheirSourceAndInOrder(t *testing.T) {
	x := NewIndex(billing)
	if got := x.Match(Alias{domain.SourceInventory, "i-web-2:9100"}, []domain.IdentityPattern{nodePattern}); got.Method != domain.MatchNone {
		t.Fatalf("a metrics pattern linked an inventory alias: %+v", got)
	}
	first := domain.IdentityPattern{Source: domain.SourceMetrics, From: "*:9100", To: "nothing-*"}
	got := x.Match(Alias{domain.SourceMetrics, "i-web-2:9100"}, []domain.IdentityPattern{first, nodePattern})
	if got.Method != domain.MatchPattern || got.BillingResourceID != "i-web-2" {
		t.Fatalf("the first pattern whose result matches must win: %+v", got)
	}
}

func TestManualDecisionsWin(t *testing.T) {
	x := NewIndex(billing)
	aliases := []Alias{{domain.SourceMetrics, "i-web-2"}, {domain.SourceMetrics, "10.0.3.4:9100"}}
	got := MatchAll(x, aliases, nil, []Decision{
		{Alias: aliases[0], Method: domain.MatchNoneManual},
		{Alias: aliases[1], Method: domain.MatchManual, BillingResourceID: "i-web-1"},
	})
	if got[0].Method != domain.MatchNoneManual || got[0].BillingResourceID != "" || got[0].Reason != ReasonNoneManual {
		t.Fatalf("got %+v", got[0])
	}
	if got[1].Method != domain.MatchManual || got[1].BillingResourceID != "i-web-1" {
		t.Fatalf("got %+v", got[1])
	}
}

func TestValidatePatterns(t *testing.T) {
	for _, p := range []domain.IdentityPattern{
		{Source: domain.SourceMetrics, From: "*:9100", To: "i-*-*"},
		{Source: domain.SourceMetrics, From: "i-web", To: "*"},
		{Source: "logs", From: "*", To: "*"},
	} {
		if ValidatePatterns([]domain.IdentityPattern{p}, nil) == nil {
			t.Errorf("%+v: no error", p)
		}
	}
	if err := ValidatePatterns([]domain.IdentityPattern{nodePattern}, nil); err != nil {
		t.Fatal(err)
	}
	other := domain.IdentityPattern{Source: domain.SourceMetrics, From: "*:9200", To: "*"}
	for _, c := range []struct {
		patterns    []domain.IdentityPattern
		detail, fix string
	}{
		{[]domain.IdentityPattern{nodePattern, {Source: domain.SourceMetrics, From: "*", To: "*"}},
			"Pattern 2 has the same name pattern and billing ID pattern, so it changes no name.", "Use a billing ID pattern that is different from the name pattern."},
		{[]domain.IdentityPattern{nodePattern, other, nodePattern}, "Pattern 3 is the same as pattern 1.", "Use other texts in pattern 3."},
	} {
		e, ok := domain.AsError(ValidatePatterns(c.patterns, nil))
		if !ok || e.Kind != domain.KindInvalid || e.Detail != c.detail || e.Fix != c.fix {
			t.Errorf("%+v: got %+v", c.patterns, e)
		}
	}
	if err := ValidatePatterns([]domain.IdentityPattern{nodePattern, {Source: domain.SourceInventory, From: "*:9100", To: "*"}}, nil); err != nil {
		t.Errorf("the same texts for another source: %v", err)
	}
}

func TestCompareNamesSortsNumbersByValue(t *testing.T) {
	got := []string{"10.1.0.10", "web-2", "10.1.0.5", "10.1.0.05", "web-10", "web", "10.1.0.5:9100", "Web-1"}
	slices.SortFunc(got, CompareNames)
	want := []string{"10.1.0.05", "10.1.0.5", "10.1.0.5:9100", "10.1.0.10", "Web-1", "web", "web-2", "web-10"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// The links do not depend on the order of the resources or the aliases
// (section 10.4, item 7): the same data gives the same links.
func TestLinksDoNotDependOnOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		resources := slices.Clone(billing)
		seed := rapid.Uint64().Draw(t, "seed")
		r := rand.New(rand.NewPCG(seed, 1))
		r.Shuffle(len(resources), func(i, j int) { resources[i], resources[j] = resources[j], resources[i] })
		aliases := []Alias{{domain.SourceMetrics, "data"}, {domain.SourceMetrics, "shared"}, {domain.SourceMetrics, "i-web-2:9100"}}
		want := MatchAll(NewIndex(billing), aliases, []domain.IdentityPattern{nodePattern}, nil)
		got := MatchAll(NewIndex(resources), aliases, []domain.IdentityPattern{nodePattern}, nil)
		for i := range want {
			if want[i].Method != got[i].Method || want[i].BillingResourceID != got[i].BillingResourceID ||
				!slices.Equal(want[i].Candidates, got[i].Candidates) {
				t.Fatalf("got %+v, want %+v", got[i], want[i])
			}
		}
	})
}
