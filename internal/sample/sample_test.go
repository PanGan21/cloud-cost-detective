package sample

import (
	"bytes"
	"context"
	"encoding/csv"
	"os"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

func TestFilesAreDeterministic(t *testing.T) {
	a, b := Files(), Files()
	for name := range a {
		if !bytes.Equal(a[name], b[name]) {
			t.Fatalf("%s differs between two runs", name)
		}
	}
}

func TestFilesHaveThePlannedShape(t *testing.T) {
	rows, err := csv.NewReader(bytes.NewReader(Files()[BillingFile])).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := func(name string) int { return slices.Index(rows[0], name) }
	services, accounts, currencies, days := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, r := range rows[1:] {
		services[r[col("ServiceName")]] = true
		accounts[r[col("BillingAccountId")]] = true
		currencies[r[col("BillingCurrency")]] = true
		days[r[col("ChargePeriodStart")][:10]] = true
	}
	if len(services) != 15 || len(accounts) != 2 || len(currencies) != 2 || len(days) != 120 {
		t.Fatalf("got %d services, %d accounts, %d currencies, %d days", len(services), len(accounts), len(currencies), len(days))
	}
}

// The Kubernetes files have one cost row for each workload, SKU, and day, and one sample for each workload, metric
// name, and hour of the 70 days of the metrics.
func TestKubernetesFilesHaveThePlannedShape(t *testing.T) {
	for name, want := range map[string]int{KubernetesCostFile: 2 * 2 * 120, KubernetesMetricsFile: 2 * 4 * 24 * 70} {
		rows, err := csv.NewReader(bytes.NewReader(Files()[name])).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if len(rows)-1 != want {
			t.Errorf("%s: got %d rows, want %d", name, len(rows)-1, want)
		}
	}
}

// A workspace with the sample of milestone M5 gets only the Kubernetes part.
func TestImportAddsTheKubernetesPartToAnM5Sample(t *testing.T) {
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	in := ingest.New(store)
	files := Files()
	for _, f := range []struct{ name, profile string }{
		{BillingFile, mappings.IDSample}, {RestatedFile, mappings.IDSample}, {MetricsFile, mappings.IDGenericMetrics}, {InventoryFile, mappings.IDGenericInventory},
	} {
		profile, err := store.GetProfile(ctx, f.profile)
		if err != nil {
			t.Fatal(err)
		}
		choice := domain.ConflictChoice("")
		if f.name == RestatedFile {
			choice = domain.ConflictReplace
		}
		if _, err := importFile(ctx, in, profile, f.name, files[f.name], choice, func(int, string) {}); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := PlanImport(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	want := "Added the sample Kubernetes data. The billing, metrics, and inventory samples are already in the workspace."
	if !slices.Equal(plan.Missing, []string{"Kubernetes data"}) || plan.OlderBilling || plan.Summary() != want {
		t.Fatalf("got %+v, %q", plan, plan.Summary())
	}
	if err := Import(ctx, in, store, &reporter{}); err != nil {
		t.Fatal(err)
	}
	imports, err := store.ListImports(ctx)
	if err != nil || len(imports) != 6 {
		t.Fatalf("got %d imports, %v", len(imports), err)
	}
}

// The allocated cost of the cluster is 6.24 USD each day. Totals keep it apart from the actual cost (section 5.3.1).
func TestAllocatedTotalOfTheSample(t *testing.T) {
	w := importSample(t)
	res, err := w.an.Summary(context.Background(), analytics.SummaryRequest{Period: period(FirstDate.String(), LastDate.String())})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(res.Groups, func(g analytics.SummaryGroup) bool { return g.CostKind == domain.CostKindAllocated })
	if i < 0 || res.Groups[i].Currency != "USD" || res.Groups[i].Net.Amount.Round(2).String() != "748.80" {
		t.Fatalf("got %+v", res.Groups)
	}
}

type workspace struct {
	store *storage.Store
	an    *analytics.Engine
}

type reporter struct{ importID string }

func (*reporter) Progress(int, string)        {}
func (r *reporter) SetImport(importID string) { r.importID = importID }

func importSample(t *testing.T) workspace {
	t.Helper()
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	var r reporter
	if err := Import(ctx, ingest.New(store), store, &r); err != nil {
		t.Fatal(err)
	}
	if r.importID == "" {
		t.Fatal("the import job did not report its import")
	}
	return workspace{store: store, an: analytics.New(store.DB())}
}

func TestImportReplacesTheRestatedRows(t *testing.T) {
	w := importSample(t)
	imports, err := w.store.ListImports(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(imports) != 6 {
		t.Fatalf("got %d imports, want 6", len(imports))
	}
	i := slices.IndexFunc(imports, func(imp storage.Import) bool { return imp.SourceName == RestatedFile })
	if i < 0 {
		t.Fatal("the restated file is not imported")
	}
	restated := imports[i]
	if restated.SourceName != RestatedFile || restated.State != domain.ImportCommitted ||
		restated.RowsConflict != RestatedRows || restated.ConflictChoice != domain.ConflictReplace {
		t.Fatalf("restated import: %+v", restated)
	}
	if len(restated.Partitions) != 1 || !restated.Partitions[0].Replaced {
		t.Fatalf("partitions: %+v", restated.Partitions)
	}
	_, superseded, err := w.store.ImportRecordCounts(context.Background(), restated.ID)
	if err != nil {
		t.Fatal(err)
	}
	if superseded == 0 {
		t.Fatal("the restated import superseded no records")
	}
}

func TestImportAddsOnlyTheMissingParts(t *testing.T) {
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	in := ingest.New(store)
	// An older billing sample: the same file with one row less.
	older := Files()[BillingFile]
	older = older[:bytes.LastIndexByte(older[:len(older)-1], '\n')+1]
	profile, err := store.GetProfile(ctx, mappings.IDSample)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := importFile(ctx, in, profile, BillingFile, older, "", func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := importFile(ctx, in, profile, RestatedFile, Files()[RestatedFile], domain.ConflictReplace, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanImport(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	want := "Added the sample metrics, inventory, and Kubernetes data. The billing sample is already in the workspace. " +
		"The billing sample in the workspace is from an older version. The tool keeps it."
	if plan.Complete() || plan.Summary() != want {
		t.Fatalf("got %+v, %q", plan, plan.Summary())
	}
	var r reporter
	if err := Import(ctx, in, store, &r); err != nil {
		t.Fatal(err)
	}
	imports, err := store.ListImports(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, imp := range imports {
		names = append(names, imp.SourceName)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{RestatedFile, BillingFile, InventoryFile, KubernetesCostFile, KubernetesMetricsFile, MetricsFile}) {
		t.Fatalf("got the imports %v", names)
	}
	if plan, err = PlanImport(ctx, store); err != nil || !plan.Complete() {
		t.Fatalf("got %+v, %v", plan, err)
	}
	patterns, err := store.IdentityPatterns(ctx)
	if err != nil || !slices.Contains(patterns, IdentityPattern) {
		t.Fatalf("got the patterns %v, %v", patterns, err)
	}
}

func TestImportAddsTheRestOfAPartThatStopped(t *testing.T) {
	ctx := context.Background()
	store, err := storage.OpenWorkspace(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	in := ingest.New(store)
	profile, err := store.GetProfile(ctx, mappings.IDSample)
	if err != nil {
		t.Fatal(err)
	}
	// An earlier sample import stopped after the billing file, before the restated file.
	if _, err := importFile(ctx, in, profile, BillingFile, Files()[BillingFile], "", func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanImport(ctx, store)
	if err != nil || !slices.Contains(plan.Missing, "billing") {
		t.Fatalf("got %+v, %v, want the billing part missing", plan, err)
	}
	var r reporter
	if err := Import(ctx, in, store, &r); err != nil {
		t.Fatal(err)
	}
	imports, err := store.ListImports(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(imports) != 6 || !slices.ContainsFunc(imports, func(imp storage.Import) bool {
		return imp.SourceName == RestatedFile && imp.State == domain.ImportCommitted
	}) {
		t.Fatalf("got %d imports, want 6 with the restated file", len(imports))
	}
}

func TestCoverageOfTheSample(t *testing.T) {
	w := importSample(t)
	c, err := w.an.Coverage(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.FirstDate.String() != FirstDate.String() || c.DataEndDate.String() != LastDate.String() ||
		c.ReferenceDate.String() != "2026-10-08" || c.ProvisionalDays != 2 || len(c.MissingDays) != 0 {
		t.Fatalf("got dates %s to %s, reference %s, %d provisional, %d missing",
			c.FirstDate, c.DataEndDate, c.ReferenceDate, c.ProvisionalDays, len(c.MissingDays))
	}
	if len(c.Accounts) != 3 || len(c.Currencies) != 2 || c.Currencies[0].Currency != "USD" {
		t.Fatalf("got accounts %+v and currencies %+v", c.Accounts, c.Currencies)
	}
	if !slices.Contains(c.TagKeys, "env") || slices.Contains(c.TagKeys, "environment") {
		t.Fatalf("got tag keys %v: the alias environment must become env", c.TagKeys)
	}
	if c.PurchasesNotSpread || c.EffectiveCostMissing {
		t.Fatalf("the sample has effective cost: %+v", c)
	}
}

func period(from, to string) domain.Period {
	return domain.Period{From: domain.MustDate(from), To: domain.MustDate(to)}
}

func TestSupportFeeIsInferredAsRecurring(t *testing.T) {
	w := importSample(t)
	res, err := w.an.Breakdown(context.Background(), analytics.BreakdownRequest{
		Period: period("2026-07-01", "2026-07-31"), Dimension: domain.DimensionChargeFrequency,
		QueryOptions: analytics.QueryOptions{Scope: domain.Scope{Filters: []domain.Filter{
			{Dimension: domain.DimensionService, Values: []string{"Support"}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Groups) != 1 || len(res.Groups[0].Rows) != 1 || res.Groups[0].Rows[0].Key.Value != "recurring" {
		t.Fatalf("got %+v", res.Groups)
	}
}

func TestCommitmentPurchaseIsSpreadByEffectiveCost(t *testing.T) {
	w := importSample(t)
	day := period(CommitmentDate.String(), CommitmentDate.String())
	sum := func(m domain.Measure) string {
		res, err := w.an.Summary(context.Background(), analytics.SummaryRequest{
			QueryOptions: analytics.QueryOptions{Measure: m, Scope: domain.Scope{Filters: []domain.Filter{
				{Dimension: domain.DimensionService, Values: []string{"Compute"}},
				{Dimension: domain.DimensionBillingAccount, Values: []string{prodMain}},
			}}},
			Period: day,
		})
		if err != nil {
			t.Fatal(err)
		}
		return res.Groups[0].Net.Amount.String()
	}
	// Two web hosts at 4.80, the database host covered by the commitment at 24.00 effective.
	if got := sum(domain.MeasureEffective); got != "33.6000000000" {
		t.Fatalf("effective cost on the purchase day: got %s", got)
	}
	if got := sum(domain.MeasureBilled); got != "8769.6000000000" {
		t.Fatalf("billed cost on the purchase day: got %s", got)
	}
}

func TestPriceIncreaseShowsAsPriceEffect(t *testing.T) {
	w := importSample(t)
	res, err := w.an.Contributors(context.Background(), analytics.ContributorsRequest{
		QueryOptions: analytics.QueryOptions{Scope: domain.Scope{Filters: []domain.Filter{
			{Dimension: domain.DimensionResource, Values: []string{"i-web-1"}},
		}}},
		PeriodA:   period("2026-08-06", "2026-09-05"),
		PeriodB:   period("2026-09-06", "2026-10-06"),
		Dimension: domain.DimensionSKU,
	})
	if err != nil {
		t.Fatal(err)
	}
	c := res.Groups[0].Contributors[0]
	// 31 days of 24 hours, 0.03 more for each hour.
	if !c.Split.Available || c.Split.Price.Amount.String() != "22.3200000000" || !c.Split.Volume.Amount.IsZero() {
		t.Fatalf("got split %+v", c.Split)
	}
}

// The monthly credit of Compute has no quantity. It does not hide the price
// increase of the Compute usage.
func TestComputeSplitKeepsCreditsApart(t *testing.T) {
	w := importSample(t)
	res, err := w.an.Contributors(context.Background(), analytics.ContributorsRequest{
		QueryOptions: analytics.QueryOptions{Scope: domain.Scope{Filters: []domain.Filter{
			{Dimension: domain.DimensionService, Values: []string{"Compute"}},
		}, Currencies: []domain.Currency{"USD"}}},
		PeriodA:   period("2026-08-01", "2026-08-31"),
		PeriodB:   period("2026-09-01", "2026-09-30"),
		Dimension: domain.DimensionService,
	})
	if err != nil {
		t.Fatal(err)
	}
	s := res.Groups[0].Contributors[0].Split
	if !s.Available || s.Price.Amount.Sign() <= 0 || s.WithoutQuantity == nil ||
		!s.WithoutQuantity.Amount.IsZero() || s.WithoutQuantityReason != analytics.SplitCredits {
		t.Fatalf("got split %+v", s)
	}
}

func TestExpectedFindingsFileIsValid(t *testing.T) {
	data, err := os.ReadFile("testdata/expected_findings.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Expected []struct {
			Rule string `yaml:"rule"`
		} `yaml:"expected"`
		NotExpected []struct {
			Scenario string `yaml:"scenario"`
		} `yaml:"not_expected"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Expected) == 0 || len(doc.NotExpected) == 0 {
		t.Fatalf("got %+v", doc)
	}
}
