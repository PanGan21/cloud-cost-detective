package analytics_test

import (
	"context"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// The "other" row of a result opens its records with an exclude filter: all values except the rows and the missing row.
func TestExcludeFilterSelectsTheOtherValues(t *testing.T) {
	e := golden(t)
	scope := usdActual.Scope
	scope.Filters = append(scope.Filters, domain.Filter{Dimension: domain.DimensionResource, Values: []string{"i-1"}, Missing: true, Exclude: true})
	res, err := e.Summary(context.Background(), analytics.SummaryRequest{QueryOptions: analytics.QueryOptions{Scope: scope}, Period: september})
	if err != nil {
		t.Fatal(err)
	}
	// September without i-1 and without the records with no resource ID: Storage b-1 75 and Vector v-1 30.
	if len(res.Groups) != 1 || res.Groups[0].Net.Amount.String() != "105.0000000000" {
		t.Fatalf("got %+v", res.Groups)
	}
	scope.Filters[len(scope.Filters)-1].Missing = false
	res, err = e.Summary(context.Background(), analytics.SummaryRequest{QueryOptions: analytics.QueryOptions{Scope: scope}, Period: september})
	if err != nil {
		t.Fatal(err)
	}
	// Now with the records with no resource ID: credit −10, refund −2, and tax 4.
	if res.Groups[0].Net.Amount.String() != "97.0000000000" {
		t.Fatalf("got %+v", res.Groups)
	}
}

