package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/savings"
)

// Savings is the savings estimate of an optimization finding, and its
// measured savings after a resolve.
type Savings struct {
	Estimate savings.Estimate
	// Measured is nil until the user resolves the finding.
	Measured *savings.Measurement
}

const savingsColumns = `finding_key, baseline_cost, avoidable_low, avoidable_expected, avoidable_high, formula, assumptions,
	price_source, price_source_detail, status, resolved_on, before_from, before_to, after_from, after_to, measured_status,
	measured_reason, measured_value, measured_value_per_unit, measured_unit, measured_confidence, measured_caveats, measured_at`

// writeSavings replaces the savings row of a finding.
func writeSavings(ctx context.Context, tx *sql.Tx, key string, s Savings) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM savings_estimate WHERE finding_key = ?", key); err != nil {
		return fmt.Errorf("save the savings of finding %s: %w", key, err)
	}
	e := s.Estimate
	assumptions, err := jsonText(e.Assumptions)
	if err != nil {
		return fmt.Errorf("save the savings of finding %s: %w", key, err)
	}
	status := savings.StatusPotential
	m := s.Measured
	var resolved, beforeFrom, beforeTo, afterFrom, afterTo, mStatus, reason, value, perUnit, unit, confidence, caveats, at any
	if m != nil {
		resolved, beforeFrom, beforeTo = m.ResolvedOn.String(), m.Before.From.String(), m.Before.To.String()
		afterFrom, afterTo, mStatus, reason = m.After.From.String(), m.After.To.String(), string(m.Status), nullString(m.Reason)
		value, perUnit, unit, confidence = optionalDecimalText(m.Value), optionalDecimalText(m.ValuePerUnit), nullString(m.Unit), nullString(string(m.Confidence))
		if caveats, err = jsonText(nonNil(m.Caveats)); err != nil {
			return fmt.Errorf("save the savings of finding %s: %w", key, err)
		}
		at = timeValue(m.MeasuredAt)
		if m.Status == savings.MeasuredDone {
			status = savings.StatusMeasured
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO savings_estimate ("+savingsColumns+`) VALUES (?, CAST(? AS DECIMAL(38, 10)),
		CAST(? AS DECIMAL(38, 10)), CAST(? AS DECIMAL(38, 10)), CAST(? AS DECIMAL(38, 10)), ?, CAST(? AS JSON), ?, ?, ?,
		CAST(? AS DATE), CAST(? AS DATE), CAST(? AS DATE), CAST(? AS DATE), CAST(? AS DATE), ?, ?, CAST(? AS DECIMAL(38, 10)),
		CAST(? AS DECIMAL(38, 10)), ?, ?, CAST(? AS JSON), ?)`,
		key, e.Baseline.Amount.Round(10).String(), optionalDecimalText(e.Low), optionalDecimalText(e.Expected), optionalDecimalText(e.High), e.Formula,
		assumptions, string(e.PriceSource), nullString(e.PriceDetail), string(status), resolved, beforeFrom, beforeTo, afterFrom,
		afterTo, mStatus, reason, value, perUnit, unit, confidence, caveats, at)
	if err != nil {
		return fmt.Errorf("save the savings of finding %s: %w", key, err)
	}
	return nil
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func optionalDecimalText(d *domain.Decimal) any {
	if d == nil {
		return nil
	}
	return d.Round(10).String()
}

// savingsIn reads the savings row of one finding, by finding key.
func savingsIn(ctx context.Context, q queryer, key string) (map[string]Savings, error) {
	return savingsRows(ctx, q, " WHERE s.finding_key = ?", key)
}

// savingsRows reads the savings rows of the findings that match the condition, by finding key.
func savingsRows(ctx context.Context, q queryer, cond string, args ...any) (map[string]Savings, error) {
	rows, err := q.QueryContext(ctx, `SELECT s.finding_key, f.currency, CAST(s.baseline_cost AS VARCHAR),
		CAST(s.avoidable_low AS VARCHAR), CAST(s.avoidable_expected AS VARCHAR), CAST(s.avoidable_high AS VARCHAR), s.formula,
		CAST(s.assumptions AS VARCHAR), s.price_source, COALESCE(s.price_source_detail, ''), s.resolved_on, s.before_from,
		s.before_to, s.after_from, s.after_to, COALESCE(s.measured_status, ''), COALESCE(s.measured_reason, ''),
		CAST(s.measured_value AS VARCHAR), CAST(s.measured_value_per_unit AS VARCHAR), COALESCE(s.measured_unit, ''),
		COALESCE(s.measured_confidence, ''), CAST(s.measured_caveats AS VARCHAR), s.measured_at
		FROM savings_estimate s JOIN finding f ON f."key" = s.finding_key`+cond, args...)
	if err != nil {
		return nil, fmt.Errorf("read savings estimates: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]Savings{}
	for rows.Next() {
		key, sv, err := scanSavings(rows)
		if err != nil {
			return nil, fmt.Errorf("read savings estimates: %w", err)
		}
		out[key] = sv
	}
	return out, rows.Err()
}

func scanSavings(r rowScanner) (string, Savings, error) {
	var (
		key, currency, baseline, formula, assumptions, source, detail string
		mStatus, reason, unit, confidence                             string
		low, expected, high, value, perUnit, caveats                  sql.NullString
		resolved, beforeFrom, beforeTo, afterFrom, afterTo, at        sql.NullTime
	)
	err := r.Scan(&key, &currency, &baseline, &low, &expected, &high, &formula, &assumptions, &source, &detail, &resolved,
		&beforeFrom, &beforeTo, &afterFrom, &afterTo, &mStatus, &reason, &value, &perUnit, &unit, &confidence, &caveats, &at)
	if err != nil {
		return "", Savings{}, err
	}
	var sv Savings
	e := &sv.Estimate
	e.Formula, e.PriceSource, e.PriceDetail, e.Status = formula, savings.PriceSource(source), detail, savings.StatusPotential
	if e.Baseline, err = domain.ParseMoney(baseline, currency); err != nil {
		return "", Savings{}, err
	}
	for _, v := range []struct {
		text sql.NullString
		dst  **domain.Decimal
	}{{low, &e.Low}, {expected, &e.Expected}, {high, &e.High}} {
		if *v.dst, err = savingsDecimal(v.text); err != nil {
			return "", Savings{}, err
		}
	}
	if err := json.Unmarshal([]byte(assumptions), &e.Assumptions); err != nil {
		return "", Savings{}, err
	}
	if !resolved.Valid {
		return key, sv, nil
	}
	m := &savings.Measurement{
		ResolvedOn: domain.DateOf(resolved.Time), Status: savings.MeasuredStatus(mStatus), Reason: reason, Unit: unit,
		Confidence: domain.Confidence(confidence), Caveats: []string{},
		Before: domain.Period{From: domain.DateOf(beforeFrom.Time), To: domain.DateOf(beforeTo.Time)},
		After:  domain.Period{From: domain.DateOf(afterFrom.Time), To: domain.DateOf(afterTo.Time)},
	}
	if m.Value, err = savingsDecimal(value); err != nil {
		return "", Savings{}, err
	}
	if m.ValuePerUnit, err = savingsDecimal(perUnit); err != nil {
		return "", Savings{}, err
	}
	if caveats.Valid {
		if err := json.Unmarshal([]byte(caveats.String), &m.Caveats); err != nil {
			return "", Savings{}, err
		}
	}
	if at.Valid {
		m.MeasuredAt = &at.Time
	}
	if m.Status == savings.MeasuredDone {
		e.Status = savings.StatusMeasured
	}
	sv.Measured = m
	return key, sv, nil
}

func savingsDecimal(s sql.NullString) (*domain.Decimal, error) {
	if !s.Valid {
		return nil, nil
	}
	d, err := domain.ParseDecimal(s.String)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// SavingsChange is a new savings estimate of one finding, with its new impact
// and priority. An assumption override and a measurement make one.
type SavingsChange struct {
	Key      string
	Savings  Savings
	Impact   domain.Money
	Priority domain.Decimal
	// NextSteps are the new next steps when they use values of the estimate, or nil.
	NextSteps *domain.NextSteps
	// Event is the history line of the change, or nil.
	Event *FindingEvent
}

func saveSavings(ctx context.Context, tx *sql.Tx, c SavingsChange) error {
	if err := writeSavings(ctx, tx, c.Key, c.Savings); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE finding SET impact = CAST(? AS DECIMAL(38, 10)), priority = CAST(? AS DECIMAL(38, 10))
		WHERE "key" = ?`, c.Impact.Amount.Round(10).String(), c.Priority.Round(10).String(), c.Key)
	if err != nil {
		return fmt.Errorf("save the impact of finding %s: %w", c.Key, err)
	}
	if c.NextSteps != nil {
		steps, err := jsonText(*c.NextSteps)
		if err != nil {
			return fmt.Errorf("save the next steps of finding %s: %w", c.Key, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE finding SET next_steps = CAST(? AS JSON) WHERE "key" = ?`, steps, c.Key); err != nil {
			return fmt.Errorf("save the next steps of finding %s: %w", c.Key, err)
		}
	}
	if c.Event != nil {
		return insertFindingEvent(ctx, tx, *c.Event)
	}
	return nil
}

func insertFindingEvent(ctx context.Context, tx *sql.Tx, e FindingEvent) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO finding_event VALUES (?, ?, ?, ?, ?, ?, ?)",
		e.FindingKey, e.RunID, e.At, string(e.Kind), nullString(e.Note), nullString(e.FromVersion), nullString(e.ToVersion))
	if err != nil {
		return fmt.Errorf("save the history of finding %s: %w", e.FindingKey, err)
	}
	return nil
}

// Overrides returns the assumption overrides of all findings: by finding key, then by assumption ID.
func (s *Store) Overrides(ctx context.Context) (map[string]map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT finding_key, assumption_id, "value" FROM assumption_override ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("read assumption overrides: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]map[string]string{}
	for rows.Next() {
		var key, id, value string
		if err := rows.Scan(&key, &id, &value); err != nil {
			return nil, fmt.Errorf("read assumption overrides: %w", err)
		}
		if out[key] == nil {
			out[key] = map[string]string{}
		}
		out[key][id] = value
	}
	return out, rows.Err()
}

// OverrideChange sets or, with a nil Value, deletes the override of one
// assumption, together with the new savings of the finding.
type OverrideChange struct {
	AssumptionID string
	Value        *string
	At           time.Time
	SavingsChange
}

// SaveOverride writes an override change and the new savings in one transaction.
func (s *Store) SaveOverride(ctx context.Context, c OverrideChange) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM assumption_override WHERE finding_key = ? AND assumption_id = ?", c.Key, c.AssumptionID)
		if err != nil {
			return fmt.Errorf("change assumption %s of finding %s: %w", c.AssumptionID, c.Key, err)
		}
		if c.Value != nil {
			_, err = tx.ExecContext(ctx, "INSERT INTO assumption_override VALUES (?, ?, ?, ?)", c.Key, c.AssumptionID, *c.Value, c.At)
			if err != nil {
				return fmt.Errorf("change assumption %s of finding %s: %w", c.AssumptionID, c.Key, err)
			}
		}
		return saveSavings(ctx, tx, c.SavingsChange)
	})
}

// Prices returns the user prices, sorted by provider, SKU or type, and region.
func (s *Store) Prices(ctx context.Context) ([]savings.Price, error) {
	return prices(ctx, s.db)
}

func prices(ctx context.Context, q queryer) ([]savings.Price, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, provider, sku_or_type, COALESCE(region_id, ''), unit, CAST(amount AS VARCHAR),
		currency, COALESCE(note, ''), created_at FROM user_price ORDER BY provider, sku_or_type, region_id NULLS FIRST, unit, currency, id`)
	if err != nil {
		return nil, fmt.Errorf("list prices: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []savings.Price{}
	for rows.Next() {
		var p savings.Price
		var amount, currency string
		if err := rows.Scan(&p.ID, &p.Provider, &p.SKUOrType, &p.Region, &p.Unit, &amount, &currency, &p.Note, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("list prices: %w", err)
		}
		if p.Amount, err = domain.ParseMoney(amount, currency); err != nil {
			return nil, fmt.Errorf("list prices: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// errNoPrice is the error of a price ID that names no price. It does not repeat the ID (section 10.1).
var errNoPrice = domain.Errorf(domain.KindNotFound, "List the prices to see their IDs.", "This price does not exist. Another window or command can have deleted it.")

// errSamePrice is the error of a second price with the same provider, SKU or type, region, unit, and currency.
var errSamePrice = domain.Errorf(domain.KindConflict, "Edit the price that exists.",
	"A price with this provider, SKU or type, region, unit, and currency exists.")

// SavePrice adds a price, or replaces the price with the same ID and keeps its creation time.
func (s *Store) SavePrice(ctx context.Context, p savings.Price) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		existing, err := prices(ctx, tx)
		if err != nil {
			return err
		}
		for _, e := range existing {
			switch {
			case e.ID == p.ID:
				p.CreatedAt = e.CreatedAt
			case savings.SameKey(e, p):
				return errSamePrice
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM user_price WHERE id = ?", p.ID); err != nil {
			return fmt.Errorf("save price %s: %w", p.ID, err)
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO user_price VALUES (?, ?, ?, ?, ?, CAST(? AS DECIMAL(38, 10)), ?, ?, ?)",
			p.ID, p.Provider, p.SKUOrType, nullString(p.Region), p.Unit, p.Amount.Amount.Round(10).String(),
			string(p.Amount.Currency), nullString(p.Note), p.CreatedAt)
		if err != nil {
			return fmt.Errorf("save price %s: %w", p.ID, err)
		}
		return nil
	})
}

// GetPrice returns one price, or errNoPrice.
func (s *Store) GetPrice(ctx context.Context, id string) (savings.Price, error) {
	all, err := s.Prices(ctx)
	if err != nil {
		return savings.Price{}, err
	}
	for _, p := range all {
		if p.ID == id {
			return p, nil
		}
	}
	return savings.Price{}, errNoPrice
}

// DeletePrice deletes a price, or returns errNoPrice.
func (s *Store) DeletePrice(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM user_price WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete price %s: %w", id, err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return errNoPrice
	}
	return nil
}

// setMeasured sets or, with nil, deletes the measured savings of a finding.
func setMeasured(ctx context.Context, tx *sql.Tx, key string, m *savings.Measurement) error {
	all, err := savingsIn(ctx, tx, key)
	if err != nil {
		return err
	}
	sv, ok := all[key]
	if !ok {
		return nil
	}
	sv.Measured = m
	return writeSavings(ctx, tx, key, sv)
}
