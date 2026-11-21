package yamlrule

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/storage"
)

// tableFunctions are the only table functions that a query can use. Other table functions read files, show the
// settings, or change the state of DuckDB, for example read_csv, duckdb_settings, enable_logging, and query.
var tableFunctions = []string{"range", "generate_series", "unnest"}

// timeFunctions give the time of the run. DuckDB serializes current_date and localtimestamp with no parentheses as
// column references, so a column reference with such a name also fails.
var timeFunctions = []string{
	"now", "today", "current_date", "current_time", "current_timestamp", "get_current_time", "get_current_timestamp",
	"transaction_timestamp", "current_localtime", "current_localtimestamp", "localtime", "localtimestamp",
}

// otherFunctions are functions that DuckDB marks as consistent, but whose result depends on the computer.
var otherFunctions = []string{"current_setting", "getvariable"}

// policy holds the names that a query cannot use. The sandbox makes it from duckdb_functions() and duckdb_views().
type policy struct {
	// functions are the scalar, aggregate, and macro functions that a query cannot call.
	functions map[string]bool
	// views are the names of the system views, for example duckdb_tables and pg_settings.
	views map[string]bool
}

// policy returns the policy of the sandbox. It makes it at the first call.
func (s *sandbox) policy(ctx context.Context) (*policy, error) {
	if s.pol != nil {
		return s.pol, nil
	}
	p := &policy{functions: map[string]bool{}, views: map[string]bool{}}
	for _, n := range append(slices.Clone(timeFunctions), otherFunctions...) {
		p.functions[n] = true
	}
	macros := map[string][]string{}
	err := s.each(ctx, `SELECT DISTINCT lower(function_name), function_type, coalesce(stability, ''), coalesce(macro_definition, '')
		FROM duckdb_functions()`, func(v []string) {
		name, typ, stability, definition := v[0], v[1], v[2], v[3]
		switch {
		case (typ == "scalar" || typ == "aggregate") && stability != "CONSISTENT":
			p.functions[name] = true
		case typ == "macro":
			macros[name] = append(macros[name], tokens(definition)...)
		}
	})
	if err != nil {
		return nil, err
	}
	denyMacros(p.functions, macros)
	err = s.each(ctx, "SELECT DISTINCT lower(view_name), '', '', '' FROM duckdb_views() WHERE internal", func(v []string) { p.views[v[0]] = true })
	if err != nil {
		return nil, err
	}
	s.pol = p
	return p, nil
}

// denyMacros adds each macro that calls a denied function or runs a subquery. A macro can call another macro, so
// the loop runs until no macro is added.
func denyMacros(denied map[string]bool, macros map[string][]string) {
	for added := true; added; {
		added = false
		for name, words := range macros {
			if !denied[name] && slices.ContainsFunc(words, func(w string) bool { return denied[w] || w == "select" || w == "from" }) {
				denied[name], added = true, true
			}
		}
	}
}

var word = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

func tokens(sql string) []string {
	out := word.FindAllString(sql, -1)
	for i, w := range out {
		out[i] = strings.ToLower(w)
	}
	return out
}

// each calls fn with the four text columns of each row of the query.
func (s *sandbox) each(ctx context.Context, query string, fn func([]string)) error {
	rows, err := s.conn.QueryContext(ctx, query)
	if err != nil {
		return fmt.Errorf("read the function list of the rule sandbox: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		v := make([]string, 4)
		if err := rows.Scan(&v[0], &v[1], &v[2], &v[3]); err != nil {
			return fmt.Errorf("read the function list of the rule sandbox: %w", err)
		}
		fn(v)
	}
	return rows.Err()
}

// checker does the checks of section 5.11.4 on each node of the serialized query.
type checker struct {
	types  map[string]sqlType
	policy *policy
	// ctes are the names of the WITH tables of the query.
	ctes map[string]bool
}

// collectCTEs finds the names of the WITH tables. A WITH table cannot have the name of a system view: a reference
// outside the WITH clause would then read the view.
func (c *checker) collectCTEs(v any) error {
	switch v := v.(type) {
	case []any:
		for _, item := range v {
			if err := c.collectCTEs(item); err != nil {
				return err
			}
		}
	case map[string]any:
		if list, ok := path(v, "cte_map", "map").([]any); ok {
			for _, item := range list {
				name := strings.ToLower(fmt.Sprint(path(item, "key")))
				if c.policy.views[name] {
					return checkFailure("The query has a WITH table with the name "+name+", which is the name of a system view.", "Give the WITH table another name.")
				}
				c.ctes[name] = true
			}
		}
		for _, item := range v {
			if err := c.collectCTEs(item); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *checker) check(node map[string]any) error {
	if node["sample"] != nil {
		return checkFailure("The query uses a sample.", "Remove USING SAMPLE and TABLESAMPLE. A rule must give the same result in each run.")
	}
	switch node["type"] {
	case "TABLE_FUNCTION":
		if name := strings.ToLower(fmt.Sprint(path(node, "function", "function_name"))); !slices.Contains(tableFunctions, name) {
			return checkFailure("The query uses the table function "+name+"().", "Use only the rule tables and range(), generate_series(), or unnest().")
		}
	case "BASE_TABLE":
		name := strings.ToLower(fmt.Sprint(node["table_name"]))
		qualified := node["schema_name"] != "" || node["catalog_name"] != ""
		if !slices.Contains(storage.RuleTables, name) && (qualified || !c.ctes[name]) {
			return checkFailure("The query reads "+fmt.Sprint(node["table_name"])+", which is not a rule table.",
				"Use only the tables "+strings.Join(storage.RuleTables, ", ")+", and the tables of the WITH clause.")
		}
	case "SHOW_REF":
		return checkFailure("The query uses DESCRIBE, SHOW, or SUMMARIZE.", "Remove it. Use only the rule tables.")
	}
	switch node["class"] {
	case "FUNCTION", "WINDOW":
		if name := strings.ToLower(fmt.Sprint(node["function_name"])); c.policy.functions[name] {
			return deniedFunction(name + "()")
		}
	case "COLUMN_REF":
		if names, _ := node["column_names"].([]any); len(names) == 1 {
			if name := strings.ToLower(fmt.Sprint(names[0])); c.policy.functions[name] {
				return deniedFunction(name)
			}
		}
	case "PARAMETER":
		name := fmt.Sprint(node["identifier"])
		if _, ok := c.types[name]; !ok {
			return checkFailure("The query uses $"+name+", but the rule has no parameter with this name.",
				"Add the parameter to rule.params, or use $reference_date, $period_start, or $window_days.")
		}
	}
	return nil
}

func deniedFunction(name string) *failure {
	if slices.Contains(timeFunctions, strings.TrimSuffix(name, "()")) {
		return checkFailure("The query uses "+name+".", "Use $reference_date in its place.")
	}
	return checkFailure("The query uses "+name+".", "Remove it. A rule must give the same result in each run and cannot read the settings.")
}
