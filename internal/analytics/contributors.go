package analytics

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/PanGan21/cloud-cost-detective/internal/domain"
)

// candidate is the change of one value of one dimension.
type candidate struct {
	dim   domain.Dimension
	order int
	pair
}

// Contributors returns the changes of the largest size between two periods,
// with the price and volume split (sections 5.3.2 and 5.3.5).
func (e *Engine) Contributors(ctx context.Context, req ContributorsRequest) (ContributorsResponse, error) {
	normalizeOptions(&req.QueryOptions)
	if req.Limit == 0 {
		req.Limit = defaultContributors
	}
	if err := validateScope(req.Scope); err != nil {
		return ContributorsResponse{}, err
	}
	if err := validateOptionalDimension(req.Dimension); err != nil {
		return ContributorsResponse{}, err
	}
	ref, err := domain.NewQueryRef(domain.QueryContributors, req)
	if err != nil {
		return ContributorsResponse{}, err
	}
	src, err := e.source(ctx, req.TagValues, req.Scope)
	if err != nil {
		return ContributorsResponse{}, err
	}
	tl, err := e.timeline(ctx)
	if err != nil {
		return ContributorsResponse{}, err
	}
	statusA, err := e.periodStatus(ctx, src, req.Scope, req.PeriodA, tl)
	if err != nil {
		return ContributorsResponse{}, err
	}
	statusB, err := e.periodStatus(ctx, src, req.Scope, req.PeriodB, tl)
	if err != nil {
		return ContributorsResponse{}, err
	}
	totals, err := e.pairs(ctx, src, req.Scope, req.PeriodA, req.PeriodB, req.Measure, "", nil)
	if err != nil {
		return ContributorsResponse{}, err
	}
	dims, err := e.candidateDimensions(ctx, req.Dimension)
	if err != nil {
		return ContributorsResponse{}, err
	}
	ks, err := e.kindChanges(ctx, src, req.Scope, req.PeriodA, req.PeriodB)
	if err != nil {
		return ContributorsResponse{}, err
	}
	candidates, present, err := e.candidates(ctx, req, dims, ks)
	if err != nil {
		return ContributorsResponse{}, err
	}
	groups := make([]ContributorsGroup, 0, len(totals))
	selected := map[domain.Dimension][]dimKey{}
	for _, g := range sortedGroups(totals) {
		total := sumPairs(totals[g])
		cg := contributorsGroup(g, total, candidates[g], req.Limit, req.Dimension != "")
		for _, c := range cg.Contributors {
			selected[c.Dimension] = append(selected[c.Dimension], keyOfDimensionKey(c.Key))
		}
		groups = append(groups, cg)
	}
	if err := e.addSplits(ctx, req, groups, selected, ks); err != nil {
		return ContributorsResponse{}, err
	}
	return ContributorsResponse{
		QueryRef: ref, Measure: req.Measure, Dimension: req.Dimension, PeriodA: statusA, PeriodB: statusB, Groups: groups,
		TotalsAccounts: present,
	}, nil
}

// candidateDimensions returns the requested dimension, or all fixed
// dimensions and the rollup tag keys.
func (e *Engine) candidateDimensions(ctx context.Context, d domain.Dimension) ([]domain.Dimension, error) {
	if d != "" {
		return []domain.Dimension{d}, nil
	}
	keys, err := e.rollupKeys(ctx)
	if err != nil {
		return nil, err
	}
	dims := domain.FixedDimensions()
	for _, k := range keys {
		dims = append(dims, domain.TagDimension(k))
	}
	return dims, nil
}

// candidates returns the changes of each dimension value for each group, and
// the changed accounts of the scope. Across all dimensions, a dimension with
// one value in a group only repeats the group total, so the function omits it.
// The total of a changed account is then a change of the billing account
// only, so the other dimensions omit it (section 5.4.2, "Origin kind", rule 3).
func (e *Engine) candidates(ctx context.Context, req ContributorsRequest, dims []domain.Dimension, ks kindChanges) (map[groupKey][]candidate, []TotalsAccount, error) {
	out := map[groupKey][]candidate{}
	var all []map[groupKey][]pair
	for order, d := range dims {
		src, err := e.source(ctx, req.TagValues, req.Scope, d)
		if err != nil {
			return nil, nil, err
		}
		pairs, err := e.pairs(ctx, src, req.Scope, req.PeriodA, req.PeriodB, req.Measure, d, ks)
		if err != nil {
			return nil, nil, err
		}
		all = append(all, pairs)
		for g, items := range pairs {
			if req.Dimension == "" {
				items = slices.DeleteFunc(slices.Clone(items), func(p pair) bool { return p.key.account })
			}
			if req.Dimension == "" && len(items) < 2 {
				continue
			}
			for _, p := range items {
				out[g] = append(out[g], candidate{dim: d, order: order, pair: p})
			}
		}
	}
	return out, ks.present(all...), nil
}

func contributorsGroup(g groupKey, total pair, all []candidate, limit int, withDimension bool) ContributorsGroup {
	change := total.change()
	cg := ContributorsGroup{
		CostGroup: g.costGroup(), TotalA: g.money(total.a), TotalB: g.money(total.b), Change: g.money(change),
		Contributors: []Contributor{},
	}
	slices.SortFunc(all, func(x, y candidate) int {
		cx, cy := absolute(x.change()), absolute(y.change())
		if c := cy.Cmp(&cx.Decimal); c != 0 {
			return c
		}
		if c := cmp.Compare(x.order, y.order); c != 0 {
			return c
		}
		if x.key.missing != y.key.missing {
			return cmp.Compare(boolInt(x.key.missing), boolInt(y.key.missing))
		}
		return cmp.Compare(x.key.value, y.key.value)
	})
	n := 0
	for n < len(all) && n < limit && !isZero(all[n].change()) {
		n++
	}
	for _, c := range all[:n] {
		cg.Contributors = append(cg.Contributors, contributor(g, c, change))
	}
	if withDimension {
		rest := ContributorRest{Count: len(all) - n, Change: g.money(zero())}
		for _, c := range all[n:] {
			rest.Change = g.money(add(rest.Change.Amount, c.change()))
		}
		cg.Rest = &rest
	}
	return cg
}

func contributor(g groupKey, c candidate, groupChange domain.Decimal) Contributor {
	status := ContributorChanged
	switch {
	case !c.inA:
		status = ContributorNew
	case !c.inB:
		status = ContributorRemoved
	}
	out := Contributor{
		Dimension: c.dim, Key: c.key.dimensionKey(), Status: status,
		A: g.money(c.a), B: g.money(c.b), Change: g.money(c.change()),
	}
	if !groupChange.IsZero() {
		s := quotient(c.change(), groupChange)
		out.ShareOfChange = &s
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func keyOfDimensionKey(k DimensionKey) dimKey {
	return dimKey{value: k.Value, missing: k.Kind == KeyMissing, account: k.Kind == KeyAccount}
}

// skuStat is the cost and the quantity of one SKU of one contributor in both
// periods. The rows of a SKU with a consumed quantity and the rows without one
// are separate stats. Thus credits with no quantity do not hide the split of
// the usage.
type skuStat struct {
	costA, costB           domain.Decimal
	qtyA, qtyB             domain.Decimal
	rowsA, rowsB           int64
	qtyRowsA, qtyRowsB     int64
	unitCountA, unitCountB int64
	unitA, unitB           string
	// sku is the SKU of the stat. A SKU is new or removed only when none of its rows is in a period.
	sku dimKey
	// noQuantity is true for the rows with no consumed quantity.
	noQuantity bool
	// credits is true when all rows with no quantity are credits or refunds.
	credits bool
}

// addSplits calculates the price and volume split of each contributor at SKU
// level. A change that has a changed account has no split, because the SKUs
// of the totals of a quick start and of line items differ.
func (e *Engine) addSplits(ctx context.Context, req ContributorsRequest, groups []ContributorsGroup, selected map[domain.Dimension][]dimKey, ks kindChanges) error {
	for d, keys := range selected {
		keys = slices.DeleteFunc(keys, func(k dimKey) bool { return k.account })
		var stats map[groupKey]map[dimKey][]skuStat
		if len(keys) > 0 {
			var err error
			if stats, err = e.skuStats(ctx, req, d, keys, ks); err != nil {
				return err
			}
		}
		for gi := range groups {
			g := groupKey{groups[gi].Currency, groups[gi].CostKind}
			for ci := range groups[gi].Contributors {
				c := &groups[gi].Contributors[ci]
				switch {
				case c.Dimension != d:
				case c.Key.Kind == KeyAccount || ks.covers(d, c.Key):
					c.Split = PriceVolumeSplit{Available: false, Reason: SplitTotals}
				default:
					c.Split = split(g, stats[g][keyOfDimensionKey(c.Key)])
				}
			}
		}
	}
	return nil
}

// skuStats reads the cost records, because the rollup sums quantities and
// cannot tell when a record has no quantity.
func (e *Engine) skuStats(ctx context.Context, req ContributorsRequest, d domain.Dimension, keys []dimKey, ks kindChanges) (map[groupKey]map[dimKey][]skuStat, error) {
	// The parts end at the data end date, as the change does, so the sum of the parts of the split is equal to it.
	src, err := e.untilEnd(ctx, partsSource(req.TagValues))
	if err != nil {
		return nil, err
	}
	expr := src.expr(d)
	condA, argsA := periodCond("charge_date", req.PeriodA)
	condB, argsB := periodCond("charge_date", req.PeriodB)
	var sel where
	sel.add(sumSQL(req.Measure, condA), argsA...)
	sel.add(sumSQL(req.Measure, condB), argsB...)
	for _, c := range []struct {
		cond string
		args []any
	}{{condA, argsA}, {condB, argsB}} {
		sel.add("CAST(COALESCE(SUM(consumed_quantity) FILTER (WHERE "+c.cond+"), 0) AS VARCHAR)", c.args...)
	}
	for _, f := range []string{"count(*)", "count(consumed_quantity)", "count(DISTINCT COALESCE(consumed_unit, ''))"} {
		sel.add(f+" FILTER (WHERE "+condA+")", argsA...)
		sel.add(f+" FILTER (WHERE "+condB+")", argsB...)
	}
	sel.add("COALESCE(min(COALESCE(consumed_unit, '')) FILTER (WHERE "+condA+"), '')", argsA...)
	sel.add("COALESCE(min(COALESCE(consumed_unit, '')) FILTER (WHERE "+condB+"), '')", argsB...)

	var w where
	w.scope(src, req.Scope)
	w.add("("+condA+" OR "+condB+")", append(append([]any{}, argsA...), argsB...)...)
	keyCond, keyArgs := keyFilter(expr, keys)
	w.add(keyCond, keyArgs...)
	if ks.applies(d) {
		cond, args := ks.cond()
		w.add("NOT "+cond, args...)
	}
	q := "SELECT currency, cost_kind, " + expr + ", sku_id, consumed_quantity IS NULL, " + strings.Join(sel.conds, ", ") +
		", COALESCE(bool_and(charge_category IN ('credit', 'refund')), false)" +
		" FROM " + src.from + w.sql() + " GROUP BY currency, cost_kind, " + expr + ", sku_id, consumed_quantity IS NULL"
	rows, err := e.db.QueryContext(ctx, q, append(sel.args, w.args...)...)
	if err != nil {
		return nil, fmt.Errorf("split changes into price and volume: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[groupKey]map[dimKey][]skuStat{}
	for rows.Next() {
		var currency, kind string
		var key, sku sql.NullString
		var costA, costB, qtyA, qtyB string
		var s skuStat
		if err := rows.Scan(&currency, &kind, &key, &sku, &s.noQuantity, &costA, &costB, &qtyA, &qtyB,
			&s.rowsA, &s.rowsB, &s.qtyRowsA, &s.qtyRowsB, &s.unitCountA, &s.unitCountB, &s.unitA, &s.unitB, &s.credits); err != nil {
			return nil, fmt.Errorf("split changes into price and volume: %w", err)
		}
		for _, v := range []struct {
			text string
			dst  *domain.Decimal
		}{{costA, &s.costA}, {costB, &s.costB}, {qtyA, &s.qtyA}, {qtyB, &s.qtyB}} {
			if *v.dst, err = parseDecimal(v.text); err != nil {
				return nil, err
			}
		}
		g := groupKey{domain.Currency(currency), domain.CostKind(kind)}
		if out[g] == nil {
			out[g] = map[dimKey][]skuStat{}
		}
		s.sku = keyOf(sku)
		k := keyOf(key)
		out[g][k] = append(out[g][k], s)
	}
	return out, rows.Err()
}

func keyFilter(expr string, keys []dimKey) (string, []any) {
	var parts []string
	var args []any
	for _, k := range keys {
		if k.missing {
			parts = append(parts, expr+" IS NULL")
			continue
		}
		parts = append(parts, expr+" = ?")
		args = append(args, k.value)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

// split separates the change of a contributor into volume, price, new or
// removed SKUs, and the rows with no consumed quantity (section 5.3.5). A SKU
// with no row in one period is new or removed, also with no quantity. The
// function rounds the volume effect once, and the price effect is the rest of
// the change of the SKU. Thus the sum of the parts is exactly equal to the
// change. The split is not available when no row has a quantity, or when a
// unit differs.
func split(g groupKey, skus []skuStat) PriceVolumeSplit {
	volume, price, newOrRemoved, withoutQuantity := zero(), zero(), zero(), zero()
	var reason SplitUnavailableReason
	// splittable is false when every row is without quantity, so no part is usage or price.
	splittable := false
	credits := true
	hasWithout := false
	addWithout := func(s skuStat) {
		withoutQuantity = add(withoutQuantity, sub(s.costB, s.costA))
		hasWithout = true
		credits = credits && s.noQuantity && s.credits
	}
	inA, inB := map[dimKey]bool{}, map[dimKey]bool{}
	for _, s := range skus {
		inA[s.sku] = inA[s.sku] || s.rowsA > 0
		inB[s.sku] = inB[s.sku] || s.rowsB > 0
	}
	for _, s := range skus {
		switch {
		case !inA[s.sku] || !inB[s.sku]:
			newOrRemoved = add(newOrRemoved, sub(s.costB, s.costA))
			splittable = true
		case s.noQuantity:
			addWithout(s)
		case s.rowsA == 0 || s.rowsB == 0:
			// The SKU is in both periods, but it has a quantity in one period only.
			addWithout(s)
			splittable = true
		case s.unitCountA > 1 || s.unitCountB > 1 || s.unitA != s.unitB:
			reason = SplitUnitMismatch
		case s.qtyA.IsZero():
			// With no usage before, the rate is not known: new usage is volume, and a cost with no usage at all is price.
			splittable = true
			if s.qtyB.IsZero() {
				price = add(price, sub(s.costB, s.costA))
			} else {
				volume = add(volume, sub(s.costB, s.costA))
			}
		default:
			splittable = true
			v := quotient(mul(sub(s.qtyB, s.qtyA), s.costA), s.qtyA)
			volume = add(volume, v)
			price = add(price, sub(sub(s.costB, s.costA), v))
		}
	}
	if reason != "" {
		return PriceVolumeSplit{Available: false, Reason: reason}
	}
	if !splittable {
		if credits && hasWithout {
			return PriceVolumeSplit{Available: false, Reason: SplitCredits}
		}
		return PriceVolumeSplit{Available: false, Reason: SplitNoQuantity}
	}
	vm, pm, nm := g.money(volume), g.money(price), g.money(newOrRemoved)
	out := PriceVolumeSplit{Available: true, Volume: &vm, Price: &pm, NewOrRemoved: &nm}
	if hasWithout {
		wm := g.money(withoutQuantity)
		out.WithoutQuantity = &wm
		out.WithoutQuantityReason = SplitNoQuantity
		if credits {
			out.WithoutQuantityReason = SplitCredits
		}
	}
	return out
}
