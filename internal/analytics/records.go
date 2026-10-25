package analytics

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

const defaultRecordsLimit = 100

// recordsFrom is the active cost records, with the latest tags of each
// resource when tagValues is latest.
func recordsFrom(tagValues domain.TagValues) source {
	if tagValues == domain.TagValuesLatest {
		return source{records: true, from: `(SELECT r.* REPLACE (COALESCE(l.tags, r.tags) AS tags)
			FROM cost_record r LEFT JOIN ` + latestTagsSQL + ` l ON r.resource_id = l.resource_id
			WHERE r.superseded_by_import IS NULL)`}
	}
	return source{records: true, from: "(SELECT * FROM cost_record WHERE superseded_by_import IS NULL)"}
}

// untilDataEnd cuts p at the data end date, as the other functions do. The
// parts of a long charge after that date count only when data for those days
// arrives (section 5.3.4, rule 3). It reports false when no day of p remains.
func (e *Engine) untilDataEnd(ctx context.Context, p domain.Period) (domain.Period, bool, error) {
	_, end, err := e.dataDates(ctx)
	if err != nil || end == nil {
		return p, false, err
	}
	if p.To.Compare(*end) > 0 {
		p.To = *end
	}
	return p, p.From.Compare(p.To) <= 0, nil
}

// recordsWhere selects the records in the scope that have cost in the
// period. A charge longer than one day is in the period when one of its
// days is.
func recordsWhere(src source, scope domain.Scope, p domain.Period) where {
	var w where
	w.scope(src, scope)
	w.add("charge_date <= CAST(? AS DATE) AND last_charge_date >= CAST(? AS DATE)", p.To.String(), p.From.String())
	return w
}

const recordColumns = `id, import_id, source_file, source_row, charge_date, charge_period_start, charge_period_end,
	billing_period_start, provider, billing_account_id, COALESCE(sub_account_id, ''), COALESCE(service_category, ''),
	service_name, COALESCE(resource_id, ''), COALESCE(resource_name, ''), COALESCE(region_id, ''),
	COALESCE(sku_id, ''), COALESCE(sku_price_id, ''), COALESCE(pricing_category, ''),
	CAST(consumed_quantity AS VARCHAR), COALESCE(consumed_unit, ''), charge_category, charge_frequency,
	charge_frequency_inferred, cost_kind, CAST(billed_cost AS VARCHAR), CAST(effective_cost AS VARCHAR),
	CAST(list_cost AS VARCHAR), currency, CAST(to_json(tags) AS VARCHAR), CAST(to_json(missing_fields) AS VARCHAR)`

// periodColumns are the parts of the billed, effective, and list cost of each
// record inside the period. They add the same daily parts that the daily
// rollup adds (section 5.3.4, rule 3). Thus the sum of the records of a number
// is equal to the number.
var periodColumns = `, CAST(` + periodPart("billed_cost") + ` AS VARCHAR), CAST(` + periodPart("effective_cost") +
	` AS VARCHAR), CAST(` + periodPart("list_cost") + ` AS VARCHAR)`

func periodPart(column string) string {
	return "CASE WHEN spread IS NULL THEN " + column + " ELSE list_sum(list_transform(list_filter(spread, " +
		"p -> p.charge_date BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)), p -> p." + column + ")) END"
}

func periodArgs(p domain.Period) []any {
	var args []any
	for range 3 {
		args = append(args, p.From.String(), p.To.String())
	}
	return args
}

const recordOrder = " ORDER BY charge_date DESC, import_id, source_file, source_row, id"

// scanRecord reads the record columns, and the period columns when inPeriod is not nil.
func scanRecord(r *sql.Rows, inPeriod *RecordPeriodCost) (CostRecord, error) {
	var c CostRecord
	var chargeDate, billingStart time.Time
	var pricing, chargeCategory, frequency, kind, currency, billed, effective, tags, missing string
	var quantity, list sql.NullString
	var periodBilled, periodEffective, periodList sql.NullString
	dest := []any{&c.ID, &c.ImportID, &c.SourceFile, &c.SourceRow, &chargeDate, &c.ChargePeriodStart, &c.ChargePeriodEnd,
		&billingStart, &c.Provider, &c.BillingAccountID, &c.SubAccountID, &c.ServiceCategory,
		&c.ServiceName, &c.ResourceID, &c.ResourceName, &c.RegionID,
		&c.SkuID, &c.SkuPriceID, &pricing,
		&quantity, &c.ConsumedUnit, &chargeCategory, &frequency,
		&c.ChargeFrequencyInferred, &kind, &billed, &effective,
		&list, &currency, &tags, &missing}
	if inPeriod != nil {
		dest = append(dest, &periodBilled, &periodEffective, &periodList)
	}
	if err := r.Scan(dest...); err != nil {
		return CostRecord{}, fmt.Errorf("read cost record: %w", err)
	}
	var err error
	c.ChargeDate, c.BillingPeriodStart = domain.DateOf(chargeDate), domain.DateOf(billingStart)
	c.PricingCategory, c.ChargeCategory = domain.PricingCategory(pricing), domain.ChargeCategory(chargeCategory)
	c.ChargeFrequency, c.CostKind = domain.ChargeFrequency(frequency), domain.CostKind(kind)
	cur := domain.Currency(currency)
	if c.BilledCost.Amount, err = parseDecimal(billed); err != nil {
		return CostRecord{}, err
	}
	if c.EffectiveCost.Amount, err = parseDecimal(effective); err != nil {
		return CostRecord{}, err
	}
	c.BilledCost.Currency, c.EffectiveCost.Currency = cur, cur
	if quantity.Valid {
		q, err := parseDecimal(quantity.String)
		if err != nil {
			return CostRecord{}, err
		}
		c.ConsumedQuantity = &q
	}
	if list.Valid {
		l, err := parseDecimal(list.String)
		if err != nil {
			return CostRecord{}, err
		}
		c.ListCost = &domain.Money{Amount: l, Currency: cur}
	}
	if err := json.Unmarshal([]byte(tags), &c.Tags); err != nil {
		return CostRecord{}, fmt.Errorf("read tags of cost record %s: %w", c.ID, err)
	}
	if err := json.Unmarshal([]byte(missing), &c.MissingFields); err != nil {
		return CostRecord{}, fmt.Errorf("read missing fields of cost record %s: %w", c.ID, err)
	}
	if c.Tags == nil {
		c.Tags = map[string]string{}
	}
	if c.MissingFields == nil {
		c.MissingFields = []domain.BillingField{}
	}
	if inPeriod != nil {
		if *inPeriod, err = scanPeriodCost(cur, periodBilled, periodEffective, periodList); err != nil {
			return CostRecord{}, err
		}
	}
	return c, nil
}

func scanPeriodCost(cur domain.Currency, billed, effective, list sql.NullString) (RecordPeriodCost, error) {
	money := func(s sql.NullString) (*domain.Money, error) {
		if !s.Valid {
			return nil, nil
		}
		d, err := parseDecimal(s.String)
		if err != nil {
			return nil, err
		}
		return &domain.Money{Amount: d, Currency: cur}, nil
	}
	var p RecordPeriodCost
	b, err := money(billed)
	if err != nil {
		return p, err
	}
	e, err := money(effective)
	if err != nil {
		return p, err
	}
	if b == nil || e == nil {
		return p, fmt.Errorf("read cost record: the record has no cost in the period")
	}
	p.BilledCost, p.EffectiveCost = *b, *e
	p.ListCost, err = money(list)
	return p, err
}

// cursor is the position after the last record of a page.
type cursor struct {
	ChargeDate string `json:"d"`
	ImportID   string `json:"i"`
	SourceFile string `json:"f"`
	SourceRow  int64  `json:"r"`
	ID         string `json:"id"`
}

func encodeCursor(c CostRecord) (string, error) {
	b, err := json.Marshal(cursor{c.ChargeDate.String(), c.ImportID, c.SourceFile, c.SourceRow, c.ID})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func decodeCursor(s string) (cursor, error) {
	var c cursor
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err == nil {
		_, err = domain.ParseDate(c.ChargeDate)
	}
	if err != nil {
		return cursor{}, domain.Errorf(domain.KindInvalid, "Send the next_cursor of the previous page, or no cursor for the first page.", "The cursor is not valid.")
	}
	return c, nil
}

// afterCursor selects the records after the cursor in the record order.
func afterCursor(c cursor) (string, []any) {
	cond := `(charge_date < CAST(? AS DATE) OR (charge_date = CAST(? AS DATE) AND (import_id > ? OR (import_id = ? AND
		(source_file > ? OR (source_file = ? AND (source_row > ? OR (source_row = ? AND id > ?))))))))`
	return cond, []any{c.ChargeDate, c.ChargeDate, c.ImportID, c.ImportID, c.SourceFile, c.SourceFile, c.SourceRow, c.SourceRow, c.ID}
}

// Records returns one page of the active cost records that make a number (section 5.3.2).
func (e *Engine) Records(ctx context.Context, req RecordsRequest) (RecordsResponse, error) {
	req.TagValues = defaultTagValues(req.TagValues)
	if req.Limit == 0 {
		req.Limit = defaultRecordsLimit
	}
	if err := validateScope(req.Scope); err != nil {
		return RecordsResponse{}, err
	}
	refReq := req
	refReq.Cursor = ""
	ref, err := domain.NewQueryRef(domain.QueryRecords, refReq)
	if err != nil {
		return RecordsResponse{}, err
	}
	src := recordsFrom(req.TagValues)
	resp := RecordsResponse{QueryRef: ref, Records: []CostRecord{}, Sources: []RecordSource{}}
	p, ok, err := e.untilDataEnd(ctx, req.Period)
	if err != nil || !ok {
		return resp, err
	}
	req.Period = p
	w := recordsWhere(src, req.Scope, req.Period)
	if err := e.db.QueryRowContext(ctx, "SELECT count(*) FROM "+src.from+w.sql(), w.args...).Scan(&resp.TotalCount); err != nil {
		return RecordsResponse{}, fmt.Errorf("count cost records: %w", err)
	}
	if resp.Sources, err = e.recordSources(ctx, src, w); err != nil {
		return RecordsResponse{}, err
	}
	page := w
	if req.Cursor != "" {
		c, err := decodeCursor(req.Cursor)
		if err != nil {
			return RecordsResponse{}, err
		}
		cond, args := afterCursor(c)
		page.add(cond, args...)
	}
	args := append(periodArgs(req.Period), page.args...)
	rows, err := e.db.QueryContext(ctx, "SELECT "+recordColumns+periodColumns+" FROM "+src.from+page.sql()+recordOrder+" LIMIT ?",
		append(args, req.Limit+1)...)
	if err != nil {
		return RecordsResponse{}, fmt.Errorf("read cost records: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var inPeriod RecordPeriodCost
		c, err := scanRecord(rows, &inPeriod)
		if err != nil {
			return RecordsResponse{}, err
		}
		c.PeriodCost = &inPeriod
		resp.Records = append(resp.Records, c)
	}
	if err := rows.Err(); err != nil {
		return RecordsResponse{}, fmt.Errorf("read cost records: %w", err)
	}
	if len(resp.Records) > req.Limit {
		resp.Records = resp.Records[:req.Limit]
		if resp.NextCursor, err = encodeCursor(resp.Records[req.Limit-1]); err != nil {
			return RecordsResponse{}, err
		}
	}
	return resp, nil
}

func (e *Engine) recordSources(ctx context.Context, src source, w where) ([]RecordSource, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT r.import_id, i.source_name, i.created_at, COALESCE(m.name, ''),
			r.first_row, r.last_row, r.n
		FROM (SELECT import_id, min(source_row) AS first_row, max(source_row) AS last_row, count(*) AS n
			FROM `+src.from+w.sql()+` GROUP BY import_id) r
		JOIN import i ON i.id = r.import_id
		LEFT JOIN mapping_profile m ON m.id = i.mapping_profile_id
		ORDER BY i.created_at, r.import_id`, w.args...)
	if err != nil {
		return nil, fmt.Errorf("read the sources of cost records: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []RecordSource{}
	for rows.Next() {
		var s RecordSource
		if err := rows.Scan(&s.ImportID, &s.SourceName, &s.ImportedAt, &s.MappingProfileName, &s.FirstRow, &s.LastRow, &s.RecordCount); err != nil {
			return nil, fmt.Errorf("read the sources of cost records: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

var csvHeader = []string{
	"id", "import_id", "source_file", "source_row", "charge_date", "charge_period_start", "charge_period_end",
	"billing_period_start", "provider", "billing_account_id", "sub_account_id", "service_category", "service_name",
	"resource_id", "resource_name", "region_id", "sku_id", "sku_price_id", "pricing_category", "consumed_quantity",
	"consumed_unit", "charge_category", "charge_frequency", "charge_frequency_inferred", "cost_kind", "billed_cost",
	"effective_cost", "list_cost", "currency", "tags", "missing_fields",
	"period_billed_cost", "period_effective_cost", "period_list_cost",
}

// WriteRecordsCSV writes all active cost records in the scope and the period
// as CSV. The period columns hold the cost of each record inside the period,
// so their sum is equal to the number. It escapes text that a spreadsheet could run as a formula.
func (e *Engine) WriteRecordsCSV(ctx context.Context, req RecordsCSVRequest, out io.Writer) error {
	req.TagValues = defaultTagValues(req.TagValues)
	if err := validateScope(req.Scope); err != nil {
		return err
	}
	cw := csv.NewWriter(out)
	if err := cw.Write(csvHeader); err != nil {
		return err
	}
	p, ok, err := e.untilDataEnd(ctx, req.Period)
	if err != nil {
		return err
	}
	if !ok {
		cw.Flush()
		return cw.Error()
	}
	src := recordsFrom(req.TagValues)
	w := recordsWhere(src, req.Scope, p)
	rows, err := e.db.QueryContext(ctx, "SELECT "+recordColumns+periodColumns+" FROM "+src.from+w.sql()+recordOrder,
		append(periodArgs(p), w.args...)...)
	if err != nil {
		return fmt.Errorf("read cost records: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var inPeriod RecordPeriodCost
		c, err := scanRecord(rows, &inPeriod)
		if err != nil {
			return err
		}
		c.PeriodCost = &inPeriod
		if err := cw.Write(csvRow(c)); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read cost records: %w", err)
	}
	cw.Flush()
	return cw.Error()
}

func csvRow(c CostRecord) []string {
	// Marshal cannot fail for a map of strings and a list of strings.
	tags, _ := json.Marshal(c.Tags)
	missing, _ := json.Marshal(c.MissingFields)
	quantity, list, periodList := "", "", ""
	if c.ConsumedQuantity != nil {
		quantity = c.ConsumedQuantity.String()
	}
	if c.ListCost != nil {
		list = c.ListCost.Amount.String()
	}
	if c.PeriodCost.ListCost != nil {
		periodList = c.PeriodCost.ListCost.Amount.String()
	}
	t := domain.SafeCSVText
	return []string{
		t(c.ID), t(c.ImportID), t(c.SourceFile), strconv.FormatInt(c.SourceRow, 10), c.ChargeDate.String(),
		c.ChargePeriodStart.UTC().Format(time.RFC3339), c.ChargePeriodEnd.UTC().Format(time.RFC3339),
		c.BillingPeriodStart.String(), t(c.Provider), t(c.BillingAccountID), t(c.SubAccountID), t(c.ServiceCategory),
		t(c.ServiceName), t(c.ResourceID), t(c.ResourceName), t(c.RegionID), t(c.SkuID), t(c.SkuPriceID),
		string(c.PricingCategory), quantity, t(c.ConsumedUnit), string(c.ChargeCategory), string(c.ChargeFrequency),
		strconv.FormatBool(c.ChargeFrequencyInferred), string(c.CostKind), c.BilledCost.Amount.String(),
		c.EffectiveCost.Amount.String(), list, string(c.BilledCost.Currency), t(string(tags)), t(string(missing)),
		c.PeriodCost.BilledCost.Amount.String(), c.PeriodCost.EffectiveCost.Amount.String(), periodList,
	}
}
