package rules

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// originWorkspace imports totals as the fetch of a quick start, and then line items as a file of the user.
func originWorkspace(t *testing.T, totals, items *data) *analytics.Engine {
	t.Helper()
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	profile, err := store.GetProfile(ctx, mappings.IDGeneric)
	if err != nil {
		t.Fatal(err)
	}
	in := ingest.New(store)
	p := filepath.Join(t.TempDir(), "totals.csv")
	if err := os.WriteFile(p, totals.csv(), 0o600); err != nil {
		t.Fatal(err)
	}
	quick, err := in.ReceiveFetched(ctx, storage.ImportOrigin{ConnectionID: "qs", Connector: "aws_cost_api"}, p)
	if err != nil {
		t.Fatal(err)
	}
	file, err := in.ReceiveFiles(ctx, domain.InputUpload, "items.csv", map[string][]byte{"items.csv": items.csv()})
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range []ingest.Received{quick, file} {
		var columns []string
		for _, c := range got.Import.Columns {
			columns = append(columns, c.Name)
		}
		mapping, _ := ingest.FitProfile(profile.Mapping, columns)
		none := func(int, string) {}
		if _, err := in.SetMapping(ctx, got.Import.ID, mapping, mappings.IDGeneric, ""); err != nil {
			t.Fatal(err)
		}
		if err := in.Validate(ctx, got.Import.ID, none); err != nil {
			t.Fatal(err)
		}
		if err := in.Commit(ctx, got.Import.ID, "", none); err != nil {
			t.Fatal(err)
		}
	}
	e := analytics.New(store.DB())
	stores[e] = store
	return e
}

// changeDay is March 1, 2026: the first day of the line items after the totals of January and February.
const changeDay = 55

// TestServiceRulesKeepTheOriginKindsApart: the totals have other service names than the line items, and Storage
// costs more in the line items. The account totals stay the same (section 5.4.2, "Origin kind").
func TestServiceRulesKeepTheOriginKindsApart(t *testing.T) {
	if start.AddDays(changeDay).String() != "2026-03-01" {
		t.Fatal("the change day is not March 1")
	}
	var totals, items data
	totals.daily(0, changeDay-1, charge{service: "Amazon Elastic Compute Cloud"}, func(day int) int64 {
		if day == 40 {
			return 40000
		}
		return wobble(10000, day, 5)
	})
	totals.daily(0, changeDay-1, charge{service: "Storage"}, func(day int) int64 { return 2000 })
	items.daily(changeDay, changeDay+19, charge{service: "AmazonEC2"}, func(day int) int64 { return 2000 })
	items.daily(changeDay, changeDay+19, charge{service: "Storage"}, func(day int) int64 { return 10000 })
	e := originWorkspace(t, &totals, &items)

	spikes := evaluated(t, evaluate(t, e, spike{}, domain.Date{}))
	if len(spikes) != 1 || filterValue(spikes[0].Scope, domain.DimensionService) != "Amazon Elastic Compute Cloud" ||
		spikes[0].EventStart.String() != start.AddDays(40).String() {
		for _, f := range spikes {
			t.Log(f.Title)
		}
		t.Fatalf("got %d spike findings, want the spike in the totals only", len(spikes))
	}
	if found := evaluated(t, evaluate(t, e, newCost{}, domain.Date{})); len(found) != 0 {
		t.Fatalf("got the new cost %s", found[0].Title)
	}
	for _, f := range evaluated(t, evaluate(t, e, periodChange{}, domain.MustDate("2026-03-31"))) {
		t.Fatalf("got the period change %s", f.Title)
	}
}

// TestNewCostAtAKindChange: the services of the second origin kind are not new, also when the totals come after the
// line items, and also when a service starts some days after the change (section 5.4.2, rule 2).
func TestNewCostAtAKindChange(t *testing.T) {
	var totalsAfter, itemsBefore data
	itemsBefore.daily(0, changeDay-1, charge{service: "AmazonEC2"}, func(day int) int64 { return wobble(10000, day, 5) })
	totalsAfter.daily(changeDay, changeDay+19, charge{service: "Amazon Elastic Compute Cloud"}, func(day int) int64 { return wobble(10000, day, 5) })

	var totalsBefore, itemsAfter data
	totalsBefore.daily(0, changeDay-1, charge{service: "Amazon Simple Storage Service"}, func(day int) int64 { return wobble(10000, day, 5) })
	itemsAfter.daily(changeDay, changeDay+19, charge{service: "Other"}, func(day int) int64 { return 100 })
	itemsAfter.daily(changeDay+5, changeDay+19, charge{service: "AmazonS3"}, func(day int) int64 { return wobble(10000, day, 5) })

	for name, e := range map[string]*analytics.Engine{
		"totals after line items": originWorkspace(t, &totalsAfter, &itemsBefore),
		"late service":            originWorkspace(t, &totalsBefore, &itemsAfter),
	} {
		if found := evaluated(t, evaluate(t, e, newCost{}, domain.Date{})); len(found) != 0 {
			t.Errorf("%s: got the new cost %s", name, found[0].Title)
		}
	}
}

// TestNewCostAfterTheKindChange: a service that starts later than the minimum history after the change is new.
func TestNewCostAfterTheKindChange(t *testing.T) {
	var totals, items data
	totals.daily(0, changeDay-1, charge{service: "Amazon Simple Storage Service"}, func(day int) int64 { return wobble(10000, day, 5) })
	items.daily(changeDay, changeDay+29, charge{service: "AmazonS3"}, func(day int) int64 { return wobble(10000, day, 5) })
	items.daily(changeDay+20, changeDay+29, charge{service: "AmazonSageMaker"}, func(day int) int64 { return 50000 })
	found := evaluated(t, evaluate(t, originWorkspace(t, &totals, &items), newCost{}, domain.Date{}))
	if len(found) != 1 || filterValue(found[0].Scope, domain.DimensionService) != "AmazonSageMaker" {
		for _, f := range found {
			t.Log(f.Title)
		}
		t.Fatalf("got %d new cost findings, want AmazonSageMaker only", len(found))
	}
}
