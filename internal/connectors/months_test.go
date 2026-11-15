package connectors

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/connectors/billing"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/ingest"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
	"github.com/PanGan21/cloud-cost-detective/mappings"
)

// billingHeader is the header of the files of fakeBilling, in the generic billing format.
var billingHeader = []string{"ChargePeriodStart", "BilledCost", "EffectiveCost", "BillingCurrency", "ServiceName", "ProviderName",
	"BillingAccountId", "BillingPeriodStart", "x_LineItemId"}

// fakeMonth is one month of the export of fakeBilling: the ETag of its manifest and its rows.
type fakeMonth struct {
	etag string
	rows [][]string
}

// fakeBilling is a billing connector with the change check of section 5.12.2. As a quick start, it skips held months.
type fakeBilling struct {
	id      string
	account string
	mu      sync.Mutex
	months  map[string]fakeMonth // by billing.MonthKey
	// period, when set, is the BillingPeriodStart of each row in place of the month of the row.
	period string
	// ignoreHolder makes a quick start read held months, like a read before another import took the month.
	ignoreHolder bool
	// notes are the notes of each fetch.
	notes []string
}

func newFakeBilling(id, account string) *fakeBilling {
	return &fakeBilling{id: id, account: account, months: map[string]fakeMonth{}}
}

func (f *fakeBilling) ID() string            { return f.id }
func (f *fakeBilling) Permissions() []string { return []string{"Read the fake export."} }
func (f *fakeBilling) AllowedOperations() []Operation {
	return []Operation{{Method: "GET", Path: "<bucket>/<export>"}}
}
func (f *fakeBilling) Produces() []domain.ImportKind      { return []domain.ImportKind{domain.KindBilling} }
func (f *fakeBilling) Check(json.RawMessage) []FieldError { return nil }
func (f *fakeBilling) Target(json.RawMessage) string      { return "Fake export" }
func (f *fakeBilling) Test(context.Context, Connection) (TestResult, error) {
	return TestResult{Lines: []TestLine{{State: TestPassed, Text: "Connected."}}}, nil
}
func (f *fakeBilling) Describe() Description {
	return Description{Name: "Fake billing " + f.id, Description: "A fake export.", DefaultIntervalHours: 24, MaxIntervalHours: 168}
}

// set gives a month its rows: one row for each amount, on the days 1, 2, 3, and so on.
func (f *fakeBilling) set(month time.Time, etag string, amounts ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var rows [][]string
	for i, a := range amounts {
		day := month.AddDate(0, 0, i)
		rows = append(rows, []string{day.Format("2006-01-02"), a, a, "USD", "Compute", "AWS", f.account, month.Format("2006-01-02"),
			fmt.Sprintf("line-%s-%d", billing.MonthKey(month), i)})
	}
	f.months[billing.MonthKey(month)] = fakeMonth{etag: etag, rows: rows}
}

func (f *fakeBilling) Fetch(ctx context.Context, _ Connection, req FetchRequest) (FetchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state, err := billing.DecodeState(req.State)
	if err != nil {
		return FetchResult{}, err
	}
	watched := billing.WatchedMonths(req.To, billing.DefaultHistoryMonths)
	res := FetchResult{From: watched[0], Notes: slices.Clone(f.notes)}
	for _, m := range watched {
		data, ok := f.months[billing.MonthKey(m)]
		if !ok {
			continue
		}
		if billing.IsQuickStart(f.id) && !f.ignoreHolder {
			holder, err := req.Holder(ctx, "AWS", f.account, m)
			if err != nil {
				return FetchResult{}, err
			}
			if holder != "" {
				res.Notes = append(res.Notes, billing.HeldNote(m, holder))
				continue
			}
		}
		check := map[string]string{"etag": data.etag}
		if !state.Changed(m, check) {
			continue
		}
		dir := filepath.Join(req.Dir, f.id+"-"+billing.MonthKey(m))
		if err := os.Mkdir(dir, 0o700); err != nil {
			return FetchResult{}, err
		}
		rows := data.rows
		if f.period != "" {
			rows = slices.Clone(rows)
			for i := range rows {
				rows[i] = slices.Clone(rows[i])
				rows[i][7] = f.period
			}
		}
		if err := writeGzipCSV(filepath.Join(dir, "part-1.csv.gz"), append([][]string{billingHeader}, rows...)); err != nil {
			return FetchResult{}, err
		}
		state.SetCheck(m, check)
		res.Files = append(res.Files, SourceFile{Kind: domain.KindBilling, Path: dir, Rows: -1, Profile: mappings.IDGeneric, TimeZone: "UTC", Month: m})
	}
	if res.State, err = state.Encode(); err != nil {
		return FetchResult{}, err
	}
	return res, nil
}

var (
	sep = time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	oct = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	nov = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
)

// billingEnv is a workspace with the billing fakes.
type billingEnv struct {
	*env
	export, other, quick *fakeBilling
}

func newBillingEnv(t *testing.T) *billingEnv {
	t.Helper()
	export, quick := newFakeBilling(billing.AWSExport, "111122223333"), newFakeBilling(billing.AWSCostAPI, "111122223333")
	e := newEnv(t, true, export, quick)
	e.now = time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	return &billingEnv{env: e, export: export, quick: quick}
}

func (e *billingEnv) connect(t *testing.T, connector, name string) string {
	t.Helper()
	return e.create(t, Input{Connector: connector, Name: &name}).ID
}

// fetch runs a fetch and returns its fetch_run row.
func (e *billingEnv) fetch(t *testing.T, id string) storage.FetchRun {
	t.Helper()
	// Each fetch starts later, so that the newest fetch_run row is the last one.
	e.now = e.now.Add(time.Minute)
	j, err := e.s.Fetch(context.Background(), id, TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, j)
	return e.lastFetch(t, id)
}

func (e *billingEnv) mustFetch(t *testing.T, id string) storage.FetchRun {
	t.Helper()
	f := e.fetch(t, id)
	if f.Status != domain.JobSucceeded {
		t.Fatalf("the fetch did not succeed: %+v %+v", f, f.Error)
	}
	return f
}

// total is the effective cost of the active records of the account in a month.
func (e *billingEnv) total(t *testing.T, month time.Time) string {
	t.Helper()
	totals, err := e.store.PartitionTotals(context.Background(), []storage.PartitionKey{{Provider: "AWS", BillingAccountID: "111122223333",
		BillingPeriodStart: domain.DateOf(month)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(totals) == 0 {
		return "none"
	}
	return totals[0].Amount.Round(2).String()
}

// userFile imports a CSV file of the user with the rows of the month and commits it with the choice.
func (e *billingEnv) userFile(t *testing.T, name string, month time.Time, choice domain.ConflictChoice, amounts ...string) storage.Import {
	t.Helper()
	imp := e.validatedFile(t, name, month, amounts...)
	if err := e.s.opts.Ingest.Commit(context.Background(), imp.ID, choice, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	imp, err := e.store.GetImport(context.Background(), imp.ID)
	if err != nil {
		t.Fatal(err)
	}
	return imp
}

func (e *billingEnv) validatedFile(t *testing.T, name string, month time.Time, amounts ...string) storage.Import {
	t.Helper()
	ctx := context.Background()
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write(billingHeader[:8])
	for i, a := range amounts {
		_ = w.Write([]string{month.AddDate(0, 0, i).Format("2006-01-02"), a, a, "USD", "Compute", "AWS", "111122223333", month.Format("2006-01-02")})
	}
	w.Flush()
	in := e.s.opts.Ingest
	got, err := in.ReceiveFiles(ctx, domain.InputUpload, name, map[string][]byte{name: buf.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := e.store.GetProfile(ctx, mappings.IDGeneric)
	if err != nil {
		t.Fatal(err)
	}
	mapping, _ := ingest.FitProfile(profile.Mapping, billingHeader[:8])
	if _, err := in.SetMapping(ctx, got.Import.ID, mapping, profile.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := in.Validate(ctx, got.Import.ID, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	imp, err := e.store.GetImport(ctx, got.Import.ID)
	if err != nil {
		t.Fatal(err)
	}
	return imp
}

func (e *billingEnv) state(t *testing.T, id string) billing.State {
	t.Helper()
	c, err := e.store.GetConnection(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	s, err := billing.DecodeState(c.State)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBillingFetchReadsChangedMonthsOnly(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	e.export.set(sep, "s1", "10", "20")
	e.export.set(oct, "o1", "30", "40", "50")
	e.export.set(nov, "n1", "5")
	e.export.set(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), "j1", "999") // not a watched month
	id := e.connect(t, billing.AWSExport, "AWS billing")

	f := e.mustFetch(t, id)
	if len(f.ImportIDs) != 3 || f.Rows[domain.KindBilling] != 6 || len(f.Notes) != 0 {
		t.Fatalf("first fetch: %+v", f)
	}
	if f.PeriodFrom == nil || !f.PeriodFrom.Equal(time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)) || f.PeriodTo == nil || !f.PeriodTo.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("period: %v to %v", f.PeriodFrom, f.PeriodTo)
	}
	imp, err := e.store.GetImport(ctx, f.ImportIDs[1])
	if err != nil || imp.ConflictChoice != domain.ConflictReplaceAll || imp.InputMethod != domain.InputConnector || imp.SourceName != "AWS billing, October 2026" {
		t.Fatalf("got %+v, %v", imp, err)
	}
	st := e.state(t, id)
	if it, ok := st.Get(oct); !ok || it.ImportID != imp.ID || it.Fingerprint != imp.Fingerprint || it.Check["etag"] != "o1" {
		t.Fatalf("state: %+v", st)
	}
	if got := e.total(t, oct); got != "120.00" {
		t.Fatalf("October: %s", got)
	}

	if f := e.mustFetch(t, id); len(f.ImportIDs) != 0 || len(f.Notes) != 0 {
		t.Fatalf("no change: %+v", f)
	}

	// A restated month with fewer rows lowers the totals.
	e.export.set(oct, "o2", "30", "40")
	if f := e.mustFetch(t, id); len(f.ImportIDs) != 1 || f.Rows[domain.KindBilling] != 2 {
		t.Fatalf("restated: %+v", f)
	}
	if got := e.total(t, oct); got != "70.00" {
		t.Fatalf("October after the restatement: %s", got)
	}

	// The same bytes with a new ETag make no import, and the state gets the new ETag.
	e.export.set(oct, "o3", "30", "40")
	if f := e.mustFetch(t, id); len(f.ImportIDs) != 0 {
		t.Fatalf("same bytes: %+v", f)
	}
	if it, _ := e.state(t, id).Get(oct); it.Check["etag"] != "o3" {
		t.Fatalf("state after the same bytes: %+v", it)
	}

	// Other bytes with the same rows make no import either.
	e.export.mu.Lock()
	m := e.export.months[billing.MonthKey(oct)]
	slices.Reverse(m.rows)
	m.etag = "o4"
	e.export.months[billing.MonthKey(oct)] = m
	e.export.mu.Unlock()
	if f := e.mustFetch(t, id); len(f.ImportIDs) != 0 {
		t.Fatalf("same rows: %+v", f)
	}
	if it, _ := e.state(t, id).Get(oct); it.Check["etag"] != "o4" {
		t.Fatalf("state after the same rows: %+v", it)
	}
	// A month with no new data keeps no import.
	imports, err := e.store.ListImports(ctx)
	if err != nil || len(imports) != 4 || slices.ContainsFunc(imports, func(i storage.Import) bool { return i.State != domain.ImportCommitted }) {
		t.Fatalf("imports: %+v, %v", imports, err)
	}
}

func TestBillingFetchKeepsTwoVersionsOfAMonth(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	file := e.userFile(t, "billing-sep.csv", sep, domain.ConflictCancel, "1", "2")
	if file.State != domain.ImportCancelled {
		t.Fatalf("got %+v", file)
	}
	file = e.userFile(t, "billing-sep-2.csv", sep, "", "1", "2")
	id := e.connect(t, billing.AWSExport, "AWS billing")
	var imports []string
	for i, amount := range []string{"10", "20", "30", "40"} {
		e.export.set(sep, fmt.Sprintf("e%d", i), amount)
		f := e.mustFetch(t, id)
		if len(f.ImportIDs) != 1 {
			t.Fatalf("fetch %d: %+v", i, f)
		}
		if i == 0 && (len(f.Notes) != 1 || f.Notes[0] != "The fetch replaced September 2026 of the file billing-sep-2.csv. Totals changed by +7.00 USD.") {
			t.Fatalf("notes: %q", f.Notes)
		}
		imports = append(imports, f.ImportIDs[0])
	}
	states := map[string]domain.ImportState{}
	for _, id := range append(imports, file.ID) {
		imp, err := e.store.GetImport(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		states[id] = imp.State
	}
	want := map[string]domain.ImportState{imports[0]: domain.ImportDeleted, imports[1]: domain.ImportDeleted, imports[2]: domain.ImportCommitted,
		imports[3]: domain.ImportCommitted, file.ID: domain.ImportCommitted}
	if !maps.Equal(states, want) {
		t.Fatalf("got %v, want %v", states, want)
	}
	events, err := e.store.ImportEvents(ctx, imports[0])
	if err != nil || events[len(events)-1].Note != "Replaced by a later fetch" {
		t.Fatalf("events: %+v %v", events, err)
	}
	if _, err := os.Stat(e.store.ImportArchiveDir(imports[0])); !os.IsNotExist(err) {
		t.Fatalf("the archive of a dropped version stays: %v", err)
	}
	if got := e.total(t, sep); got != "40.00" {
		t.Fatalf("September: %s", got)
	}
	// The deletion of the active import restores the import before it, and then the file.
	if _, err := e.s.opts.Ingest.Delete(ctx, imports[3], func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := e.total(t, sep); got != "30.00" {
		t.Fatalf("after the first deletion: %s", got)
	}
	if _, err := e.s.opts.Ingest.Delete(ctx, imports[2], func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := e.total(t, sep); got != "3.00" {
		t.Fatalf("after the second deletion: %s", got)
	}
}

func TestUserFileInAMonthOfABillingConnection(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	e.export.set(sep, "s1", "10", "20")
	id := e.connect(t, billing.AWSExport, "AWS billing")
	e.mustFetch(t, id)

	// A file with new rows only still gets the question. Its rows stay new, so they are not changed rows.
	imp := e.validatedFile(t, "billing-sep.csv", sep, "1", "2", "3")
	if imp.RowsConflict != 0 || imp.RowsNew != 3 || len(imp.Partitions) != 1 || imp.Partitions[0].HeldBy == nil ||
		imp.Partitions[0].HeldBy.Kind != storage.HolderBillingConnection || imp.Partitions[0].HeldBy.Name != "AWS billing" {
		t.Fatalf("got %+v", imp)
	}
	err := e.s.opts.Ingest.CheckCommit(ctx, imp.ID, "")
	if de, ok := domain.AsError(err); !ok || de.Detail != "September 2026 of account 111122223333 comes from the connection AWS billing." {
		t.Fatalf("the commit needs a choice: %v", err)
	}
	if err := e.s.opts.Ingest.Commit(ctx, imp.ID, "", func(int, string) {}); err == nil {
		t.Fatal("the commit needs a choice")
	}
	var changed bytes.Buffer
	if err := e.store.WriteChangedRowsCSV(ctx, imp.ID, &changed); err != nil || bytes.Count(changed.Bytes(), []byte("\n")) != 1 {
		t.Fatalf("changed rows: %q %v", changed.String(), err)
	}
	if err := e.s.opts.Ingest.Commit(ctx, imp.ID, domain.ConflictSkip, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := e.total(t, sep); got != "30.00" {
		t.Fatalf("skip: %s", got)
	}
	if imp, err := e.store.GetImport(ctx, imp.ID); err != nil || imp.ConflictChoice != domain.ConflictSkip || imp.Partitions[0].Replaced {
		t.Fatalf("after the skip: %+v %v", imp, err)
	}
	e.userFile(t, "billing-sep-2.csv", sep, domain.ConflictReplace, "1", "2", "4")
	if got := e.total(t, sep); got != "7.00" {
		t.Fatalf("replace: %s", got)
	}
	// The next fetch with no change keeps the file.
	if f := e.mustFetch(t, id); len(f.ImportIDs) != 0 {
		t.Fatalf("got %+v", f)
	}
	if got := e.total(t, sep); got != "7.00" {
		t.Fatalf("after the fetch: %s", got)
	}
}

func TestBillingFetchChecksPeriodsAndOtherConnections(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	e.export.set(sep, "s1", "10")
	first := e.connect(t, billing.AWSExport, "AWS CUR")
	e.mustFetch(t, first)

	second := e.connect(t, billing.AWSExport, "AWS billing")
	f := e.fetch(t, second)
	if f.Status != domain.JobFailed || f.Error.Detail != "September 2026 of account 111122223333 comes from the connection AWS CUR." ||
		f.Error.Fix != "Delete one of the two connections." || len(f.ImportIDs) != 0 {
		t.Fatalf("got %+v %+v", f, f.Error)
	}
	if st := e.state(t, second); len(st.Months) != 0 {
		t.Fatalf("a failed fetch stored the state: %+v", st)
	}

	e.export.period = "2026-10-01"
	e.export.set(sep, "s2", "11")
	f = e.fetch(t, first)
	if f.Status != domain.JobFailed || f.Error.Detail != "September 2026 has charges of another billing period." || f.Error.Fix != "Import this month as a file." {
		t.Fatalf("got %+v %+v", f, f.Error)
	}
	imports, err := e.store.ListImports(ctx)
	if err != nil || imports[0].State != domain.ImportCancelled {
		t.Fatalf("the import stays: %+v %v", imports[0], err)
	}
	if got := e.total(t, sep); got != "10.00" {
		t.Fatalf("September: %s", got)
	}
}

func TestQuickStartTotals(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	e.quick.set(sep, "q1", "100")
	e.quick.set(oct, "q2", "200")
	e.quick.set(nov, "q3", "300")
	quick := e.connect(t, billing.AWSCostAPI, "AWS cost totals")
	if f := e.mustFetch(t, quick); len(f.ImportIDs) != 3 {
		t.Fatalf("got %+v", f)
	}
	var origin string
	if err := e.store.DB().QueryRowContext(ctx, "SELECT string_agg(DISTINCT origin_kind) FROM daily_cost").Scan(&origin); err != nil || origin != "totals" {
		t.Fatalf("origin kind: %q %v", origin, err)
	}

	// An export replaces the totals of a month, with a note.
	e.export.set(oct, "o1", "150", "40")
	export := e.connect(t, billing.AWSExport, "AWS billing")
	f := e.mustFetch(t, export)
	if len(f.Notes) != 1 || f.Notes[0] != "The fetch replaced October 2026 of the quick start AWS cost totals. Totals changed by −10.00 USD." {
		t.Fatalf("notes: %q", f.Notes)
	}
	// A user file replaces the totals with no question, also with skip.
	imp := e.validatedFile(t, "billing-sep.csv", sep, "1")
	if imp.RowsConflict != 0 || imp.Partitions[0].HeldBy == nil || imp.Partitions[0].HeldBy.Kind != storage.HolderQuickStart {
		t.Fatalf("got %+v", imp)
	}
	if err := e.s.opts.Ingest.Commit(ctx, imp.ID, domain.ConflictSkip, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := e.total(t, sep); got != "1.00" {
		t.Fatalf("September: %s", got)
	}
	// The next fetch of the quick start skips the held months.
	e.quick.set(sep, "q4", "101")
	e.quick.set(oct, "q5", "201")
	f = e.mustFetch(t, quick)
	want := []string{"The quick start skips September 2026, because the file billing-sep.csv has it.",
		"The quick start skips October 2026, because the connection AWS billing has it."}
	if len(f.ImportIDs) != 0 || !slices.Equal(f.Notes, want) {
		t.Fatalf("got %+v, notes %q", f, f.Notes)
	}
	if got := e.total(t, oct); got != "190.00" {
		t.Fatalf("October: %s", got)
	}
	if err := e.store.DB().QueryRowContext(ctx, "SELECT string_agg(DISTINCT origin_kind ORDER BY origin_kind) FROM daily_cost").Scan(&origin); err != nil ||
		origin != "line_items,totals" {
		t.Fatalf("origin kinds: %q %v", origin, err)
	}
	// A deletion of the export import makes the totals active again.
	if _, err := e.s.opts.Ingest.Delete(ctx, e.lastImport(t, export), func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := e.total(t, oct); got != "200.00" {
		t.Fatalf("October after the deletion: %s", got)
	}
}

func (e *billingEnv) lastImport(t *testing.T, connectionID string) string {
	t.Helper()
	list, err := e.store.ListFetchRuns(context.Background(), connectionID, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range list {
		if len(f.ImportIDs) > 0 {
			return f.ImportIDs[len(f.ImportIDs)-1]
		}
	}
	t.Fatal("no import")
	return ""
}

func TestQuickStartDropsAMonthThatAnotherImportTookDuringTheRead(t *testing.T) {
	e := newBillingEnv(t)
	e.quick.set(sep, "q1", "100")
	e.quick.set(oct, "q2", "200")
	quick := e.connect(t, billing.AWSCostAPI, "AWS cost totals")
	e.mustFetch(t, quick)
	before := e.state(t, quick)
	e.userFile(t, "billing-sep.csv", sep, "", "1")
	// The fake then reads September as if the file came after its check.
	e.quick.ignoreHolder = true
	e.quick.set(sep, "q3", "101")
	f := e.mustFetch(t, quick)
	if len(f.ImportIDs) != 0 || !slices.Equal(f.Notes, []string{"The quick start skips September 2026, because the file billing-sep.csv has it."}) {
		t.Fatalf("got %+v %q", f, f.Notes)
	}
	if got := e.total(t, sep); got != "1.00" {
		t.Fatalf("September: %s", got)
	}
	after := e.state(t, quick)
	if a, _ := after.Get(sep); a.Check["etag"] != "q1" || !slices.EqualFunc(before.Months, after.Months, func(x, y billing.Item) bool {
		return x.Month == y.Month && x.ImportID == y.ImportID && maps.Equal(x.Check, y.Check)
	}) {
		t.Fatalf("the state changed: %+v", after)
	}
}

// A deleted billing connection does not hold its months. A new connection of the account replaces them with the note,
// and the note names the import, never the connection type (section 5.12.2).
func TestBillingFetchReplacesTheMonthsOfADeletedConnection(t *testing.T) {
	for _, purge := range []bool{false, true} {
		e := newBillingEnv(t)
		ctx := context.Background()
		e.export.set(sep, "s1", "10")
		first := e.connect(t, billing.AWSExport, "AWS CUR")
		e.mustFetch(t, first)
		remove := e.s.Remove
		if purge {
			remove = e.s.Purge
		}
		if err := remove(ctx, first); err != nil {
			t.Fatal(err)
		}
		e.export.set(sep, "s2", "10", "5")
		second := e.connect(t, billing.AWSExport, "AWS billing")
		f := e.mustFetch(t, second)
		want := "The fetch replaced September 2026 of the file AWS CUR, September 2026. Totals changed by +5.00 USD."
		if len(f.ImportIDs) != 1 || !slices.Equal(f.Notes, []string{want}) {
			t.Fatalf("purge %t: got %+v, notes %q", purge, f, f.Notes)
		}
		if got := e.total(t, sep); got != "15.00" {
			t.Fatalf("purge %t: September: %s", purge, got)
		}
	}
}

// A month with the same rows as a user file replaces the file, so that a later deletion of the file keeps the month
// (section 5.12.3, "No new data").
func TestBillingFetchReplacesAUserFileWithTheSameRows(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	file := e.userFile(t, "billing-sep.csv", sep, "", "10")
	e.export.set(sep, "s1", "10")
	e.export.mu.Lock()
	m := e.export.months[billing.MonthKey(sep)]
	m.rows[0][8] = "" // no line ID, so the rows have the row keys of the file
	e.export.months[billing.MonthKey(sep)] = m
	e.export.mu.Unlock()
	id := e.connect(t, billing.AWSExport, "AWS billing")
	f := e.mustFetch(t, id)
	if len(f.ImportIDs) != 1 || !slices.Equal(f.Notes, []string{"The fetch replaced September 2026 of the file billing-sep.csv. Totals changed by 0.00 USD."}) {
		t.Fatalf("got %+v, notes %q", f, f.Notes)
	}
	if _, err := e.s.opts.Ingest.Delete(ctx, file.ID, func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := e.total(t, sep); got != "10.00" {
		t.Fatalf("September after the deletion of the file: %s", got)
	}
}

// A month from which the provider removed an account replaces the records of that account too. Deletions and the
// cleanup of earlier versions restore the correct records (section 5.12.2).
func TestBillingFetchReplacesARemovedAccount(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	// setOther gives the month its rows, and moves the first n rows to another account.
	setOther := func(etag string, n int, amounts ...string) {
		e.export.set(sep, etag, amounts...)
		e.export.mu.Lock()
		defer e.export.mu.Unlock()
		for _, row := range e.export.months[billing.MonthKey(sep)].rows[:n] {
			row[6] = "999988887777"
		}
	}
	e.userFile(t, "billing-sep.csv", sep, "", "7")
	id := e.connect(t, billing.AWSExport, "AWS billing")
	setOther("e1", 1, "10", "20")
	e.mustFetch(t, id)
	if got := e.total(t, sep); got != "20.00" {
		t.Fatalf("first fetch: %s", got)
	}
	var imports []string
	for i, amount := range []string{"11", "12", "13"} {
		setOther(fmt.Sprintf("e%d", i+2), 1, amount)
		f := e.mustFetch(t, id)
		if got := e.total(t, sep); got != "none" {
			t.Fatalf("fetch %d: the removed account has %s", i, got)
		}
		imports = append(imports, f.ImportIDs[0])
	}
	// The cleanup dropped the first two fetches. The deletion of the last two fetches restores the file.
	change := func(id string) string {
		totals, err := e.store.DeleteChange(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var texts []string
		for _, x := range totals {
			texts = append(texts, x.Amount.Round(2).String())
		}
		return strings.Join(texts, " ")
	}
	if got := change(imports[1]); got != "" {
		t.Fatalf("the deletion of a replaced fetch changes the totals by %s", got)
	}
	if _, err := e.s.opts.Ingest.Delete(ctx, imports[2], func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := e.total(t, sep); got != "none" {
		t.Fatalf("after the first deletion: %s", got)
	}
	if got := change(imports[1]); got != "-5.00" {
		t.Fatalf("the deletion of the active fetch changes the totals by %s", got)
	}
	if _, err := e.s.opts.Ingest.Delete(ctx, imports[1], func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	if got := e.total(t, sep); got != "7.00" {
		t.Fatalf("after the second deletion: %s", got)
	}
}

// A partition with no earlier records is not replaced, so the import page does not offer to restore 0 records.
func TestBillingFetchMarksOnlyReplacedPartitions(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	id := e.connect(t, billing.AWSExport, "AWS billing")
	e.export.set(sep, "e1", "10")
	first := e.mustFetch(t, id).ImportIDs[0]
	e.export.set(sep, "e2", "20")
	second := e.mustFetch(t, id).ImportIDs[0]
	for x, want := range map[string]bool{first: false, second: true} {
		imp, err := e.store.GetImport(ctx, x)
		if err != nil || imp.Partitions[0].Replaced != want {
			t.Fatalf("import %s: %+v %v", x, imp.Partitions, err)
		}
	}
}

// The coverage names the quick start of the totals of each account. A permanent delete removes the name.
func TestTotalsConnectionsNameTheQuickStart(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	e.quick.set(sep, "q1", "100")
	quick := e.connect(t, billing.AWSCostAPI, "AWS cost totals")
	e.mustFetch(t, quick)
	names, err := e.store.TotalsConnections(ctx)
	if err != nil || !maps.Equal(names, map[storage.AccountKey]string{{Provider: "AWS", BillingAccountID: "111122223333"}: "AWS cost totals"}) {
		t.Fatalf("got %v, %v", names, err)
	}
	if err := e.s.Purge(ctx, quick); err != nil {
		t.Fatal(err)
	}
	if names, err := e.store.TotalsConnections(ctx); err != nil || len(names) != 0 {
		t.Fatalf("after the permanent delete: %v, %v", names, err)
	}
}

func TestTheViewHasTheWatchedMonths(t *testing.T) {
	e := newBillingEnv(t)
	v, err := e.s.Get(context.Background(), e.connect(t, billing.AWSExport, "AWS billing"))
	if err != nil || !slices.Equal(v.WatchedMonths, []string{"2026-08", "2026-09", "2026-10", "2026-11"}) {
		t.Fatalf("got %q, %v", v.WatchedMonths, err)
	}
	months, err := watchedMonths(json.RawMessage(`{"history_months": 0}`), time.Date(2026, 11, 3, 8, 0, 0, 0, time.UTC))
	if err != nil || !slices.Equal(months, []string{"2026-10", "2026-11"}) {
		t.Fatalf("until day 15: got %q, %v", months, err)
	}
}

func TestDeletionOfAnEmptyMonthMakesTheNextFetchReadIt(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	e.export.set(sep, "s1", "10")
	e.export.set(oct, "o1", "30")
	id := e.connect(t, billing.AWSExport, "AWS billing")
	f := e.mustFetch(t, id)
	if len(f.ImportIDs) != 2 {
		t.Fatalf("first fetch: %+v", f)
	}
	// September becomes empty, so the state forgets it. October keeps its state.
	if _, err := e.s.opts.Ingest.Delete(ctx, f.ImportIDs[0], func(int, string) {}); err != nil {
		t.Fatal(err)
	}
	st := e.state(t, id)
	if _, ok := st.Get(sep); ok {
		t.Fatalf("the state keeps the empty month: %+v", st)
	}
	if _, ok := st.Get(oct); !ok {
		t.Fatalf("the state lost October: %+v", st)
	}
	if f := e.mustFetch(t, id); len(f.ImportIDs) != 1 {
		t.Fatalf("the next fetch did not read September again: %+v", f)
	}
	if got := e.total(t, sep); got != "10.00" {
		t.Fatalf("September: %s", got)
	}
}

func TestDeletionThatRestoresAFileKeepsTheMonth(t *testing.T) {
	e := newBillingEnv(t)
	ctx := context.Background()
	file := e.userFile(t, "billing-sep.csv", sep, "", "1", "2")
	id := e.connect(t, billing.AWSExport, "AWS billing")
	e.export.set(sep, "s1", "10")
	f := e.mustFetch(t, id)
	if len(f.ImportIDs) != 1 {
		t.Fatalf("fetch: %+v", f)
	}
	months, err := e.s.opts.Ingest.Delete(ctx, f.ImportIDs[0], func(int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.state(t, id).Get(sep); !ok || len(months) != 0 {
		t.Fatalf("the state forgot a month that the file still has: %v", months)
	}
	if f := e.mustFetch(t, id); len(f.ImportIDs) != 0 {
		t.Fatalf("the fetch read an unchanged month: %+v", f)
	}
	// The deletion of the file that held the month leaves the month empty, so the next fetch reads it again.
	months, err = e.s.opts.Ingest.Delete(ctx, file.ID, func(int, string) {})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := e.state(t, id).Get(sep); ok || !slices.EqualFunc(months, []time.Time{sep}, time.Time.Equal) {
		t.Fatalf("the state keeps the empty month, or the deletion names other months: %v", months)
	}
	if f := e.mustFetch(t, id); len(f.ImportIDs) != 1 {
		t.Fatalf("the next fetch did not read September again: %+v", f)
	}
}

// TestDeletionsAfterAReplacedFileClearTheMonth: fetch v1, a user file replaces v1, fetch v2 replaces the file, and the
// version cleanup deletes v1. Both orders of the deletion of v2 and of the file leave the month empty. The state then
// forgets the month, so the next fetch reads it again.
func TestDeletionsAfterAReplacedFileClearTheMonth(t *testing.T) {
	for _, order := range []string{"fetch first", "file first"} {
		t.Run(order, func(t *testing.T) {
			e := newBillingEnv(t)
			ctx := context.Background()
			id := e.connect(t, billing.AWSExport, "AWS billing")
			e.export.set(sep, "s1", "10")
			v1 := e.mustFetch(t, id).ImportIDs[0]
			file := e.userFile(t, "billing-sep.csv", sep, domain.ConflictReplace, "1", "2")
			e.export.set(sep, "s2", "20")
			f := e.mustFetch(t, id)
			if len(f.ImportIDs) != 1 {
				t.Fatalf("second fetch: %+v", f)
			}
			v2 := f.ImportIDs[0]
			if imp, err := e.store.GetImport(ctx, v1); err != nil || imp.State != domain.ImportDeleted {
				t.Fatalf("the cleanup kept v1: %+v, %v", imp, err)
			}
			first, second := v2, file.ID
			if order == "file first" {
				first, second = file.ID, v2
			}
			if _, err := e.s.opts.Ingest.Delete(ctx, first, func(int, string) {}); err != nil {
				t.Fatal(err)
			}
			if _, ok := e.state(t, id).Get(sep); !ok {
				t.Fatal("the state forgot a month that still has records")
			}
			if _, err := e.s.opts.Ingest.Delete(ctx, second, func(int, string) {}); err != nil {
				t.Fatal(err)
			}
			if _, ok := e.state(t, id).Get(sep); ok {
				t.Fatal("the state keeps the empty month")
			}
			if f := e.mustFetch(t, id); len(f.ImportIDs) != 1 {
				t.Fatalf("the next fetch did not read September again: %+v", f)
			}
			if got := e.total(t, sep); got != "20.00" {
				t.Fatalf("September: %s", got)
			}
		})
	}
}

func TestNoDataBeforeNoteOnlyWithoutOtherImports(t *testing.T) {
	aug := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	note := billing.NoDataBeforeNote(oct)
	for _, held := range []bool{false, true} {
		e := newBillingEnv(t)
		if held {
			e.quick.set(aug, "q1", "100")
			e.quick.set(sep, "q2", "200")
			e.mustFetch(t, e.connect(t, billing.AWSCostAPI, "AWS cost totals"))
		}
		e.export.set(oct, "o1", "30")
		e.export.notes = []string{note}
		f := e.mustFetch(t, e.connect(t, billing.AWSExport, "AWS billing"))
		if got := slices.Contains(f.Notes, note); got == held {
			t.Errorf("held %v: notes %q", held, f.Notes)
		}
	}
}

func TestFailedFetchKeepsNoNotes(t *testing.T) {
	e := newBillingEnv(t)
	e.export.set(sep, "s1", "10")
	e.export.period = "2026-10-01"
	e.export.notes = []string{billing.NoDataBeforeNote(sep)}
	f := e.fetch(t, e.connect(t, billing.AWSExport, "AWS billing"))
	if f.Status != domain.JobFailed || len(f.Notes) != 0 {
		t.Fatalf("got %+v", f)
	}
}
