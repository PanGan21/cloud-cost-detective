package storage

import (
	"context"
	"database/sql"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Stored patterns that an earlier version accepted, such as one that changes no name or a copy of another pattern,
// never block a change of the list. Each delete works, and a new pattern still must be valid.
func TestStoredBadPatternsDoNotBlockChanges(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	a := domain.IdentityPattern{Source: domain.SourceMetrics, From: "*:9100", To: "*"}
	b := domain.IdentityPattern{Source: domain.SourceMetrics, From: "host/*", To: "*"}
	same := domain.IdentityPattern{Source: domain.SourceMetrics, From: "*", To: "*"}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		return putSetting(ctx, tx, domain.IdentityPatternsSetting, []domain.IdentityPattern{a, b, same, a})
	})
	if err != nil {
		t.Fatal(err)
	}
	valid := domain.IdentityPattern{Source: domain.SourceMetrics, From: "k8s-*", To: "*"}
	for _, step := range [][]domain.IdentityPattern{
		{a, b, same},        // delete the copy of pattern 1
		{a, b, same, valid}, // add a valid pattern
		{a, b, valid},       // delete the pattern that changes no name
	} {
		if err := s.SetIdentityPatterns(ctx, step); err != nil {
			t.Fatalf("%+v: %v", step, err)
		}
	}
	for _, bad := range [][]domain.IdentityPattern{{a, b, valid, same}, {a, b, valid, b}} {
		if e, ok := domain.AsError(s.SetIdentityPatterns(ctx, bad)); !ok || e.Kind != domain.KindInvalid {
			t.Errorf("%+v: got %v, want a new pattern to be checked", bad, e)
		}
	}
}
