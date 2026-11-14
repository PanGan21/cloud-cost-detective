package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"time"

	"github.com/cockroachdb/apd/v3"
	"github.com/duckdb/duckdb-go/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// Record is one normalized source row, ready to become a cost record.
type Record struct {
	RowKey             string
	RowFingerprint     string
	LineItemID         string
	Occurrence         int
	Provider           string
	BillingAccountID   string
	SubAccountID       string
	BillingPeriodStart domain.Date
	ChargePeriodStart  time.Time
	ChargePeriodEnd    time.Time
	ChargeDate         domain.Date
	LastChargeDate     domain.Date
	SourceTimeZone     string
	ServiceCategory    string
	ServiceName        string
	ResourceID         string
	ResourceName       string
	RegionID           string
	SkuID              string
	SkuPriceID         string
	PricingCategory    domain.PricingCategory
	ConsumedQuantity   *domain.Decimal
	ConsumedUnit       string
	ChargeCategory     domain.ChargeCategory
	// ChargeFrequency is empty when the source has no value. The commit then infers it.
	ChargeFrequency domain.ChargeFrequency
	CostKind        domain.CostKind
	BilledCost      domain.Decimal
	EffectiveCost   domain.Decimal
	ListCost        *domain.Decimal
	Currency        domain.Currency
	Tags            map[string]string
	TagsRaw         map[string]string
	MissingFields   []domain.BillingField
	// Spread holds the daily parts of a charge longer than one day. It is empty otherwise.
	Spread []DayPart
}

// DayPart is the share of a charge on one charge date.
type DayPart struct {
	Date             domain.Date
	BilledCost       domain.Decimal
	EffectiveCost    domain.Decimal
	ListCost         *domain.Decimal
	ConsumedQuantity *domain.Decimal
}

// RowProblem is a problem of one rejected row.
type RowProblem struct {
	Code    domain.ProblemCode  `json:"code"`
	Field   domain.BillingField `json:"field,omitempty"`
	Message string              `json:"message"`
}

// StagedRow is one validated source row. Record is nil for a rejected row.
type StagedRow struct {
	Ordinal    int64
	SourceFile string
	SourceRow  int64
	Record     *Record
	// Only a rejected row has Values and Problems.
	Values   map[string]string
	Problems []RowProblem
}

// Stager writes the staged rows of one import with the DuckDB appender.
type Stager struct {
	conn     *sql.Conn
	appender *duckdb.Appender
	importID string
}

// BeginStaging deletes earlier staged rows of the import and opens a writer for new ones.
func (s *Store) BeginStaging(ctx context.Context, importID string) (*Stager, error) {
	if err := deleteStaged(ctx, s.db, importID); err != nil {
		return nil, err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("stage rows: %w", err)
	}
	var appender *duckdb.Appender
	err = conn.Raw(func(dc any) error {
		var err error
		appender, err = duckdb.NewAppenderFromConn(dc.(driver.Conn), "", "staged_row")
		return err
	})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("stage rows: %w", err)
	}
	return &Stager{conn: conn, appender: appender, importID: importID}, nil
}

// Add appends one row.
func (st *Stager) Add(r StagedRow) error {
	args, err := stagedValues(st.importID, r)
	if err != nil {
		return err
	}
	if err := st.appender.AppendRow(args...); err != nil {
		return fmt.Errorf("stage source row %d: %w", r.SourceRow, err)
	}
	return nil
}

// Close writes the remaining rows and closes the writer.
func (st *Stager) Close() error {
	err := st.appender.Close()
	return errors.Join(err, st.conn.Close())
}

func stagedValues(importID string, r StagedRow) ([]driver.Value, error) {
	if r.Record == nil {
		values, err := json.Marshal(r.Values)
		if err != nil {
			return nil, err
		}
		problems, err := json.Marshal(r.Problems)
		if err != nil {
			return nil, err
		}
		out := make([]driver.Value, 41)
		out[0], out[1], out[2], out[3] = importID, r.Ordinal, r.SourceFile, r.SourceRow
		out[6], out[7], out[8] = "rejected", string(values), string(problems)
		return out, nil
	}
	c := r.Record
	spread, err := spreadValue(c.Spread)
	if err != nil {
		return nil, err
	}
	missing := make([]any, len(c.MissingFields))
	for i, f := range c.MissingFields {
		missing[i] = string(f)
	}
	return []driver.Value{
		importID, r.Ordinal, r.SourceFile, r.SourceRow, c.RowKey, c.RowFingerprint, "new", nil, nil,
		nullString(c.LineItemID), int32(c.Occurrence), c.Provider, c.BillingAccountID, nullString(c.SubAccountID),
		c.BillingPeriodStart.Time(), c.ChargePeriodStart.UTC(), c.ChargePeriodEnd.UTC(), c.ChargeDate.Time(),
		c.LastChargeDate.Time(), c.SourceTimeZone, nullString(c.ServiceCategory), c.ServiceName,
		nullString(c.ResourceID), nullString(c.ResourceName), nullString(c.RegionID), nullString(c.SkuID),
		nullString(c.SkuPriceID), nullString(string(c.PricingCategory)), optionalDecimal(c.ConsumedQuantity),
		nullString(c.ConsumedUnit), string(c.ChargeCategory), nullString(string(c.ChargeFrequency)), string(c.CostKind),
		decimalValue(c.BilledCost), decimalValue(c.EffectiveCost), optionalDecimal(c.ListCost), string(c.Currency),
		mapValue(c.Tags), mapValue(c.TagsRaw), missing, spread,
	}, nil
}

func mapValue(m map[string]string) duckdb.Map {
	out := make(duckdb.Map, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// moneyScale is the scale of DECIMAL(38, 10).
const moneyScale = 10

// decimalValue changes d into the DECIMAL(38, 10) value of the appender. The
// ingestion has already checked that d fits.
func decimalValue(d domain.Decimal) duckdb.Decimal {
	var q apd.Decimal
	c := apd.BaseContext.WithPrecision(60)
	c.Rounding = apd.RoundHalfEven
	_, _ = c.Quantize(&q, &d.Decimal, -moneyScale)
	v := new(big.Int).Set(q.Coeff.MathBigInt())
	if q.Negative {
		v.Neg(v)
	}
	return duckdb.Decimal{Width: 38, Scale: moneyScale, Value: v}
}

func optionalDecimal(d *domain.Decimal) driver.Value {
	if d == nil {
		return nil
	}
	return decimalValue(*d)
}

func spreadValue(parts []DayPart) (driver.Value, error) {
	if len(parts) == 0 {
		return nil, nil
	}
	out := make([]any, len(parts))
	for i, p := range parts {
		out[i] = map[string]any{
			"charge_date":       p.Date.Time(),
			"billed_cost":       decimalValue(p.BilledCost),
			"effective_cost":    decimalValue(p.EffectiveCost),
			"list_cost":         optionalDecimal(p.ListCost),
			"consumed_quantity": optionalDecimal(p.ConsumedQuantity),
		}
	}
	return out, nil
}

// classifySQL compares each staged row with the active records of its source
// partition (section 5.1.7). A row is new, a duplicate (same row key and
// fingerprint), or a conflict (same row key, different fingerprint).
const classifySQL = `UPDATE staged_row s
	SET result = CASE WHEN c.row_fingerprint = s.row_fingerprint THEN 'duplicate' ELSE 'conflict' END
	FROM cost_record c
	WHERE s.import_id = ? AND s.result <> 'rejected' AND c.superseded_by_import IS NULL
	  AND c.row_key = s.row_key AND c.provider = s.provider
	  AND c.billing_account_id = s.billing_account_id AND c.billing_period_start = s.billing_period_start`

func classify(ctx context.Context, q queryer, importID string) error {
	if _, err := q.ExecContext(ctx, "UPDATE staged_row SET result = 'new' WHERE import_id = ? AND result <> 'rejected'", importID); err != nil {
		return fmt.Errorf("compare rows with active records: %w", err)
	}
	if _, err := q.ExecContext(ctx, classifySQL, importID); err != nil {
		return fmt.Errorf("compare rows with active records: %w", err)
	}
	return nil
}

func stagedPartitions(ctx context.Context, q queryer, importID string) ([]Partition, error) {
	rows, err := q.QueryContext(ctx, `SELECT s.provider, s.billing_account_id, s.billing_period_start,
			count(*) FILTER (WHERE s.result = 'new'),
			count(*) FILTER (WHERE s.result = 'duplicate'),
			count(*) FILTER (WHERE s.result = 'conflict'),
			COALESCE(ANY_VALUE(a.n), 0)
		FROM staged_row s
		LEFT JOIN (SELECT provider, billing_account_id, billing_period_start, count(*) AS n
			FROM cost_record WHERE superseded_by_import IS NULL AND import_id <> ?
			GROUP BY ALL) a
		  ON a.provider = s.provider AND a.billing_account_id = s.billing_account_id
		 AND a.billing_period_start = s.billing_period_start
		WHERE s.import_id = ? AND s.result <> 'rejected'
		GROUP BY s.provider, s.billing_account_id, s.billing_period_start
		ORDER BY s.provider, s.billing_account_id, s.billing_period_start`, importID, importID)
	if err != nil {
		return nil, fmt.Errorf("count rows for each partition: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []Partition{}
	for rows.Next() {
		var p Partition
		var start time.Time
		if err := rows.Scan(&p.Provider, &p.BillingAccountID, &start, &p.RowsNew, &p.RowsDuplicate, &p.RowsConflict, &p.ActiveRecords); err != nil {
			return nil, fmt.Errorf("count rows for each partition: %w", err)
		}
		p.BillingPeriodStart = domain.DateOf(start)
		out = append(out, p)
	}
	return out, rows.Err()
}

// ConflictExamples returns up to limit staged rows of an import that
// conflict with an active record, in file order. Cost is the amount of the
// row and Value is the amount of the active record, both rounded to show.
func (s *Store) ConflictExamples(ctx context.Context, importID string, limit int) ([]ProblemExample, error) {
	rows, err := s.db.QueryContext(ctx, conflictRows+" LIMIT ?", importID, limit)
	if err != nil {
		return nil, fmt.Errorf("read changed rows of import %s: %w", importID, err)
	}
	defer func() { _ = rows.Close() }()
	out := []ProblemExample{}
	for rows.Next() {
		var e ProblemExample
		var date time.Time
		var currency, cost string
		var before sql.NullString
		if err := rows.Scan(&e.SourceFile, &e.SourceRow, &date, &e.Service, &currency, &cost, &before); err != nil {
			return nil, fmt.Errorf("read changed rows of import %s: %w", importID, err)
		}
		e.ChargeDate = domain.DateOf(date).String()
		if e.Cost, err = moneyText(cost, currency); err != nil {
			return nil, err
		}
		if before.Valid {
			if e.Value, err = moneyText(before.String, currency); err != nil {
				return nil, err
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// conflictRows selects the staged rows of an import that conflict with an active record, in file order. It selects
// the source file, the source row, the charge date, the service, the currency, the amount of the row, and the amount of the record.
const conflictRows = `SELECT s.source_file, s.source_row, s.charge_date, s.service_name, s.currency,
		CAST(s.billed_cost AS VARCHAR),
		(SELECT CAST(ANY_VALUE(c.billed_cost) AS VARCHAR) FROM cost_record c
		  WHERE c.superseded_by_import IS NULL AND c.row_key = s.row_key AND c.provider = s.provider
		    AND c.billing_account_id = s.billing_account_id AND c.billing_period_start = s.billing_period_start)
	FROM staged_row s WHERE s.import_id = ? AND s.result = 'conflict'
	ORDER BY s.ordinal`

// WriteChangedRowsCSV writes all staged rows of an import that conflict with an active record as CSV, one row at a
// time. The amounts are plain numbers at full precision, with the currency in its own column, so that a
// spreadsheet reads them as numbers. It escapes text from the source.
func (s *Store) WriteChangedRowsCSV(ctx context.Context, importID string, out io.Writer) error {
	rows, err := s.db.QueryContext(ctx, conflictRows, importID)
	if err != nil {
		return fmt.Errorf("read changed rows of import %s: %w", importID, err)
	}
	defer func() { _ = rows.Close() }()
	w := csv.NewWriter(out)
	if err := w.Write([]string{"source_file", "source_row", "charge_date", "service", "currency", "cost", "cost_before"}); err != nil {
		return err
	}
	for rows.Next() {
		var row int64
		var date time.Time
		var file, service, currency, cost string
		var before sql.NullString
		if err := rows.Scan(&file, &row, &date, &service, &currency, &cost, &before); err != nil {
			return fmt.Errorf("read changed rows of import %s: %w", importID, err)
		}
		amounts, err := decimalTexts(cost, before)
		if err != nil {
			return err
		}
		line := append([]string{domain.SafeCSVText(file), strconv.FormatInt(row, 10), domain.DateOf(date).String(), domain.SafeCSVText(service), currency}, amounts...)
		if err := w.Write(line); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read changed rows of import %s: %w", importID, err)
	}
	w.Flush()
	return w.Error()
}

// decimalTexts returns the amount of a row and the amount of its record in plain notation. A record that is gone
// gives an empty amount.
func decimalTexts(cost string, before sql.NullString) ([]string, error) {
	now, err := domain.ParseDecimal(cost)
	if err != nil {
		return nil, fmt.Errorf("read amount %s: %w", cost, err)
	}
	if !before.Valid {
		return []string{now.String(), ""}, nil
	}
	was, err := domain.ParseDecimal(before.String)
	if err != nil {
		return nil, fmt.Errorf("read amount %s: %w", before.String, err)
	}
	return []string{now.String(), was.String()}, nil
}

// moneyText is an amount rounded to the minor units of its currency, with the currency, for example "12.40 USD".
func moneyText(amount, currency string) (string, error) {
	m, err := domain.ParseMoney(amount, currency)
	if err != nil {
		return "", fmt.Errorf("read amount %s %s: %w", amount, currency, err)
	}
	return m.Rounded().String() + " " + currency, nil
}

// ValidationResult is what a validation found, besides the comparison with active records.
type ValidationResult struct {
	RowsRejected int64
	Problems     []Problem
	Currencies   []domain.Currency
	ChargePeriod *domain.Period
}

// FinishValidation compares the staged rows with the active records, stores
// the counts and the summary, and moves the import to the validated state.
func (s *Store) FinishValidation(ctx context.Context, importID string, v ValidationResult) (Import, error) {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		parts, c, err := compare(ctx, tx, importID)
		if err != nil {
			return err
		}
		summary := Validation{RowsReady: c.rowsNew, Problems: v.Problems, Currencies: v.Currencies}
		if err := saveCounts(ctx, tx, importID, c, v.RowsRejected, parts, v.Currencies, &summary, v.ChargePeriod); err != nil {
			return err
		}
		_, err = moveImport(ctx, tx, importID, domain.ImportValidated, "validation complete")
		return err
	})
	if err != nil {
		return Import{}, err
	}
	return s.GetImport(ctx, importID)
}

// rowCounts is the result of the comparison with the active records.
type rowCounts struct {
	rowsNew, rowsDuplicate, rowsConflict int64
}

func countRows(parts []Partition) rowCounts {
	var c rowCounts
	for _, p := range parts {
		c.rowsNew += p.RowsNew
		c.rowsDuplicate += p.RowsDuplicate
		c.rowsConflict += p.RowsConflict
	}
	return c
}

// compare classifies the staged rows and counts them for each partition. Each partition gets the holder of its
// other active records. For a file of the user, the partitions of billing connections and quick starts follow
// the rules of section 5.1.7.
func compare(ctx context.Context, q queryer, importID string) ([]Partition, rowCounts, error) {
	if err := classify(ctx, q, importID); err != nil {
		return nil, rowCounts{}, err
	}
	connectionID, err := importConnection(ctx, q, importID)
	if err != nil {
		return nil, rowCounts{}, err
	}
	holders, err := stagedHolders(ctx, q, importID, connectionID)
	if err != nil {
		return nil, rowCounts{}, err
	}
	if connectionID == "" {
		if err := markHeld(ctx, q, importID, holders); err != nil {
			return nil, rowCounts{}, err
		}
	}
	parts, err := stagedPartitions(ctx, q, importID)
	if err != nil {
		return nil, rowCounts{}, err
	}
	for i := range parts {
		if h, ok := holders[parts[i].PartitionKey]; ok {
			parts[i].HeldBy = &h
		}
	}
	return parts, countRows(parts), nil
}

func saveCounts(ctx context.Context, q queryer, id string, c rowCounts, rowsRejected int64,
	parts []Partition, currencies []domain.Currency, summary *Validation, period *domain.Period) error {
	partsText, err := jsonText(parts)
	if err != nil {
		return err
	}
	currencyText, err := jsonText(currencies)
	if err != nil {
		return err
	}
	summaryText, err := jsonText(summary)
	if err != nil {
		return err
	}
	var from, to any
	if period != nil {
		from, to = period.From.Time(), period.To.Time()
	}
	_, err = q.ExecContext(ctx, `UPDATE import SET rows_new = ?, rows_duplicate = ?, rows_conflict = ?,
		rows_rejected = ?, partitions = CAST(? AS JSON), currency_set = CAST(CAST(? AS JSON) AS VARCHAR[]),
		validation = CAST(? AS JSON), charge_period_from = ?, charge_period_to = ? WHERE id = ?`,
		c.rowsNew, c.rowsDuplicate, c.rowsConflict, rowsRejected, partsText, currencyText, summaryText, from, to, id)
	if err != nil {
		return fmt.Errorf("save validation of import %s: %w", id, err)
	}
	return nil
}

// Recompare compares the staged rows of a validated import with the active
// records again and stores the new counts. Another import can have changed
// the active records since the validation.
func (s *Store) Recompare(ctx context.Context, importID string) (Import, error) {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		imp, err := getImport(ctx, tx, importID)
		if err != nil {
			return err
		}
		if imp.State != domain.ImportValidated {
			return domain.Errorf(domain.KindConflict, stateFix(imp.State), "Import %s is %s, not validated.", importID, imp.State)
		}
		if imp.Kind != domain.KindBilling {
			return recompareObservations(ctx, tx, imp)
		}
		parts, c, err := compare(ctx, tx, importID)
		if err != nil {
			return err
		}
		summary := imp.Validation
		if summary != nil {
			summary.RowsReady = c.rowsNew
		}
		return saveCounts(ctx, tx, importID, c, imp.RowsRejected, parts, imp.Currencies, summary, imp.ChargePeriod)
	})
	if err != nil {
		return Import{}, err
	}
	return s.GetImport(ctx, importID)
}
