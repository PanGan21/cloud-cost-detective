package domain

import (
	"regexp"
	"testing"
)

func TestScopeKeyIgnoresOrder(t *testing.T) {
	a := Scope{Filters: []Filter{
		{Dimension: DimensionService, Values: []string{"Storage", "Compute"}},
		{Dimension: DimensionBillingAccount, Values: []string{"prod"}},
	}, Currencies: []Currency{"USD"}}
	b := Scope{Filters: []Filter{
		{Dimension: DimensionBillingAccount, Values: []string{"prod", "prod"}},
		{Dimension: DimensionService, Values: []string{"Compute", "Storage"}},
	}, Currencies: []Currency{"USD"}}
	ka, err := ScopeKey(a)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := ScopeKey(b)
	if err != nil {
		t.Fatal(err)
	}
	if ka != kb {
		t.Fatalf("keys differ:\n%s\n%s", ka, kb)
	}
	if a.Filters[0].Values[0] != "Storage" {
		t.Fatal("ScopeKey changed its input")
	}
	other, err := ScopeKey(Scope{Filters: []Filter{{Dimension: DimensionService, Values: []string{"Storage"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if other == ka {
		t.Fatal("different scopes have the same key")
	}
}

func TestScopeKeyRejectsInvalidScope(t *testing.T) {
	if _, err := ScopeKey(Scope{Filters: []Filter{{Dimension: DimensionService}}}); err == nil {
		t.Fatal("want an error for a filter that selects nothing")
	}
}

func TestFindingKeyOfEventRule(t *testing.T) {
	day := MustDate("2026-08-26")
	k1, err := FindingKey("anomaly.spike", RuleEvent, "{}", day)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(FindingKeyPattern).MatchString(k1) {
		t.Fatalf("key %q does not match %s", k1, FindingKeyPattern)
	}
	again, _ := FindingKey("anomaly.spike", RuleEvent, "{}", day)
	later, _ := FindingKey("anomaly.spike", RuleEvent, "{}", day.AddDays(7))
	otherScope, _ := FindingKey("anomaly.spike", RuleEvent, `{"currencies":["USD"]}`, day)
	otherRule, _ := FindingKey("anomaly.usage_change", RuleEvent, "{}", day)
	if k1 != again {
		t.Fatal("same identity gives different keys")
	}
	for _, k := range []string{later, otherScope, otherRule} {
		if k == k1 {
			t.Fatalf("different identity gives the same key %s", k)
		}
	}
	if _, err := FindingKey("anomaly.spike", RuleEvent, "{}", Date{}); err == nil {
		t.Fatal("want an error for an event with no start")
	}
}

func TestFindingKeyOfContinuousRuleIgnoresDate(t *testing.T) {
	a, err := FindingKey("anomaly.sustained_growth", RuleContinuous, "{}", MustDate("2026-09-01"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := FindingKey("anomaly.sustained_growth", RuleContinuous, "{}", Date{})
	if a != b {
		t.Fatalf("continuous keys differ: %s, %s", a, b)
	}
}

func TestFindingKeyRejectsBadInput(t *testing.T) {
	for _, c := range []struct {
		rule string
		kind RuleKind
	}{{"Spike", RuleEvent}, {"anomaly", RuleEvent}, {"anomaly.spike", "sometimes"}} {
		if _, err := FindingKey(c.rule, c.kind, "{}", MustDate("2026-08-26")); err == nil {
			t.Errorf("%s %s: want an error", c.rule, c.kind)
		}
	}
}

func TestFindingTypeOf(t *testing.T) {
	if got, err := FindingTypeOf("anomaly.spike"); err != nil || got != FindingAnomaly {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := FindingTypeOf("optimize.idle_compute"); err != nil || got != FindingOptimize {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := FindingTypeOf("custom.nat_gateway_cost"); err != nil || got != FindingAnomaly {
		t.Fatalf("a plugin rule: got %q, %v", got, err)
	}
	if _, err := FindingTypeOf("budget.over"); err == nil {
		t.Fatal("want an error for a type that the tool does not have")
	}
}

func TestSuppressionDurationDays(t *testing.T) {
	if d, ok := Suppress90Days.Days(); !ok || d != 90 {
		t.Fatalf("got %d, %v", d, ok)
	}
	if _, ok := SuppressNoExpiry.Days(); ok {
		t.Fatal("no expiry has no length")
	}
}
