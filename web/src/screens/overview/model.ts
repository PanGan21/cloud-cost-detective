import type { BreakdownGroup, CostKind, Coverage, Measure, Money, Period, QueryRef } from '../../api/types.ts';
import { absDecimal, addRatios, decimalSign } from '../../format/decimal.ts';
import { nextDimension } from '../../state/dimensions.ts';
import { DEFAULT_EXPLORE_QUERY, exploreSearch, type QueryFilter } from '../../state/exploreQuery.ts';
import { periodToken, rangeToken } from '../../state/periods.ts';
import { recordsScope, type RecordsTarget } from '../../state/records.ts';
import { href } from '../../state/url.ts';

export interface OverviewState {
  coverage: Coverage;
  period: Period;
  comparison: Period;
  measure: Measure;
  currency: string;
  names: { current: string; previous: string };
}

// The Overview shows actual cost. Another cost kind shows only when the currency has no actual cost.
export function pickGroup<G extends { currency: string; cost_kind: CostKind }>(groups: readonly G[], currency: string): G | undefined {
  return groups.find((group) => group.currency === currency && group.cost_kind === 'actual') ?? groups.find((group) => group.currency === currency);
}

export function recordsTarget(
  state: OverviewState,
  amount: Money,
  costKind: CostKind,
  context: string[],
  periods: Period[],
  filters: QueryFilter[],
  ref: QueryRef | null,
): RecordsTarget {
  return {
    amount,
    costKind,
    context,
    scope: recordsScope(filters, costKind, amount),
    periods,
    measure: state.measure,
    tagValues: 'as_charged',
    ref,
  };
}

// Explore with the filters, the period of the Overview, and the period before it as the comparison.
export function exploreHref(state: OverviewState, filters: QueryFilter[]): string {
  const by = nextDimension(filters[filters.length - 1]?.dimension ?? '', filters.map((filter) => filter.dimension)) ?? 'sku';
  return href(
    '/explore',
    exploreSearch({
      ...DEFAULT_EXPLORE_QUERY,
      measure: state.measure,
      by,
      period: periodToken(state.period),
      compare: rangeToken(state.comparison),
      filters,
    }),
  );
}

// The share of the period's cost with a value for the tag key: one minus the share of the "(no tag)" row.
export function taggedShare(rows: BreakdownGroup['rows']): string | undefined {
  const missing = rows.find((row) => row.key.kind === 'missing');
  if (missing === undefined) return rows.some((row) => row.share !== undefined) ? '1' : undefined;
  if (missing.share === undefined) return undefined;
  const negated = decimalSign(missing.share) < 0 ? absDecimal(missing.share) : `-${missing.share}`;
  return addRatios(['1', negated]);
}
