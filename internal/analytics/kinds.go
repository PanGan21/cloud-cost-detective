package analytics

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// kindChanges are the accounts whose two periods differ in origin kind. The
// service names of the totals of a quick start and of line items can differ.
// Thus a result compares only the total of such an account (section 5.4.2,
// "Origin kind", rule 3).
type kindChanges []TotalsAccount

// kindChanges reads the origin kinds of each account in both periods. An
// account with both kinds in the two periods is a change. The rollup has the
// origin kind, so a scope with a tag key outside the rollup uses only its
// currencies and cost kinds.
func (e *Engine) kindChanges(ctx context.Context, src source, scope domain.Scope, pa, pb domain.Period) (kindChanges, error) {
	if src.records {
		scope = domain.Scope{CostKinds: scope.CostKinds, Currencies: scope.Currencies}
		var err error
		if src, err = e.source(ctx, domain.TagValuesAsCharged, domain.Scope{}); err != nil {
			return nil, err
		}
	}
	condA, argsA := periodCond("charge_date", pa)
	condB, argsB := periodCond("charge_date", pb)
	var sel where
	for _, c := range []struct {
		cond string
		args []any
	}{{condA, argsA}, {condB, argsB}} {
		sel.add("COALESCE(bool_or(origin_kind = '"+string(OriginTotals)+"') FILTER (WHERE "+c.cond+"), false)", c.args...)
	}
	var w where
	w.scope(src, scope)
	w.add("("+condA+" OR "+condB+")", append(append([]any{}, argsA...), argsB...)...)
	q := "SELECT provider, billing_account_id, " + strings.Join(sel.conds, ", ") +
		", bool_or(origin_kind = '" + string(OriginTotals) + "'), bool_or(origin_kind <> '" + string(OriginTotals) + "')" +
		" FROM " + src.from + w.sql() + " GROUP BY ALL ORDER BY ALL"
	rows, err := e.db.QueryContext(ctx, q, append(sel.args, w.args...)...)
	if err != nil {
		return nil, fmt.Errorf("read the origin kinds of the accounts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out kindChanges
	for rows.Next() {
		var a TotalsAccount
		var totals, lineItems bool
		if err := rows.Scan(&a.Provider, &a.BillingAccountID, &a.TotalsA, &a.TotalsB, &totals, &lineItems); err != nil {
			return nil, fmt.Errorf("read the origin kinds of the accounts: %w", err)
		}
		if totals && lineItems {
			out = append(out, a)
		}
	}
	return out, rows.Err()
}

// applies reports whether the rows of dimension d keep the accounts apart. The
// account totals of the two kinds are the same, so the cloud provider and the
// billing account need no change.
func (k kindChanges) applies(d domain.Dimension) bool {
	return len(k) > 0 && d != "" && d != domain.DimensionProvider && d != domain.DimensionBillingAccount
}

// cond selects the records of the accounts.
func (k kindChanges) cond() (string, []any) {
	parts := make([]string, len(k))
	args := make([]any, 0, 2*len(k))
	for i, a := range k {
		parts[i] = "(provider = ? AND billing_account_id = ?)"
		args = append(args, a.Provider, a.BillingAccountID)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// keyColumns returns the two key columns of dimension d: the value of the
// dimension, and the billing account of a record of a changed account. A record
// of a changed account has no value, so all its records make one row.
func (k kindChanges) keyColumns(src source, d domain.Dimension) (string, []any) {
	expr := "NULL"
	if d != "" {
		expr = src.expr(d)
	}
	if !k.applies(d) {
		return expr + ", NULL", nil
	}
	cond, args := k.cond()
	return "CASE WHEN " + cond + " THEN NULL ELSE " + expr + " END, CASE WHEN " + cond + " THEN billing_account_id END",
		append(append([]any{}, args...), args...)
}

// keyOfColumns is the key of the two key columns of keyColumns.
func keyOfColumns(value, account sql.NullString) dimKey {
	if account.Valid {
		return dimKey{value: account.String, account: true}
	}
	return keyOf(value)
}

// present keeps the changed accounts that have a key in the pairs, so that a
// result names only the accounts of its scope.
func (k kindChanges) present(all ...map[groupKey][]pair) []TotalsAccount {
	var out []TotalsAccount
	for _, a := range k {
		found := false
		for _, m := range all {
			for _, items := range m {
				for _, p := range items {
					found = found || p.key.account && p.key.value == a.BillingAccountID
				}
			}
		}
		if found {
			out = append(out, a)
		}
	}
	return out
}

// covers reports whether the value k of the cloud provider or the billing
// account has the records of a changed account.
func (k kindChanges) covers(d domain.Dimension, key DimensionKey) bool {
	for _, a := range k {
		switch {
		case key.Kind != KeyValue:
		case d == domain.DimensionProvider && a.Provider == key.Value, d == domain.DimensionBillingAccount && a.BillingAccountID == key.Value:
			return true
		}
	}
	return false
}
