package domain

import "testing"

func TestDimensionValidate(t *testing.T) {
	for _, d := range []Dimension{"service", "sku", "tag:env", "tag:aws:createdby"} {
		if err := d.Validate(); err != nil {
			t.Errorf("%q: %v", d, err)
		}
	}
	for _, d := range []Dimension{"", "Service", "currency", "tag:", "tag:Env", "tag: env"} {
		if err := d.Validate(); err == nil {
			t.Errorf("%q: got no error", d)
		}
	}
}

func TestScopeValidate(t *testing.T) {
	ok := Scope{
		Filters: []Filter{
			{Dimension: DimensionService, Values: []string{"Object Storage"}},
			{Dimension: DimensionResource, Missing: true},
		},
		CostKinds: []CostKind{CostKindActual},
	}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]Scope{
		"empty filter":   {Filters: []Filter{{Dimension: DimensionService}}},
		"same dimension": {Filters: []Filter{{Dimension: DimensionService, Values: []string{"a"}}, {Dimension: DimensionService, Values: []string{"b"}}}},
		"bad dimension":  {Filters: []Filter{{Dimension: "currency", Values: []string{"USD"}}}},
		"bad cost kind":  {CostKinds: []CostKind{"projected"}},
	} {
		if err := s.Validate(); err == nil {
			t.Errorf("%s: got no error", name)
		}
	}
}

func TestImportStateMoves(t *testing.T) {
	allowed := [][2]ImportState{
		{ImportReceived, ImportMapped},
		{ImportValidated, ImportMapped},
		{ImportValidated, ImportCommitting},
		{ImportCommitting, ImportCommitted},
		{ImportCommitting, ImportFailed},
		{ImportCommitted, ImportDeleted},
	}
	for _, m := range allowed {
		if !m[0].CanMoveTo(m[1]) {
			t.Errorf("%s -> %s: got not allowed", m[0], m[1])
		}
	}
	refused := [][2]ImportState{
		{ImportReceived, ImportValidated},
		{ImportMapped, ImportCommitting},
		{ImportCommitted, ImportCancelled},
		{ImportDeleted, ImportCommitted},
		{ImportFailed, ImportCommitting},
		{ImportCancelled, ImportMapped},
	}
	for _, m := range refused {
		if m[0].CanMoveTo(m[1]) {
			t.Errorf("%s -> %s: got allowed", m[0], m[1])
		}
	}
}

func TestProblemLevels(t *testing.T) {
	for _, c := range ProblemCode("").Values() {
		if !c.Level().Valid() {
			t.Errorf("%s has no level", c)
		}
	}
	if ProblemAmountInvalid.Level() != LevelError || ProblemPurchaseNotSpread.Level() != LevelWarning || ProblemTagKeysMerged.Level() != LevelInfo {
		t.Fatal("problem levels do not match section 5.1.6")
	}
}
