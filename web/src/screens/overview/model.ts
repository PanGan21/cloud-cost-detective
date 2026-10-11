import type { CostKind, Coverage, Measure, Money, Period, QueryRef } from '../../api/types.ts';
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
