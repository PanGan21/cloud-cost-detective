package yamlrule

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/duckdb/duckdb-go/v2"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
	"github.com/PanGan21/cloud-cost-detective/internal/plugins"
)

const (
	// timeLimit is the time limit of a query (section 5.11.4).
	timeLimit = 10 * time.Second
	// maxRows is the largest number of result rows.
	maxRows = 1000
)

// failure is a query that fails a statement check or a limit. problem is the text of the validation, and reason
// is the reason of the run status failed (section 5.11.7). detail is the full error, only for the server log.
type failure struct {
	problem plugins.Problem
	reason  string
	detail  string
}

func (f *failure) Error() string {
	if f.detail == "" {
		return f.reason
	}
	return f.reason + " " + f.detail
}

// checkFailure is a failed statement check. Its reason is the text and the fix in one sentence pair.
func checkFailure(text, fix string) *failure {
	return &failure{problem: plugins.Problem{Text: text, Fix: fix}, reason: text + " " + fix}
}

var (
	failTime   = &failure{reason: "The query took more than 10 seconds. Make the query simpler or the window shorter."}
	failRows   = &failure{reason: "The query gave more than 1,000 rows. Make the limits of the rule stricter."}
	failMemory = &failure{reason: "The query used more than 1 GB of memory."}
)

// queryFailed is the failure of a query that DuckDB refused. At a run, the text names only the type of the DuckDB
// error, so that it names no value of the data. The validation runs on empty tables, so it gives the first line.
func queryFailed(err error, atRun bool) *failure {
	msg, _, _ := strings.Cut(err.Error(), "\n")
	msg = strings.TrimSpace(msg)
	if strings.Contains(msg, "max_expression_depth") {
		// A rule cannot change the settings of DuckDB, so the fix of DuckDB does not help.
		text := "The query has too many nested expressions. Make the query simpler."
		return &failure{problem: plugins.Problem{Text: text, Fix: "Correct rule.query in plugin.yaml."}, reason: text, detail: err.Error()}
	}
	if atRun {
		msg, _, _ = strings.Cut(msg, ": ")
	}
	text := "The query failed: " + strings.TrimSuffix(msg, ".") + "."
	return &failure{problem: plugins.Problem{Text: text, Fix: "Correct rule.query in plugin.yaml."}, reason: text, detail: err.Error()}
}

// sqlType is the DuckDB type of a parameter. The host casts each parameter to its type and binds its text.
type sqlType string

const (
	typeDate    sqlType = "DATE"
	typeInteger sqlType = "INTEGER"
	typeDecimal sqlType = "DECIMAL(38, 10)"
)

// paramTypes returns the type of each parameter that the query can use: the reserved names and params.
func paramTypes(d Definition) map[string]sqlType {
	out := map[string]sqlType{"reference_date": typeDate, "period_start": typeDate, "window_days": typeInteger}
	for _, p := range d.Params {
		out[p.Name] = typeDecimal
		if p.Unit == domain.ParamDays || p.Unit == domain.ParamWeeks {
			out[p.Name] = typeInteger
		}
	}
	return out
}

// compile does the statement checks of section 5.11.4 on the query. It returns the SQL that the host runs: the
// query as DuckDB serialized it, with a cast of each parameter to its type, inside a query that keeps at most
// maxRows + 1 rows. Thus the host runs only the statement that the checks saw, with no comment and no other statement.
func (s *sandbox) compile(ctx context.Context, d Definition) (string, error) {
	tree, err := s.serialize(ctx, d.Query)
	if err != nil {
		return "", err
	}
	casts, err := s.castNodes(ctx)
	if err != nil {
		return "", err
	}
	pol, err := s.policy(ctx)
	if err != nil {
		return "", err
	}
	c := &checker{types: paramTypes(d), policy: pol, ctes: map[string]bool{}}
	if err := c.collectCTEs(tree); err != nil {
		return "", err
	}
	tree, err = rewrite(tree, c, casts)
	if err != nil {
		return "", err
	}
	text, err := json.Marshal(tree)
	if err != nil {
		return "", fmt.Errorf("write the query tree: %w", err)
	}
	var canonical string
	if err := s.conn.QueryRowContext(ctx, "SELECT json_deserialize_sql(CAST(? AS JSON))", string(text)).Scan(&canonical); err != nil {
		return "", fmt.Errorf("read the query tree: %w", err)
	}
	return fmt.Sprintf("SELECT * FROM (%s) LIMIT %d", canonical, maxRows+1), nil
}

// serialize returns the tree of the one SELECT statement of the query. json_serialize_sql serializes only SELECT
// statements, and it must run before a prepare: the driver runs each statement before the last one at prepare.
func (s *sandbox) serialize(ctx context.Context, query string) (any, error) {
	var text string
	if err := s.conn.QueryRowContext(ctx, "SELECT CAST(json_serialize_sql(CAST(? AS VARCHAR)) AS VARCHAR)", query).Scan(&text); err != nil {
		return nil, fmt.Errorf("serialize the query: %w", err)
	}
	var out struct {
		Error        bool              `json:"error"`
		ErrorType    string            `json:"error_type"`
		ErrorMessage string            `json:"error_message"`
		Statements   []json.RawMessage `json:"statements"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil, fmt.Errorf("read the serialized query: %w", err)
	}
	oneSelect := checkFailure("The query must be exactly one SELECT statement.", "Remove the other statements. A rule cannot change data or settings.")
	switch {
	case out.Error && out.ErrorType == "not implemented":
		return nil, oneSelect
	case out.Error:
		return nil, queryFailed(errors.New(out.ErrorMessage), false)
	case len(out.Statements) != 1:
		return nil, oneSelect
	}
	var tree any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&tree); err != nil {
		return nil, fmt.Errorf("read the serialized query: %w", err)
	}
	return tree, nil
}

// castNodes returns the serialized cast of a parameter to each type, with no child.
func (s *sandbox) castNodes(ctx context.Context) (map[sqlType]map[string]any, error) {
	types := []sqlType{typeDate, typeInteger, typeDecimal}
	parts := make([]string, len(types))
	for i, t := range types {
		parts[i] = "CAST(NULL AS " + string(t) + ")"
	}
	tree, err := s.serialize(ctx, "SELECT "+strings.Join(parts, ", "))
	if err != nil {
		return nil, err
	}
	list, ok := path(tree, "statements", 0, "node", "select_list").([]any)
	if !ok || len(list) != len(types) {
		return nil, errors.New("read the serialized casts: the select list has an unknown form")
	}
	out := map[sqlType]map[string]any{}
	for i, t := range types {
		node, ok := list[i].(map[string]any)
		if !ok || node["class"] != "CAST" {
			return nil, errors.New("read the serialized casts: a cast has an unknown form")
		}
		out[t] = node
	}
	return out, nil
}

// path returns the value at the keys and indexes of a JSON tree, or nil.
func path(v any, keys ...any) any {
	for _, k := range keys {
		switch k := k.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			l, _ := v.([]any)
			if k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}

// rewrite checks each node of the tree with c. It puts each parameter inside a cast to its type.
func rewrite(v any, c *checker, casts map[sqlType]map[string]any) (any, error) {
	switch v := v.(type) {
	case []any:
		for i, item := range v {
			n, err := rewrite(item, c, casts)
			if err != nil {
				return nil, err
			}
			v[i] = n
		}
		return v, nil
	case map[string]any:
		if err := c.check(v); err != nil {
			return nil, err
		}
		if v["class"] == "PARAMETER" {
			return castOf(v, casts[c.types[fmt.Sprint(v["identifier"])]]), nil
		}
		for k, item := range v {
			n, err := rewrite(item, c, casts)
			if err != nil {
				return nil, err
			}
			v[k] = n
		}
	}
	return v, nil
}

// castOf returns a copy of the cast node with the parameter as its child. The alias of the parameter moves to the cast.
func castOf(param, cast map[string]any) map[string]any {
	out := make(map[string]any, len(cast))
	for k, v := range cast {
		out[k] = v
	}
	child := make(map[string]any, len(param))
	for k, v := range param {
		child[k] = v
	}
	out["alias"], child["alias"] = param["alias"], ""
	out["child"] = child
	return out
}

// column is one result column of a query.
type column struct {
	name string
	typ  duckdb.Type
}

// prepare prepares the compiled SQL and calls fn with the statement. The statement must be a SELECT.
func (s *sandbox) prepare(ctx context.Context, compiled string, atRun bool, fn func(*duckdb.Stmt, []column) error) error {
	return s.conn.Raw(func(dc any) error {
		ds, err := dc.(driver.ConnPrepareContext).PrepareContext(ctx, compiled)
		if err != nil {
			return queryFailed(err, atRun)
		}
		stmt, ok := ds.(*duckdb.Stmt)
		if !ok {
			return errors.Join(errors.New("prepare the query: the driver gave an unknown statement"), ds.Close())
		}
		err = withColumns(stmt, fn)
		return errors.Join(err, stmt.Close())
	})
}

func withColumns(stmt *duckdb.Stmt, fn func(*duckdb.Stmt, []column) error) error {
	if t, err := stmt.StatementType(); err != nil || t != duckdb.STATEMENT_TYPE_SELECT {
		return checkFailure("The query must be exactly one SELECT statement.", "Remove the other statements. A rule cannot change data or settings.")
	}
	n, err := stmt.ColumnCount()
	if err != nil {
		return fmt.Errorf("read the result columns: %w", err)
	}
	cols := make([]column, n)
	for i := range cols {
		if cols[i].name, err = stmt.ColumnName(i); err != nil {
			return fmt.Errorf("read the result columns: %w", err)
		}
		if cols[i].typ, err = stmt.ColumnType(i); err != nil {
			return fmt.Errorf("read the result columns: %w", err)
		}
	}
	return fn(stmt, cols)
}

// run runs the compiled query with the parameter values and returns the result rows. A query that passes a limit
// gives a failure.
func (s *sandbox) run(ctx context.Context, compiled string, args map[string]string) ([]column, [][]driver.Value, error) {
	var cols []column
	var rows [][]driver.Value
	err := s.prepare(ctx, compiled, true, func(stmt *duckdb.Stmt, c []column) error {
		cols = c
		named := make([]driver.NamedValue, 0, len(args))
		for i := 1; i <= stmt.NumInput(); i++ {
			name, err := stmt.ParamName(i)
			if err != nil {
				return fmt.Errorf("read the query parameters: %w", err)
			}
			named = append(named, driver.NamedValue{Name: name, Ordinal: i, Value: args[name]})
		}
		r, err := stmt.QueryContext(ctx, named)
		if err != nil {
			return err
		}
		rows, err = readRows(r, len(c))
		return errors.Join(err, r.Close())
	})
	return cols, rows, classify(ctx, err)
}

func readRows(r driver.Rows, n int) ([][]driver.Value, error) {
	var out [][]driver.Value
	for {
		row := make([]driver.Value, n)
		err := r.Next(row)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if len(out) == maxRows {
			return nil, failRows
		}
		out = append(out, row)
	}
}

// classify changes an error of a run into the failure of its limit. An error after the end of the time limit is the
// time failure. ctx is the context of the time limit.
func classify(ctx context.Context, err error) error {
	var f *failure
	var de *duckdb.Error
	switch {
	case err == nil || errors.As(err, &f):
		return err
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return failTime
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &de) && de.Type == duckdb.ErrorTypeOutOfMemory:
		return failMemory
	case errors.As(err, &de):
		return queryFailed(err, true)
	}
	return err
}
