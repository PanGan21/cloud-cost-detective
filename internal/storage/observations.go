package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/duckdb/duckdb-go/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// MetricSample is one normalized metric sample (section 5.1.8).
type MetricSample struct {
	Alias      string
	Time       time.Time
	MetricName string
	Value      float64
	// Unit is the unit of the metric name, or the Unit value of a name that is not on the list.
	Unit   string
	Labels map[string]string
	// LabelKey is the sorted labels as text. The row key has it.
	LabelKey string
}

// InventoryRecord is one normalized inventory record (section 5.1.9).
type InventoryRecord struct {
	Alias        string
	ResourceType domain.ResourceType
	State        string
	AttachedTo   string
	// SizeBytes and RetentionDays are nil when the source has no value.
	SizeBytes     *float64
	InstanceType  string
	RetentionDays *int64
	Labels        map[string]string
	ObservedAt    time.Time
}

// StagedObservation is one validated row of a metrics or an inventory file. A
// rejected row has neither Metric nor Inventory, but Values and Problems.
type StagedObservation struct {
	Ordinal    int64
	SourceFile string
	SourceRow  int64
	Metric     *MetricSample
	Inventory  *InventoryRecord
	Values     map[string]string
	Problems   []RowProblem
}

// ObservationStager writes the staged rows of one metrics or inventory import with the DuckDB appender.
type ObservationStager struct {
	conn     *sql.Conn
	appender *duckdb.Appender
	importID string
	kind     domain.ImportKind
}

// BeginObservationStaging deletes earlier staged rows of the import and opens a writer for new ones.
func (s *Store) BeginObservationStaging(ctx context.Context, importID string, kind domain.ImportKind) (*ObservationStager, error) {
	table := map[domain.ImportKind]string{domain.KindMetrics: "staged_metric", domain.KindInventory: "staged_inventory"}[kind]
	if table == "" {
		return nil, fmt.Errorf("stage rows: %s files have no observations", kind)
	}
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
		appender, err = duckdb.NewAppenderFromConn(dc.(driver.Conn), "", table)
		return err
	})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("stage rows: %w", err)
	}
	return &ObservationStager{conn: conn, appender: appender, importID: importID, kind: kind}, nil
}

// Add appends one row.
func (st *ObservationStager) Add(r StagedObservation) error {
	args, err := st.values(r)
	if err != nil {
		return err
	}
	if err := st.appender.AppendRow(args...); err != nil {
		return fmt.Errorf("stage source row %d: %w", r.SourceRow, err)
	}
	return nil
}

// Close writes the remaining rows and closes the writer.
func (st *ObservationStager) Close() error {
	err := st.appender.Close()
	return errors.Join(err, st.conn.Close())
}

func (st *ObservationStager) values(r StagedObservation) ([]driver.Value, error) {
	head := []driver.Value{st.importID, r.Ordinal, r.SourceFile, r.SourceRow}
	switch {
	case r.Metric != nil:
		m := r.Metric
		key := m.Alias + "\x1f" + m.MetricName + "\x1f" + m.Time.UTC().Format(time.RFC3339Nano) + "\x1f" + m.LabelKey
		return append(head, key, "new", nil, nil, m.Alias, m.Time.UTC(), m.MetricName, m.Value, m.Unit,
			mapValue(m.Labels), m.LabelKey), nil
	case r.Inventory != nil:
		v := r.Inventory
		key := v.Alias + "\x1f" + v.ObservedAt.UTC().Format(time.RFC3339Nano)
		var size, retention driver.Value
		if v.SizeBytes != nil {
			size = *v.SizeBytes
		}
		if v.RetentionDays != nil {
			retention = *v.RetentionDays
		}
		return append(head, key, "new", nil, nil, v.Alias, string(v.ResourceType), nullString(v.State),
			nullString(v.AttachedTo), size, nullString(v.InstanceType), retention, mapValue(v.Labels), v.ObservedAt.UTC()), nil
	}
	values, err := json.Marshal(r.Values)
	if err != nil {
		return nil, err
	}
	problems, err := json.Marshal(r.Problems)
	if err != nil {
		return nil, err
	}
	columns := 15
	if st.kind == domain.KindInventory {
		columns = 17
	}
	out := make([]driver.Value, columns)
	copy(out, head)
	out[5], out[6], out[7] = "rejected", string(values), string(problems)
	return out, nil
}

// observation describes the tables of one kind: the staged table, the final
// table, the columns of the row key, the columns that the commit writes, and
// the order of the commit (section 5.2).
type observation struct {
	source        domain.AliasSource
	staged, final string
	keys          []string
	columns       string
	order         string
	// same compares the values of two rows with the same row key.
	same func(a, b string) string
}

var observations = map[domain.ImportKind]observation{
	domain.KindMetrics: {
		source: domain.SourceMetrics, staged: "staged_metric", final: "metric_sample",
		keys:    []string{"alias", "metric_name", "ts", "label_key"},
		columns: `import_id, source_file, source_row, alias, ts, metric_name, "value", unit, labels, label_key`,
		order:   "alias, metric_name, ts",
		same:    func(a, b string) string { return a + `."value" = ` + b + `."value"` },
	},
	domain.KindInventory: {
		source: domain.SourceInventory, staged: "staged_inventory", final: "inventory_record",
		keys: []string{"alias", "observed_at"},
		columns: `import_id, source_file, source_row, alias, resource_type, state, attached_to, size_bytes, instance_type,
			retention_days, labels, observed_at`,
		order: "alias, observed_at",
		same: func(a, b string) string {
			values := func(t string) string {
				return fmt.Sprintf(`[%[1]s.resource_type, %[1]s.state, %[1]s.attached_to, CAST(%[1]s.size_bytes AS VARCHAR),
					%[1]s.instance_type, CAST(%[1]s.retention_days AS VARCHAR), CAST(list_sort(map_entries(%[1]s.labels)) AS VARCHAR)]`, t)
			}
			return values(a) + " IS NOT DISTINCT FROM " + values(b)
		},
	},
}

// observationOf returns the tables of an alias source.
func observationOf(source domain.AliasSource) (observation, bool) {
	for _, o := range observations {
		if o.source == source {
			return o, true
		}
	}
	return observation{}, false
}

func (o observation) keyMatch(a, b string) string {
	parts := make([]string, len(o.keys))
	for i, k := range o.keys {
		parts[i] = a + "." + k + " = " + b + "." + k
	}
	return strings.Join(parts, " AND ")
}

// classifyObservations marks each staged row of an import that is not
// rejected as new, duplicate (the row key and the values of an earlier row),
// or differs (the row key of an earlier row with other values). An earlier row
// is a row in the workspace or a row before it in the same import. The tool
// keeps the earlier values (section 5.1.8, duplicates).
func classifyObservations(ctx context.Context, q queryer, o observation, importID string) error {
	steps := []string{
		"UPDATE " + o.staged + " SET result = 'new' WHERE import_id = ? AND result <> 'rejected'",
		"UPDATE " + o.staged + " s SET result = CASE WHEN " + o.same("f", "s") + " THEN 'duplicate' ELSE 'differs' END " +
			"FROM (SELECT * FROM " + o.staged + " WHERE import_id = ? AND result <> 'rejected' " +
			"QUALIFY row_number() OVER (PARTITION BY " + strings.Join(o.keys, ", ") + " ORDER BY ordinal) = 1) f " +
			"WHERE s.import_id = f.import_id AND s.result = 'new' AND " + o.keyMatch("f", "s") + " AND s.ordinal > f.ordinal",
		"UPDATE " + o.staged + " s SET result = CASE WHEN " + o.same("f", "s") + " THEN 'duplicate' ELSE 'differs' END " +
			"FROM " + o.final + " f WHERE s.import_id = ? AND s.result = 'new' AND " + o.keyMatch("f", "s"),
	}
	for _, q2 := range steps {
		if _, err := q.ExecContext(ctx, q2, importID); err != nil {
			return fmt.Errorf("compare rows with the workspace: %w", err)
		}
	}
	return nil
}

// ObservationCounts is the result of the comparison of the staged rows of a
// metrics or an inventory import with the workspace.
type ObservationCounts struct {
	New       int64
	Duplicate int64
	Differs   int64
	// UnlinkedAliases is the number of aliases of the new rows that have no link to a
	// billing resource now, and UnlinkedRows is the number of their new rows.
	UnlinkedAliases int64
	UnlinkedRows    int64
	// OutsideBilling is the number of new samples whose UTC date is outside the dates of the active cost records.
	// With no cost records, it is 0: the line about the missing bill covers that case.
	OutsideBilling int64
}

// CompareObservations classifies the staged rows of a metrics or an inventory
// import and counts them for the validation summary.
func (s *Store) CompareObservations(ctx context.Context, importID string, kind domain.ImportKind) (ObservationCounts, error) {
	var out ObservationCounts
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		o := observations[kind]
		if err := classifyObservations(ctx, tx, o, importID); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE result = 'new'), count(*) FILTER (WHERE result = 'duplicate'),
			count(*) FILTER (WHERE result = 'differs') FROM `+o.staged+` WHERE import_id = ?`, importID).
			Scan(&out.New, &out.Duplicate, &out.Differs)
		if err != nil {
			return fmt.Errorf("count rows of import %s: %w", importID, err)
		}
		if out.UnlinkedAliases, out.UnlinkedRows, err = unlinkedStaged(ctx, tx, o, importID); err != nil {
			return err
		}
		if kind == domain.KindMetrics {
			err = tx.QueryRowContext(ctx, `SELECT count(*) FROM staged_metric s, (SELECT min(charge_date) AS first, max(charge_date) AS last
				FROM cost_record WHERE superseded_by_import IS NULL) b
				WHERE s.import_id = ? AND s.result = 'new' AND b.first IS NOT NULL AND CAST(s.ts AS DATE) NOT BETWEEN b.first AND b.last`,
				importID).Scan(&out.OutsideBilling)
			if err != nil {
				return fmt.Errorf("compare samples with the billing dates: %w", err)
			}
		}
		return nil
	})
	return out, err
}

// FinishObservationValidation stores the counts and the summary of a metrics
// or an inventory import and moves it to the validated state.
func (s *Store) FinishObservationValidation(ctx context.Context, importID string, c ObservationCounts, v ValidationResult) (Import, error) {
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		summary := Validation{RowsReady: c.New, Problems: v.Problems, Currencies: []domain.Currency{}}
		counts := rowCounts{rowsNew: c.New, rowsDuplicate: c.Duplicate + c.Differs}
		if err := saveCounts(ctx, tx, importID, counts, v.RowsRejected, []Partition{}, []domain.Currency{}, &summary, v.ChargePeriod); err != nil {
			return err
		}
		_, err := moveImport(ctx, tx, importID, domain.ImportValidated, "validation complete")
		return err
	})
	if err != nil {
		return Import{}, err
	}
	return s.GetImport(ctx, importID)
}

// commitObservations writes the new staged rows of a metrics or an inventory
// import, in the order of section 5.2, and links the aliases again.
func commitObservations(ctx context.Context, tx *sql.Tx, imp Import, progress Progress) error {
	o := observations[imp.Kind]
	progress(10, "Comparing rows with the workspace")
	if err := classifyObservations(ctx, tx, o, imp.ID); err != nil {
		return err
	}
	progress(30, "Writing rows")
	q := "INSERT INTO " + o.final + " SELECT " + o.columns + " FROM " + o.staged +
		" WHERE import_id = ? AND result = 'new' ORDER BY " + o.order
	res, err := tx.ExecContext(ctx, q, imp.ID)
	if err != nil {
		return fmt.Errorf("write rows of import %s: %w", imp.ID, err)
	}
	written, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("write rows of import %s: %w", imp.ID, err)
	}
	var skipped int64
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+o.staged+" WHERE import_id = ? AND result IN ('duplicate', 'differs')",
		imp.ID).Scan(&skipped); err != nil {
		return fmt.Errorf("count rows of import %s: %w", imp.ID, err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE import SET rows_new = ?, rows_duplicate = ? WHERE id = ?", written, skipped, imp.ID); err != nil {
		return fmt.Errorf("save commit of import %s: %w", imp.ID, err)
	}
	progress(80, "Matching resources")
	return rematch(ctx, tx)
}

// MetricCount is the number of samples of one metric name.
type MetricCount struct {
	MetricName string
	Samples    int64
}

// ImportMetricCounts returns the number of samples of each metric name of a committed metrics import, sorted by name.
func (s *Store) ImportMetricCounts(ctx context.Context, id string) ([]MetricCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT metric_name, count(*) FROM metric_sample WHERE import_id = ?
		GROUP BY metric_name ORDER BY metric_name`, id)
	if err != nil {
		return nil, fmt.Errorf("count the samples of import %s: %w", id, err)
	}
	defer func() { _ = rows.Close() }()
	out := []MetricCount{}
	for rows.Next() {
		var c MetricCount
		if err := rows.Scan(&c.MetricName, &c.Samples); err != nil {
			return nil, fmt.Errorf("count the samples of import %s: %w", id, err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ImportUnlinkedAliases returns the number of aliases of a committed metrics or
// inventory import that have no link to a billing resource.
func (s *Store) ImportUnlinkedAliases(ctx context.Context, id string, kind domain.ImportKind) (int64, error) {
	o, ok := observations[kind]
	if !ok {
		return 0, nil
	}
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT DISTINCT alias FROM `+o.final+` WHERE import_id = ?) a
		WHERE NOT EXISTS (SELECT 1 FROM resource_identity i WHERE i.alias_source = ? AND i.alias = a.alias
			AND i.billing_resource_id IS NOT NULL)`, id, string(o.source)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count the aliases of import %s: %w", id, err)
	}
	return n, nil
}

// recompareObservations compares the staged rows of a validated metrics or
// inventory import with the workspace again and stores the new counts.
func recompareObservations(ctx context.Context, tx *sql.Tx, imp Import) error {
	o := observations[imp.Kind]
	if err := classifyObservations(ctx, tx, o, imp.ID); err != nil {
		return err
	}
	var c rowCounts
	err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE result = 'new'), count(*) FILTER (WHERE result IN ('duplicate', 'differs'))
		FROM `+o.staged+` WHERE import_id = ?`, imp.ID).Scan(&c.rowsNew, &c.rowsDuplicate)
	if err != nil {
		return fmt.Errorf("count rows of import %s: %w", imp.ID, err)
	}
	summary := imp.Validation
	if summary != nil {
		summary.RowsReady = c.rowsNew
	}
	return saveCounts(ctx, tx, imp.ID, c, imp.RowsRejected, []Partition{}, []domain.Currency{}, summary, imp.ChargePeriod)
}
