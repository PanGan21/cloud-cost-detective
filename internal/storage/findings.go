package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// AnalysisRun is one row of the analysis_run table.
type AnalysisRun struct {
	ID         int64
	JobID      string
	StartedAt  time.Time
	FinishedAt time.Time
	// ReferenceDate is nil when the workspace had no cost data.
	ReferenceDate *domain.Date
	LookbackDays  int
	EngineVersion string
	Rules         []RuleRun
	Coverage      RunCoverage
	// NewFindings counts the findings that the run found for the first time and that no suppression hid.
	// Only AnalysisRuns sets it.
	NewFindings int
	// FindingsBack counts the findings that the run detected again after they ended, and that are open or
	// acknowledged now. Only AnalysisRuns sets it.
	FindingsBack int
}

// RuleRun is the result of one rule in one analysis run.
type RuleRun struct {
	RuleID              string                    `json:"rule_id"`
	Version             string                    `json:"version"`
	Status              domain.RuleStatus         `json:"status"`
	Reason              string                    `json:"reason,omitempty"`
	Notes               []string                  `json:"notes,omitempty"`
	Needs               []domain.DataNeed         `json:"needs"`
	HistoryDays         *int                      `json:"history_days,omitempty"`
	RequiredHistoryDays *int                      `json:"required_history_days,omitempty"`
	Params              map[string]domain.Decimal `json:"params"`
	FindingCount        int                       `json:"finding_count"`
}

// RunCoverage is the data that an analysis run read.
type RunCoverage struct {
	FirstDate   *domain.Date `json:"first_date,omitempty"`
	DataEndDate *domain.Date `json:"data_end_date,omitempty"`
	DataDays    int          `json:"data_days"`
	// Accounts holds the days that the rules read in each account and currency.
	Accounts []RunAccount `json:"accounts,omitempty"`
}

// RunAccount is the data that an analysis run read in one account and currency.
type RunAccount struct {
	Provider         string          `json:"provider"`
	BillingAccountID string          `json:"billing_account_id"`
	Currency         domain.Currency `json:"currency"`
	FirstDate        domain.Date     `json:"first_date"`
	ReferenceDate    domain.Date     `json:"reference_date"`
}

// Finding is one row of the finding table with its evidence.
type Finding struct {
	Key                string
	RuleID             string
	RuleVersion        string
	Scope              domain.Scope
	ScopeKey           string
	EventStart         *domain.Date
	EventEnd           *domain.Date
	Title              string
	Observation        domain.Observation
	WhyItMatters       string
	Params             map[string]domain.Decimal
	Confidence         domain.Confidence
	ConfidenceReasons  []string
	Risk               domain.Risk
	RiskReasons        []string
	MissingData        []string
	NextSteps          domain.NextSteps
	Impact             domain.Money
	ImpactLabel        domain.ImpactLabel
	Priority           domain.Decimal
	Status             domain.ReviewStatus
	DetectionState     domain.DetectionState
	NoLongerDetectedAt *time.Time
	// EndedByLimits is true when the run that ended the finding used other
	// limits than the run that last found it.
	EndedByLimits bool
	SuppressionID string
	FirstSeenRun  int64
	LastSeenRun   int64
	FirstSeenAt   time.Time
	UpdatedAt     time.Time
	// Evidence is empty except in the result of GetFinding.
	Evidence []domain.EvidenceItem
	// Savings is set for an optimization finding with a savings estimate.
	Savings *Savings
}

// FindingEvent is a change that an analysis run made to a finding.
type FindingEvent struct {
	FindingKey  string
	RunID       int64
	At          time.Time
	Kind        domain.FindingEventKind
	Note        string
	FromVersion string
	ToVersion   string
}

// ReviewEvent is one review action of the user.
type ReviewEvent struct {
	ID             string
	FindingKey     string
	At             time.Time
	Action         domain.ReviewAction
	Reason         domain.DismissReason
	Note           string
	PreviousStatus domain.ReviewStatus
	SuppressionID  string
	// PreviousSuppressionID is the suppression that hid the finding before the action.
	PreviousSuppressionID string
	UndoneAt              *time.Time
}

// Suppression hides new findings of one rule for one scope.
type Suppression struct {
	ID               string
	RuleID           string
	ScopeKey         string
	Scope            domain.Scope
	Reason           domain.DismissReason
	CreatedAt        time.Time
	ExpiresAt        *time.Time
	SourceFindingKey string
}

// Active reports whether the suppression hides new findings at the time.
func (s Suppression) Active(at time.Time) bool {
	return s.ExpiresAt == nil || s.ExpiresAt.After(at)
}

// AnalysisChanges is what one analysis run writes:
//   - the run
//   - the findings that it found or reproduced
//   - the findings that it no longer detects
//   - the keys of the findings that a finding of another rule now shows
//   - the history events
type AnalysisChanges struct {
	Run     AnalysisRun
	Upsert  []Finding
	Ended   []EndedFinding
	Deleted []string
	Events  []FindingEvent
	// Measured holds the new measured savings of resolved findings, by finding key.
	Measured map[string]savings.Measurement
}

// EndedFinding is a finding that an analysis run no longer detects.
type EndedFinding struct {
	Key string
	// ByLimits is true when the run used other limits than the run that last found the finding.
	ByLimits bool
}

// NextRunID returns the ID of the next analysis run. The first run has the ID 1.
func (s *Store) NextRunID(ctx context.Context) (int64, error) {
	var id int64
	if err := s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(id), 0) + 1 FROM analysis_run").Scan(&id); err != nil {
		return 0, fmt.Errorf("find the next analysis run number: %w", err)
	}
	return id, nil
}

// SaveAnalysis writes the changes of one analysis run in one transaction.
func (s *Store) SaveAnalysis(ctx context.Context, c AnalysisChanges) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := insertRun(ctx, tx, c.Run); err != nil {
			return err
		}
		for _, f := range c.Upsert {
			if err := upsertFinding(ctx, tx, f); err != nil {
				return err
			}
		}
		for _, e := range c.Ended {
			_, err := tx.ExecContext(ctx, `UPDATE finding SET detection_state = ?, no_longer_detected_at = ?, updated_at = ?,
				ended_by_limits = ? WHERE "key" = ?`, string(domain.DetectionNoLongerDetected), c.Run.FinishedAt, c.Run.FinishedAt,
				e.ByLimits, e.Key)
			if err != nil {
				return fmt.Errorf("end finding %s: %w", e.Key, err)
			}
		}
		for _, key := range c.Deleted {
			if err := deleteFinding(ctx, tx, key); err != nil {
				return err
			}
		}
		for key, m := range c.Measured {
			if err := setMeasured(ctx, tx, key, &m); err != nil {
				return err
			}
		}
		for _, e := range c.Events {
			_, err := tx.ExecContext(ctx, "INSERT INTO finding_event VALUES (?, ?, ?, ?, ?, ?, ?)",
				e.FindingKey, e.RunID, e.At, string(e.Kind), nullString(e.Note), nullString(e.FromVersion), nullString(e.ToVersion))
			if err != nil {
				return fmt.Errorf("save the history of finding %s: %w", e.FindingKey, err)
			}
		}
		return nil
	})
}

// deleteFinding deletes a finding with its evidence and its history. The
// caller must give only a finding with no review actions.
func deleteFinding(ctx context.Context, tx *sql.Tx, key string) error {
	for _, q := range []string{
		`DELETE FROM finding WHERE "key" = ?`, "DELETE FROM evidence_item WHERE finding_key = ?",
		"DELETE FROM finding_event WHERE finding_key = ?", "DELETE FROM savings_estimate WHERE finding_key = ?",
		"DELETE FROM assumption_override WHERE finding_key = ?",
	} {
		if _, err := tx.ExecContext(ctx, q, key); err != nil {
			return fmt.Errorf("delete finding %s: %w", key, err)
		}
	}
	return nil
}

func insertRun(ctx context.Context, tx *sql.Tx, r AnalysisRun) error {
	rules, err := jsonText(r.Rules)
	if err != nil {
		return fmt.Errorf("save analysis run %d: %w", r.ID, err)
	}
	coverage, err := jsonText(r.Coverage)
	if err != nil {
		return fmt.Errorf("save analysis run %d: %w", r.ID, err)
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO analysis_run VALUES (?, ?, ?, ?, CAST(? AS DATE), ?, ?, CAST(? AS JSON), CAST(? AS JSON))",
		r.ID, nullString(r.JobID), r.StartedAt, r.FinishedAt, dateValue(r.ReferenceDate), r.LookbackDays, r.EngineVersion, rules, coverage)
	if err != nil {
		return fmt.Errorf("save analysis run %d: %w", r.ID, err)
	}
	return nil
}

func upsertFinding(ctx context.Context, tx *sql.Tx, f Finding) error {
	texts := make([]any, 0, 8)
	for _, v := range []any{f.Scope, f.Observation, f.Params, f.ConfidenceReasons, f.RiskReasons, f.MissingData, f.NextSteps} {
		t, err := jsonText(v)
		if err != nil {
			return fmt.Errorf("save finding %s: %w", f.Key, err)
		}
		texts = append(texts, t)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM finding WHERE "key" = ?`, f.Key); err != nil {
		return fmt.Errorf("save finding %s: %w", f.Key, err)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO finding VALUES (?, ?, ?, CAST(? AS JSON), ?, CAST(? AS DATE), CAST(? AS DATE), ?,
			CAST(? AS JSON), ?, CAST(? AS JSON), ?, CAST(? AS JSON), ?, CAST(? AS JSON), CAST(? AS JSON), CAST(? AS JSON),
			?, CAST(? AS DECIMAL(38, 10)), ?, CAST(? AS DECIMAL(38, 10)), ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.Key, f.RuleID, f.RuleVersion, texts[0], f.ScopeKey, dateValue(f.EventStart), dateValue(f.EventEnd), f.Title,
		texts[1], f.WhyItMatters, texts[2], string(f.Confidence), texts[3], string(f.Risk), texts[4], texts[5], texts[6],
		string(f.Impact.Currency), f.Impact.Amount.Round(10).String(), string(f.ImpactLabel), f.Priority.Round(10).String(),
		string(f.Status), string(f.DetectionState), timeValue(f.NoLongerDetectedAt), nullString(f.SuppressionID),
		f.FirstSeenRun, f.LastSeenRun, f.FirstSeenAt, f.UpdatedAt, f.EndedByLimits)
	if err != nil {
		return fmt.Errorf("save finding %s: %w", f.Key, err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM evidence_item WHERE finding_key = ?", f.Key); err != nil {
		return fmt.Errorf("save the evidence of finding %s: %w", f.Key, err)
	}
	for i, e := range f.Evidence {
		if err := insertEvidence(ctx, tx, f.Key, i, e); err != nil {
			return err
		}
	}
	if f.Savings == nil {
		if _, err := tx.ExecContext(ctx, "DELETE FROM savings_estimate WHERE finding_key = ?", f.Key); err != nil {
			return fmt.Errorf("save finding %s: %w", f.Key, err)
		}
		return nil
	}
	return writeSavings(ctx, tx, f.Key, *f.Savings)
}

func insertEvidence(ctx context.Context, tx *sql.Tx, key string, position int, e domain.EvidenceItem) error {
	value, err := jsonText(e.Value)
	if err != nil {
		return fmt.Errorf("save the evidence of finding %s: %w", key, err)
	}
	var previous, ref any
	if e.Previous != nil {
		if previous, err = jsonText(e.Previous); err != nil {
			return fmt.Errorf("save the evidence of finding %s: %w", key, err)
		}
	}
	if e.QueryRef != nil {
		if ref, err = jsonText(e.QueryRef); err != nil {
			return fmt.Errorf("save the evidence of finding %s: %w", key, err)
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO evidence_item VALUES (?, ?, ?, ?, CAST(? AS JSON), CAST(? AS JSON), CAST(? AS JSON), ?, ?)",
		key, e.ID, position, e.Label, value, previous, ref, e.ValueIsTotal, e.NoRecordsExpected)
	if err != nil {
		return fmt.Errorf("save the evidence of finding %s: %w", key, err)
	}
	return nil
}

func dateValue(d *domain.Date) any {
	if d == nil {
		return nil
	}
	return d.String()
}

const findingColumns = `"key", rule_id, rule_version, CAST(scope AS VARCHAR), scope_key, event_start, event_end, title,
	CAST(observation AS VARCHAR), why_it_matters, CAST(params AS VARCHAR), confidence, CAST(confidence_reasons AS VARCHAR),
	risk, CAST(risk_reasons AS VARCHAR), CAST(missing_data AS VARCHAR), CAST(next_steps AS VARCHAR), currency,
	CAST(impact AS VARCHAR), impact_label, CAST(priority AS VARCHAR), status, detection_state, no_longer_detected_at,
	COALESCE(suppression_id, ''), first_seen_run, last_seen_run, first_seen_at, updated_at, COALESCE(ended_by_limits, false)`

func scanFinding(r rowScanner) (Finding, error) {
	var (
		f                                                    Finding
		scope, observation, params, confReasons, riskReasons string
		missing, nextSteps, currency, impact, priority       string
		confidence, risk, impactLabel, status, state         string
		eventStart, eventEnd, noLongerDetected               sql.NullTime
	)
	err := r.Scan(&f.Key, &f.RuleID, &f.RuleVersion, &scope, &f.ScopeKey, &eventStart, &eventEnd, &f.Title,
		&observation, &f.WhyItMatters, &params, &confidence, &confReasons, &risk, &riskReasons, &missing, &nextSteps,
		&currency, &impact, &impactLabel, &priority, &status, &state, &noLongerDetected,
		&f.SuppressionID, &f.FirstSeenRun, &f.LastSeenRun, &f.FirstSeenAt, &f.UpdatedAt, &f.EndedByLimits)
	if err != nil {
		return Finding{}, err
	}
	f.Confidence, f.Risk, f.ImpactLabel = domain.Confidence(confidence), domain.Risk(risk), domain.ImpactLabel(impactLabel)
	f.Status, f.DetectionState = domain.ReviewStatus(status), domain.DetectionState(state)
	f.EventStart, f.EventEnd = datePointer(eventStart), datePointer(eventEnd)
	if noLongerDetected.Valid {
		f.NoLongerDetectedAt = &noLongerDetected.Time
	}
	if f.Impact, err = domain.ParseMoney(impact, currency); err != nil {
		return Finding{}, fmt.Errorf("read finding %s: %w", f.Key, err)
	}
	if f.Priority, err = domain.ParseDecimal(priority); err != nil {
		return Finding{}, fmt.Errorf("read finding %s: %w", f.Key, err)
	}
	for _, v := range []struct {
		text string
		dst  any
	}{
		{scope, &f.Scope}, {observation, &f.Observation}, {params, &f.Params}, {confReasons, &f.ConfidenceReasons},
		{riskReasons, &f.RiskReasons}, {missing, &f.MissingData}, {nextSteps, &f.NextSteps},
	} {
		if err := json.Unmarshal([]byte(v.text), v.dst); err != nil {
			return Finding{}, fmt.Errorf("read finding %s: %w", f.Key, err)
		}
	}
	return f, nil
}

func datePointer(t sql.NullTime) *domain.Date {
	if !t.Valid {
		return nil
	}
	d := domain.DateOf(t.Time)
	return &d
}

// Findings returns all findings without their evidence.
func (s *Store) Findings(ctx context.Context) ([]Finding, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+findingColumns+` FROM finding ORDER BY "key"`)
	if err != nil {
		return nil, fmt.Errorf("list findings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Finding{}
	for rows.Next() {
		f, err := scanFinding(rows)
		if err != nil {
			return nil, fmt.Errorf("list findings: %w", err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list findings: %w", err)
	}
	all, err := savingsRows(ctx, s.db, "")
	if err != nil {
		return nil, err
	}
	for i := range out {
		if sv, ok := all[out[i].Key]; ok {
			out[i].Savings = &sv
		}
	}
	return out, nil
}

// GetFinding returns one finding with its evidence, or ErrNotFound.
func (s *Store) GetFinding(ctx context.Context, key string) (Finding, error) {
	f, err := scanFinding(s.db.QueryRowContext(ctx, "SELECT "+findingColumns+` FROM finding WHERE "key" = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return Finding{}, fmt.Errorf("finding %s: %w", key, ErrNotFound)
	}
	if err != nil {
		return Finding{}, fmt.Errorf("read finding %s: %w", key, err)
	}
	if f.Evidence, err = s.evidence(ctx, key); err != nil {
		return Finding{}, err
	}
	all, err := savingsIn(ctx, s.db, key)
	if err != nil {
		return Finding{}, err
	}
	if sv, ok := all[key]; ok {
		f.Savings = &sv
	}
	return f, nil
}

func (s *Store) evidence(ctx context.Context, key string) ([]domain.EvidenceItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT evidence_id, label, CAST("value" AS VARCHAR), CAST(previous AS VARCHAR),
		CAST(query_ref AS VARCHAR), COALESCE(value_is_total, false), COALESCE(no_records_expected, false) FROM evidence_item WHERE finding_key = ? ORDER BY "position"`, key)
	if err != nil {
		return nil, fmt.Errorf("read the evidence of finding %s: %w", key, err)
	}
	defer func() { _ = rows.Close() }()
	out := []domain.EvidenceItem{}
	for rows.Next() {
		var e domain.EvidenceItem
		var value string
		var previous, ref sql.NullString
		if err := rows.Scan(&e.ID, &e.Label, &value, &previous, &ref, &e.ValueIsTotal, &e.NoRecordsExpected); err != nil {
			return nil, fmt.Errorf("read the evidence of finding %s: %w", key, err)
		}
		if err := json.Unmarshal([]byte(value), &e.Value); err != nil {
			return nil, fmt.Errorf("read the evidence of finding %s: %w", key, err)
		}
		if previous.Valid {
			if err := json.Unmarshal([]byte(previous.String), &e.Previous); err != nil {
				return nil, fmt.Errorf("read the evidence of finding %s: %w", key, err)
			}
		}
		if ref.Valid {
			if err := json.Unmarshal([]byte(ref.String), &e.QueryRef); err != nil {
				return nil, fmt.Errorf("read the evidence of finding %s: %w", key, err)
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// FindingEvents returns the changes that analysis runs made to a finding, oldest first.
func (s *Store) FindingEvents(ctx context.Context, key string) ([]FindingEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT finding_key, run_id, "at", kind, COALESCE(note, ''), COALESCE(from_version, ''),
		COALESCE(to_version, '') FROM finding_event WHERE finding_key = ? ORDER BY "at", run_id`, key)
	if err != nil {
		return nil, fmt.Errorf("read the history of finding %s: %w", key, err)
	}
	defer func() { _ = rows.Close() }()
	out := []FindingEvent{}
	for rows.Next() {
		var e FindingEvent
		var kind string
		if err := rows.Scan(&e.FindingKey, &e.RunID, &e.At, &kind, &e.Note, &e.FromVersion, &e.ToVersion); err != nil {
			return nil, fmt.Errorf("read the history of finding %s: %w", key, err)
		}
		e.Kind = domain.FindingEventKind(kind)
		out = append(out, e)
	}
	return out, rows.Err()
}

const reviewColumns = `id, finding_key, "at", action, COALESCE(reason, ''), COALESCE(note, ''),
	previous_status, COALESCE(suppression_id, ''), COALESCE(previous_suppression_id, ''), undone_at`

// ReviewEvents returns the review actions of a finding, oldest first.
func (s *Store) ReviewEvents(ctx context.Context, key string) ([]ReviewEvent, error) {
	out, err := s.reviewEvents(ctx, "SELECT "+reviewColumns+" FROM review_event WHERE finding_key = ? ORDER BY seq", key)
	if err != nil {
		return nil, fmt.Errorf("read the review actions of finding %s: %w", key, err)
	}
	return out, nil
}

// ReviewedKeys returns the keys of the findings that have review actions, also undone ones.
func (s *Store) ReviewedKeys(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT finding_key FROM review_event")
	if err != nil {
		return nil, fmt.Errorf("read the reviewed findings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("read the reviewed findings: %w", err)
		}
		out[key] = true
	}
	return out, rows.Err()
}

// LatestReviews returns the latest review action that is not undone of each finding that has one, by finding key.
func (s *Store) LatestReviews(ctx context.Context) (map[string]ReviewEvent, error) {
	list, err := s.reviewEvents(ctx, "SELECT "+reviewColumns+` FROM review_event WHERE undone_at IS NULL
		QUALIFY row_number() OVER (PARTITION BY finding_key ORDER BY seq DESC) = 1`)
	if err != nil {
		return nil, fmt.Errorf("read the latest review actions: %w", err)
	}
	out := make(map[string]ReviewEvent, len(list))
	for _, e := range list {
		out[e.FindingKey] = e
	}
	return out, nil
}

func (s *Store) reviewEvents(ctx context.Context, query string, args ...any) ([]ReviewEvent, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ReviewEvent{}
	for rows.Next() {
		var e ReviewEvent
		var action, reason, previous string
		var undone sql.NullTime
		if err := rows.Scan(&e.ID, &e.FindingKey, &e.At, &action, &reason, &e.Note, &previous, &e.SuppressionID, &e.PreviousSuppressionID, &undone); err != nil {
			return nil, err
		}
		e.Action, e.Reason, e.PreviousStatus = domain.ReviewAction(action), domain.DismissReason(reason), domain.ReviewStatus(previous)
		if undone.Valid {
			e.UndoneAt = &undone.Time
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SaveReview sets the review status of a finding and removes the link to the
// suppression that hid it. It also writes the review event and the suppression
// that the action made. It does this in one transaction. The review event
// keeps the old link, so that an undo can restore it.
// measured is the waiting measurement of a resolve of a finding with an estimate, or nil.
func (s *Store) SaveReview(ctx context.Context, e ReviewEvent, status domain.ReviewStatus, sup *Suppression, measured *savings.Measurement) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO review_event VALUES (?, ?, ?, ?, ?, ?, ?, ?,
			(SELECT suppression_id FROM finding WHERE "key" = ?), NULL,
			(SELECT COALESCE(MAX(seq), 0) + 1 FROM review_event WHERE finding_key = ?))`,
			e.ID, e.FindingKey, e.At, string(e.Action), nullString(string(e.Reason)), nullString(e.Note),
			string(e.PreviousStatus), nullString(e.SuppressionID), e.FindingKey, e.FindingKey)
		if err != nil {
			return fmt.Errorf("review finding %s: %w", e.FindingKey, err)
		}
		res, err := tx.ExecContext(ctx, `UPDATE finding SET status = ?, suppression_id = NULL WHERE "key" = ?`, string(status), e.FindingKey)
		if err != nil {
			return fmt.Errorf("review finding %s: %w", e.FindingKey, err)
		}
		if err := requireOne(res, "finding", e.FindingKey); err != nil {
			return err
		}
		// Measured savings exist only while the finding stays resolved (section 5.5).
		if err := setMeasured(ctx, tx, e.FindingKey, measured); err != nil {
			return err
		}
		if sup != nil {
			if err := insertSuppression(ctx, tx, *sup); err != nil {
				return err
			}
		}
		return nil
	})
}

func insertSuppression(ctx context.Context, tx *sql.Tx, sup Suppression) error {
	scope, err := jsonText(sup.Scope)
	if err != nil {
		return fmt.Errorf("save suppression: %w", err)
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO suppression VALUES (?, ?, ?, CAST(? AS JSON), ?, ?, ?, ?, NULL, NULL)",
		sup.ID, sup.RuleID, sup.ScopeKey, scope, string(sup.Reason), sup.CreatedAt, timeValue(sup.ExpiresAt), sup.SourceFindingKey)
	if err != nil {
		return fmt.Errorf("save suppression: %w", err)
	}
	return nil
}

// UndoReview marks a review event as undone and restores the earlier review
// status and suppression link of the finding. If that suppression no longer
// exists, the finding returns to open, as after a delete of the suppression.
// If the action made a suppression, it deletes the suppression,
// and the findings that it hid return to open.
func (s *Store) UndoReview(ctx context.Context, e ReviewEvent, at time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE review_event SET undone_at = ? WHERE id = ?", at, e.ID); err != nil {
			return fmt.Errorf("undo review action %s: %w", e.ID, err)
		}
		status, supID, err := restoredReview(ctx, tx, e)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE finding SET status = ?, suppression_id = ? WHERE "key" = ?`,
			string(status), nullString(supID), e.FindingKey); err != nil {
			return fmt.Errorf("undo review action %s: %w", e.ID, err)
		}
		if status != domain.ReviewResolved {
			if err := setMeasured(ctx, tx, e.FindingKey, nil); err != nil {
				return err
			}
		}
		if e.SuppressionID == "" {
			return nil
		}
		// The user can have deleted the suppression already.
		return removeSuppression(ctx, tx, e.SuppressionID)
	})
}

// restoredReview returns the review status and the suppression link that an undo of e restores.
func restoredReview(ctx context.Context, tx *sql.Tx, e ReviewEvent) (domain.ReviewStatus, string, error) {
	if e.PreviousSuppressionID == "" {
		return e.PreviousStatus, "", nil
	}
	var exists bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM suppression WHERE id = ? AND deleted_at IS NULL)", e.PreviousSuppressionID).Scan(&exists)
	if err != nil {
		return "", "", fmt.Errorf("undo review action %s: %w", e.ID, err)
	}
	if !exists {
		return domain.ReviewOpen, "", nil
	}
	return e.PreviousStatus, e.PreviousSuppressionID, nil
}

// DeleteSuppression marks a suppression as deleted at the time. The findings
// that it hid return to open. The suppression keeps their keys, so that
// RestoreSuppression can hide them again.
func (s *Store) DeleteSuppression(ctx context.Context, id string, at time.Time) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		keys, err := hiddenKeys(ctx, tx, id)
		if err != nil {
			return err
		}
		reopened, err := jsonText(keys)
		if err != nil {
			return fmt.Errorf("delete suppression %s: %w", id, err)
		}
		res, err := tx.ExecContext(ctx, "UPDATE suppression SET deleted_at = ?, reopened_keys = CAST(? AS JSON) WHERE id = ? AND deleted_at IS NULL",
			at, reopened, id)
		if err != nil {
			return fmt.Errorf("delete suppression %s: %w", id, err)
		}
		if err := requireOne(res, "suppression", id); err != nil {
			return err
		}
		return openHidden(ctx, tx, id)
	})
}

// hiddenKeys returns the keys of the findings that a suppression hides now.
func hiddenKeys(ctx context.Context, tx *sql.Tx, id string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT "key" FROM finding WHERE suppression_id = ? AND status = ? ORDER BY "key"`,
		id, string(domain.ReviewDismissed))
	if err != nil {
		return nil, fmt.Errorf("read the findings of suppression %s: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	keys := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("read the findings of suppression %s: %w", id, err)
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// RestoreSuppression undoes DeleteSuppression. It hides the findings that the
// delete opened again, if they are open now.
func (s *Store) RestoreSuppression(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var reopened sql.NullString
		var deleted bool
		err := tx.QueryRowContext(ctx, "SELECT deleted_at IS NOT NULL, CAST(reopened_keys AS VARCHAR) FROM suppression WHERE id = ?", id).
			Scan(&deleted, &reopened)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("suppression %s: %w", id, ErrNotFound)
		}
		if err == nil && !deleted {
			return domain.Errorf(domain.KindConflict, "Nothing to do. You can restore only a deleted suppression.",
				"Suppression %s is not deleted.", id)
		}
		if err != nil {
			return fmt.Errorf("restore suppression %s: %w", id, err)
		}
		var keys []string
		if reopened.Valid {
			if err := json.Unmarshal([]byte(reopened.String), &keys); err != nil {
				return fmt.Errorf("restore suppression %s: %w", id, err)
			}
		}
		if _, err := tx.ExecContext(ctx, "UPDATE suppression SET deleted_at = NULL, reopened_keys = NULL WHERE id = ?", id); err != nil {
			return fmt.Errorf("restore suppression %s: %w", id, err)
		}
		for _, k := range keys {
			_, err := tx.ExecContext(ctx, `UPDATE finding SET status = ?, suppression_id = ? WHERE "key" = ? AND status = ? AND suppression_id IS NULL`,
				string(domain.ReviewDismissed), id, k, string(domain.ReviewOpen))
			if err != nil {
				return fmt.Errorf("hide the findings of suppression %s: %w", id, err)
			}
		}
		return nil
	})
}

// removeSuppression deletes a suppression, if it exists, and opens the findings that it hid.
func removeSuppression(ctx context.Context, tx *sql.Tx, id string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM suppression WHERE id = ?", id); err != nil {
		return fmt.Errorf("delete suppression %s: %w", id, err)
	}
	return openHidden(ctx, tx, id)
}

// openHidden opens the findings that a suppression hid.
func openHidden(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `UPDATE finding SET status = ?, suppression_id = NULL WHERE suppression_id = ? AND status = ?`,
		string(domain.ReviewOpen), id, string(domain.ReviewDismissed))
	if err != nil {
		return fmt.Errorf("open the findings of suppression %s: %w", id, err)
	}
	return nil
}

// Suppressions returns all suppressions that the user did not delete, also the expired ones, newest first.
func (s *Store) Suppressions(ctx context.Context) ([]Suppression, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, rule_id, scope_key, CAST(scope AS VARCHAR), reason, created_at, expires_at,
		source_finding_key FROM suppression WHERE deleted_at IS NULL ORDER BY created_at DESC, id`)
	if err != nil {
		return nil, fmt.Errorf("list suppressions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Suppression{}
	for rows.Next() {
		var sup Suppression
		var scope, reason string
		var expires sql.NullTime
		if err := rows.Scan(&sup.ID, &sup.RuleID, &sup.ScopeKey, &scope, &reason, &sup.CreatedAt, &expires, &sup.SourceFindingKey); err != nil {
			return nil, fmt.Errorf("list suppressions: %w", err)
		}
		if err := json.Unmarshal([]byte(scope), &sup.Scope); err != nil {
			return nil, fmt.Errorf("list suppressions: %w", err)
		}
		sup.Reason = domain.DismissReason(reason)
		if expires.Valid {
			sup.ExpiresAt = &expires.Time
		}
		out = append(out, sup)
	}
	return out, rows.Err()
}

const runColumns = `id, COALESCE(job_id, ''), started_at, finished_at, reference_date, lookback_days, engine_version,
	CAST(rules AS VARCHAR), CAST(coverage AS VARCHAR),
	(SELECT count(*) FROM finding_event e WHERE e.run_id = analysis_run.id AND e.kind = 'found'
		AND NOT EXISTS (SELECT 1 FROM finding_event h WHERE h.run_id = e.run_id AND h.finding_key = e.finding_key AND h.kind = 'suppressed')),
	(SELECT count(DISTINCT e.finding_key) FROM finding_event e WHERE e.run_id = analysis_run.id AND e.kind = 'detected_again'
		AND EXISTS (SELECT 1 FROM finding f WHERE f."key" = e.finding_key AND f.status IN ('open', 'acknowledged')))`

// AnalysisRuns returns up to limit analysis runs, newest first.
func (s *Store) AnalysisRuns(ctx context.Context, limit int) ([]AnalysisRun, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+runColumns+" FROM analysis_run ORDER BY id DESC LIMIT ?", limit)
	if err != nil {
		return nil, fmt.Errorf("list analysis runs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []AnalysisRun{}
	for rows.Next() {
		var r AnalysisRun
		var finished sql.NullTime
		var ref sql.NullTime
		var rules, coverage string
		if err := rows.Scan(&r.ID, &r.JobID, &r.StartedAt, &finished, &ref, &r.LookbackDays, &r.EngineVersion, &rules, &coverage, &r.NewFindings, &r.FindingsBack); err != nil {
			return nil, fmt.Errorf("list analysis runs: %w", err)
		}
		r.FinishedAt, r.ReferenceDate = finished.Time, datePointer(ref)
		if err := json.Unmarshal([]byte(rules), &r.Rules); err != nil {
			return nil, fmt.Errorf("read analysis run %d: %w", r.ID, err)
		}
		if err := json.Unmarshal([]byte(coverage), &r.Coverage); err != nil {
			return nil, fmt.Errorf("read analysis run %d: %w", r.ID, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
