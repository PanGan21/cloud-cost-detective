// Package reports makes reports from a snapshot of the findings and the
// analytics results, and stores the snapshots. It renders them as HTML,
// Markdown, CSV, or JSON with the protections of each format (section 5.7).
package reports

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/analytics"
	"github.com/PanGan21/cloud-cost-detective/internal/detection"
	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/findings"
	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// Service makes, stores, and renders the reports of one workspace.
type Service struct {
	store    *storage.Store
	engine   *analytics.Engine
	findings *findings.Service
	// ai writes the AI paragraphs. It is nil when the tool has no AI assistant.
	ai Explainer
	// mu makes two exports take turns, so that they do not give one pseudonym to two IDs.
	mu sync.Mutex
}

// New returns the reports service of a workspace. ai writes the AI paragraphs, or is nil.
func New(store *storage.Store, engine *analytics.Engine, f *findings.Service, ai Explainer) *Service {
	return &Service{store: store, engine: engine, findings: f, ai: ai}
}

// Options are the choices of a report. Zero values use the defaults of section 5.7.
type Options struct {
	Period        *domain.Period
	ComparePeriod *domain.Period
	// Statuses nil gives the default statuses. An empty, non-nil list is not valid.
	Statuses []domain.ReviewStatus
	Format   domain.ReportFormat
	Redact   bool
	// AI includes one AI paragraph for each currency (section 5.7, "AI text").
	AI bool
	// AcceptProvider records the consent of the user for the endpoint of the AI provider.
	AcceptProvider bool
	// TimeZone is the IANA reporting time zone of the export time. Empty gives UTC.
	TimeZone string
}

// DefaultStatuses are the review statuses of a report when the user selects none.
func DefaultStatuses() []domain.ReviewStatus {
	return []domain.ReviewStatus{domain.ReviewOpen, domain.ReviewAcknowledged, domain.ReviewResolved}
}

// changesBy is the dimension of the top changes, the same as the bridge chart of the Overview.
const changesBy = domain.DimensionService

// changeCount is the number of top changes in each currency.
const changeCount = 5

// errNoData is the error of a report on a workspace with no cost data.
var errNoData = domain.Errorf(domain.KindConflict, "Import a billing file or try the sample data first.",
	"The workspace has no cost data to report on.")

var errNoReport = domain.Errorf(domain.KindNotFound, "Open the list of earlier reports to see the reports that exist.",
	"This report does not exist.")

// Create makes a snapshot with the options and stores it as a new report.
func (s *Service) Create(ctx context.Context, o Options) (storage.Report, error) {
	if err := s.checkAI(ctx, o); err != nil {
		return storage.Report{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, err := s.build(ctx, o, true)
	if err != nil {
		return storage.Report{}, err
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return storage.Report{}, fmt.Errorf("save report: %w", err)
	}
	r := storage.Report{
		ID: storage.NewID(), CreatedAt: snap.CreatedAt, Format: formatOf(o.Format), Period: snap.Period,
		ComparePeriod: snap.ComparePeriod, Statuses: snap.Statuses, Redacted: snap.Redacted, AIText: o.AI,
		FindingCount: len(snap.Findings), Snapshot: data,
	}
	if err := s.store.CreateReport(ctx, r); err != nil {
		return storage.Report{}, err
	}
	return r, nil
}

// checkAI fails when a report cannot have AI text: the assistant is not ready,
// the endpoint needs consent, or the format has no answers.
func (s *Service) checkAI(ctx context.Context, o Options) error {
	if !o.AI {
		return nil
	}
	if formatOf(o.Format) == domain.ReportCSV {
		return domain.Errorf(domain.KindInvalid, "Choose HTML, Markdown, or JSON for AI explanations.",
			"A CSV report has one row for each finding and no AI explanations.")
	}
	if s.ai == nil {
		return domain.Errorf(domain.KindConflict, "Export without AI explanations.", "AI explanations are not available.")
	}
	return s.ai.Check(ctx, o.AcceptProvider)
}

// Preview returns the title and the HTML start of the report with the options.
// It stores nothing, also no new pseudonyms. It never calls the model.
func (s *Service) Preview(ctx context.Context, o Options) (string, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, err := s.build(ctx, o, false)
	if err != nil {
		return "", nil, err
	}
	if err := printable(&snap); err != nil {
		return "", nil, err
	}
	html, err := renderHTML(snap, true)
	return snap.Title, html, err
}

// List returns the stored reports, newest first.
func (s *Service) List(ctx context.Context) ([]storage.Report, error) {
	return s.store.Reports(ctx)
}

// File is a rendered report.
type File struct {
	Name      string
	MediaType string
	Body      []byte
}

// Download renders a stored report again from its snapshot, in its format.
func (s *Service) Download(ctx context.Context, id string) (File, error) {
	r, err := s.report(ctx, id)
	if err != nil {
		return File{}, err
	}
	var snap Snapshot
	if err := json.Unmarshal(r.Snapshot, &snap); err != nil {
		return File{}, fmt.Errorf("read the snapshot of report %s: %w", id, err)
	}
	if snap.SavingsTotals == nil {
		snap.SavingsTotals = savingsTotals(snap)
	}
	body, err := render(snap, r.Format)
	if err != nil {
		return File{}, err
	}
	return File{Name: FileName(r.Period, r.Format, r.Redacted), MediaType: mediaType(r.Format), Body: body}, nil
}

// Delete deletes a report. Restore undoes it until the next delete or the next server start.
func (s *Service) Delete(ctx context.Context, id string) error {
	return notFound(s.store.DeleteReport(ctx, id, time.Now().UTC()))
}

// Restore undoes the delete of a report.
func (s *Service) Restore(ctx context.Context, id string) (storage.Report, error) {
	if err := notFound(s.store.RestoreReport(ctx, id)); err != nil {
		return storage.Report{}, err
	}
	return s.report(ctx, id)
}

func (s *Service) report(ctx context.Context, id string) (storage.Report, error) {
	r, err := s.store.GetReport(ctx, id)
	return r, notFound(err)
}

func notFound(err error) error {
	if errors.Is(err, storage.ErrNotFound) {
		return errNoReport
	}
	return err
}

func formatOf(f domain.ReportFormat) domain.ReportFormat {
	if f == "" {
		return domain.ReportHTML
	}
	return f
}

// build makes the snapshot of a report. With redaction, save tells whether it stores new pseudonyms.
func (s *Service) build(ctx context.Context, o Options, save bool) (Snapshot, error) {
	if !formatOf(o.Format).Valid() {
		return Snapshot{}, domain.Errorf(domain.KindInvalid, "Use html, md, csv, or json.", "%q is not a report format.", o.Format)
	}
	statuses, err := statusesOf(o.Statuses)
	if err != nil {
		return Snapshot{}, err
	}
	cov, err := s.engine.Coverage(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	if cov.Empty {
		return Snapshot{}, errNoData
	}
	period := LastFullMonth(*cov.ReferenceDate)
	if o.Period != nil {
		period = *o.Period
	}
	compare := PeriodBefore(period)
	if o.ComparePeriod != nil {
		compare = *o.ComparePeriod
	}
	if err := CheckPeriods(period, compare); err != nil {
		return Snapshot{}, err
	}
	if o.TimeZone != "" {
		if err := domain.ValidateTimeZone(o.TimeZone); err != nil {
			return Snapshot{}, domain.Errorf(domain.KindInvalid, "Choose a time zone in Settings.", "%s", err.Error())
		}
	}
	snap := Snapshot{
		Version: snapshotVersion, Title: Title(period), CreatedAt: time.Now().UTC(), TimeZone: o.TimeZone, Period: period, ComparePeriod: compare,
		Statuses: statuses, Redacted: o.Redact, Measure: domain.MeasureEffective, ReferenceDate: *cov.ReferenceDate,
		ChangesBy: changesBy, Method: method,
	}
	if err := s.addAnalytics(ctx, &snap, cov); err != nil {
		return Snapshot{}, err
	}
	// An export of a period with no data stops here, before redaction can store stand-in names.
	if save && snap.Coverage.Period.DaysWithData == 0 {
		return Snapshot{}, domain.Errorf(domain.KindConflict, "The data covers "+PeriodText(dataSpan(snap.Coverage))+". Choose a period in that range.",
			"No cost data in %s.", PeriodText(snap.Period))
	}
	if err := s.addFindings(ctx, &snap); err != nil {
		return Snapshot{}, err
	}
	if o.AI && save {
		// The paragraphs have the real names, so that the redaction below treats them as the other texts.
		if snap.AI, err = s.ai.Explain(ctx, snap.Period, snap.ComparePeriod, currencies(snap.Spend)); err != nil {
			return Snapshot{}, err
		}
	}
	snap.AIAtExport = o.AI && !save
	if o.Redact {
		if err := s.redact(ctx, &snap, save); err != nil {
			return Snapshot{}, err
		}
	}
	return snap, nil
}

// currencies returns the currencies of the spend, in order, each one time.
func currencies(spend []SpendGroup) []domain.Currency {
	var out []domain.Currency
	for _, g := range spend {
		if !slices.Contains(out, g.Currency) {
			out = append(out, g.Currency)
		}
	}
	return out
}

func statusesOf(in []domain.ReviewStatus) ([]domain.ReviewStatus, error) {
	if in == nil {
		return DefaultStatuses(), nil
	}
	if len(in) == 0 {
		return nil, domain.Errorf(domain.KindInvalid, "Select at least one status.", "The report has no finding statuses.")
	}
	for _, st := range in {
		if !st.Valid() {
			return nil, domain.Errorf(domain.KindInvalid, "Use open, acknowledged, dismissed, or resolved.", "%q is not a finding status.", st)
		}
	}
	return in, nil
}

// CheckPeriods refuses a comparison period that does not end before the report period starts.
func CheckPeriods(period, compare domain.Period) error {
	var detail string
	switch {
	case period.Equal(compare):
		detail = "The comparison period is the same as the report period."
	case compare.From.Compare(period.To) > 0:
		detail = "The comparison period comes after the report period."
	case compare.To.Compare(period.From) >= 0:
		detail = "The comparison period overlaps the report period."
	default:
		return nil
	}
	return domain.Errorf(domain.KindInvalid, "Choose a comparison period that ends before "+dayText(period.From)+".", "%s", detail)
}

// LastFullMonth is the default period: the month of the reference date when
// the reference date is its last day, and else the month before.
func LastFullMonth(ref domain.Date) domain.Period {
	m := MonthOf(ref)
	if m.To.Compare(ref) == 0 {
		return m
	}
	return MonthOf(m.From.AddDays(-1))
}

// MonthOf is the calendar month that holds d.
func MonthOf(d domain.Date) domain.Period {
	t := d.Time()
	return domain.Period{From: domain.NewDate(t.Year(), t.Month(), 1), To: domain.NewDate(t.Year(), t.Month()+1, 0)}
}

// wholeMonths is the number of calendar months in p. It is 0 when p does not
// start on the first day of a month and end on the last day of a month.
func wholeMonths(p domain.Period) int {
	if MonthOf(p.From).From.Compare(p.From) != 0 || MonthOf(p.To).To.Compare(p.To) != 0 {
		return 0
	}
	from, to := p.From.Time(), p.To.Time()
	return (to.Year()-from.Year())*12 + int(to.Month()) - int(from.Month()) + 1
}

func wholeMonth(p domain.Period) bool { return wholeMonths(p) == 1 }

// PeriodBefore is the same number of whole months just before a period of
// whole months. For other periods, it is the same number of days just before the period.
func PeriodBefore(p domain.Period) domain.Period {
	if n := wholeMonths(p); n > 0 {
		t := p.From.Time()
		return domain.Period{From: domain.NewDate(t.Year(), t.Month()-time.Month(n), 1), To: p.From.AddDays(-1)}
	}
	return domain.Period{From: p.From.AddDays(-p.Days()), To: p.From.AddDays(-1)}
}

func (s *Service) addAnalytics(ctx context.Context, snap *Snapshot, cov analytics.Coverage) error {
	opts := analytics.QueryOptions{Measure: domain.MeasureEffective, TagValues: domain.TagValuesAsCharged}
	sum, err := s.engine.Summary(ctx, analytics.SummaryRequest{QueryOptions: opts, Period: snap.Period})
	if err != nil {
		return err
	}
	cmp, err := s.engine.Compare(ctx, analytics.CompareRequest{QueryOptions: opts, PeriodA: snap.ComparePeriod, PeriodB: snap.Period})
	if err != nil {
		return err
	}
	trend, err := s.engine.Trend(ctx, analytics.TrendRequest{QueryOptions: opts, Period: snap.Period, Grain: domain.GrainDay})
	if err != nil {
		return err
	}
	changesA, changesB, sameDays := analytics.SameDays(snap.ComparePeriod, snap.Period, snap.ReferenceDate)
	changes, err := s.engine.Contributors(ctx, analytics.ContributorsRequest{
		QueryOptions: opts, PeriodA: changesA, PeriodB: changesB, Dimension: changesBy, Limit: changeCount,
	})
	if err != nil {
		return err
	}
	if sameDays {
		snap.ChangesPeriods = []analytics.PeriodStatus{changes.PeriodA, changes.PeriodB}
	}
	if snap.ChangesTotals, err = s.namedTotals(ctx, changes.TotalsAccounts); err != nil {
		return err
	}
	snap.Coverage = coverageOf(cov, cmp)
	snap.Spend = spendOf(sum, cmp)
	snap.Daily, snap.Changes = trend.Groups, changes.Groups
	// The main currency comes first, as on the Overview.
	order := cov.CurrencyOrder()
	slices.SortStableFunc(snap.Spend, func(a, b SpendGroup) int { return order(a.Currency, b.Currency) })
	slices.SortStableFunc(snap.Daily, func(a, b analytics.TrendGroup) int { return order(a.Currency, b.Currency) })
	slices.SortStableFunc(snap.Changes, func(a, b analytics.ContributorsGroup) int { return order(a.Currency, b.Currency) })
	return nil
}

// namedTotals gives each account with the totals of a quick start the name of that quick start.
func (s *Service) namedTotals(ctx context.Context, accounts []analytics.TotalsAccount) ([]analytics.TotalsAccount, error) {
	if len(accounts) == 0 {
		return nil, nil
	}
	names, err := s.store.TotalsConnections(ctx)
	if err != nil {
		return nil, err
	}
	for i := range accounts {
		accounts[i].Connection = names[storage.AccountKey{Provider: accounts[i].Provider, BillingAccountID: accounts[i].BillingAccountID}]
	}
	return accounts, nil
}

func coverageOf(cov analytics.Coverage, cmp analytics.CompareResponse) Coverage {
	out := Coverage{
		FirstDate: *cov.FirstDate, DataEndDate: *cov.DataEndDate, MissingDays: cov.MissingDays, SettleWindowDays: cov.SettleWindowDays,
		Period: cmp.PeriodB, ComparePeriod: cmp.PeriodA, Accounts: make([]Account, len(cov.Accounts)),
		Currencies: cov.Currencies, TimeZones: cov.TimeZones,
		PurchasesNotSpread: cov.PurchasesNotSpread, EffectiveCostMissing: cov.EffectiveCostMissing,
	}
	for i, a := range cov.Accounts {
		out.Accounts[i] = Account{Provider: a.Provider, BillingAccountID: a.BillingAccountID, FirstDate: a.FirstDate, LastDate: a.LastDate}
	}
	return out
}

// spendOf joins the summary of the period with the comparison, for each
// currency and cost kind that has cost in either period.
func spendOf(sum analytics.SummaryResponse, cmp analytics.CompareResponse) []SpendGroup {
	byGroup := make(map[analytics.CostGroup]analytics.SummaryGroup, len(sum.Groups))
	for _, g := range sum.Groups {
		byGroup[g.CostGroup] = g
	}
	out := make([]SpendGroup, len(cmp.Groups))
	for i, g := range cmp.Groups {
		zero := domain.Money{Currency: g.Currency}
		sg, ok := byGroup[g.CostGroup]
		if !ok {
			sg = analytics.SummaryGroup{CostGroup: g.CostGroup, Gross: zero, Credits: zero, Refunds: zero, Net: zero}
		}
		out[i] = SpendGroup{
			CostGroup: g.CostGroup, Gross: sg.Gross, Credits: sg.Credits, Refunds: sg.Refunds, Net: sg.Net,
			Compare: g.Total, DataDayAverages: g.DataDayAverages,
		}
	}
	return out
}

func (s *Service) addFindings(ctx context.Context, snap *Snapshot) error {
	list, err := s.findings.ByStatus(ctx, snap.Statuses)
	if err != nil {
		return err
	}
	runs, err := s.findings.Runs(ctx, math.MaxInt32)
	if err != nil {
		return err
	}
	if len(runs) > 0 {
		snap.AnalysisRun = &AnalysisRun{ID: runs[0].ID, FinishedAt: runs[0].FinishedAt, ReferenceDate: runs[0].ReferenceDate}
	}
	byID := make(map[int64]storage.AnalysisRun, len(runs))
	for _, r := range runs {
		byID[r.ID] = r
	}
	snap.Findings = []Finding{}
	for _, d := range list {
		if !inPeriod(snap.Period, d.Finding, byID) {
			snap.FindingsOutside++
			continue
		}
		snap.Findings = append(snap.Findings, findingOf(len(snap.Findings)+1, d))
	}
	snap.SavingsTotals = savingsTotals(*snap)
	rules, err := s.findings.Rules(ctx)
	if err != nil {
		return err
	}
	snap.RulesNotRun = []RuleNote{}
	for _, r := range rules {
		if note, ok := ruleNote(r); ok {
			snap.RulesNotRun = append(snap.RulesNotRun, note)
		}
	}
	return nil
}

// inPeriod reports whether a finding belongs in the report of a period. Its
// event days must overlap the period. For a continuous finding with no event
// days, its detection span must overlap the period. The detection span starts
// at the lookback window of the run that first found the finding. It ends at
// the reference date of the run that last found it.
func inPeriod(p domain.Period, f storage.Finding, runs map[int64]storage.AnalysisRun) bool {
	if f.EventStart != nil {
		return f.EventStart.Compare(p.To) <= 0 && (f.EventEnd == nil || f.EventEnd.Compare(p.From) >= 0)
	}
	first, okFirst := runs[f.FirstSeenRun]
	last, okLast := runs[f.LastSeenRun]
	if !okFirst || !okLast || first.ReferenceDate == nil || last.ReferenceDate == nil {
		return false
	}
	from := first.ReferenceDate.AddDays(1 - max(first.LookbackDays, 1))
	return from.Compare(p.To) <= 0 && last.ReferenceDate.Compare(p.From) >= 0
}

func findingOf(rank int, d findings.Detail) Finding {
	f := d.Finding
	return Finding{
		Rank: rank, Key: f.Key, RuleID: f.RuleID, RuleName: d.RuleName, Title: f.Title, Scope: f.Scope,
		EventStart: f.EventStart, EventEnd: f.EventEnd, FirstSeenAt: f.FirstSeenAt, Status: f.Status,
		DetectionState: f.DetectionState, NoLongerDetectedAt: f.NoLongerDetectedAt, EndedByLimits: f.EndedByLimits,
		Impact: f.Impact, ImpactLabel: f.ImpactLabel, Priority: f.Priority, Confidence: f.Confidence,
		ConfidenceReasons: f.ConfidenceReasons, Risk: f.Risk, RiskReasons: f.RiskReasons, Observation: f.Observation,
		WhyItMatters: f.WhyItMatters, Evidence: f.Evidence, MissingData: f.MissingData, NextSteps: f.NextSteps,
		Review: reviewOf(d.Reviews), Savings: savingsOf(f.Savings),
	}
}

func reviewOf(reviews []storage.ReviewEvent) *Review {
	if len(reviews) == 0 {
		return nil
	}
	r := reviews[len(reviews)-1]
	return &Review{Action: r.Action, Reason: r.Reason, Note: r.Note, At: r.At}
}

// ruleNote returns the note of a rule that is off, did not run in the latest
// run, or omitted some data. A rule that no run examined yet has no note.
func ruleNote(r findings.RuleInfo) (RuleNote, bool) {
	note := RuleNote{RuleID: r.Rule.ID(), Name: r.Rule.Name()}
	switch {
	case !r.Setting.Enabled:
		note.Status, note.Reason = domain.RuleTurnedOff, detection.TurnedOffText
	case r.LastRun == nil:
		return RuleNote{}, false
	case r.LastRun.Status != domain.RuleEvaluated:
		note.Status, note.Reason, note.Notes = r.LastRun.Status, r.LastRun.Reason, r.LastRun.Notes
	case len(r.LastRun.Notes) > 0:
		note.Status, note.Notes = domain.RuleEvaluated, r.LastRun.Notes
	default:
		return RuleNote{}, false
	}
	return note, true
}
