import type { BreakdownGroup, CostKind, Coverage, FindingSummary, Measure, Money, Period, QueryRef } from '../../api/types.ts';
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
// A filter that leaves values out keeps its dimension, so Explore lists the values that are left.
export function exploreHref(state: OverviewState, filters: QueryFilter[]): string {
  const last = filters[filters.length - 1];
  const by =
    last?.exclude === true
      ? last.dimension
      : (nextDimension(
          last?.dimension ?? '',
          filters.map((filter) => filter.dimension),
        ) ?? 'sku');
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

// The dimensions above each dimension in the scope of a finding. A finding on a service also names its provider and billing account.
const SCOPE_CHAIN = ['provider', 'billing_account', 'service'];

function parentDimensions(dimension: string): string[] {
  const position = SCOPE_CHAIN.indexOf(dimension);
  return position < 0 ? [] : SCOPE_CHAIN.slice(0, position);
}

// The finding is on the filter's value. Its other filters are only on the parents of that dimension.
function explainsFilter(finding: FindingSummary, filter: QueryFilter): boolean {
  const filters = finding.scope.filters ?? [];
  const own = filters.filter((candidate) => candidate.dimension === filter.dimension);
  const match = own[0];
  if (own.length !== 1 || match === undefined) return false;
  const parents = parentDimensions(filter.dimension);
  if (!filters.every((candidate) => candidate === match || parents.includes(candidate.dimension))) return false;
  const values = match.values ?? [];
  return (
    (match.missing === true) === filter.missing &&
    values.length === filter.values.length &&
    values.every((value) => filter.values.includes(value))
  );
}

// The finding that explains a bridge contributor: its scope is that contributor, and its event, if any, is in one
// of the compared periods. A spike in the earlier period explains a decrease as well as a spike in the later one.
export function explainingFinding(findings: readonly FindingSummary[], filter: QueryFilter, periods: readonly Period[]): FindingSummary | undefined {
  return findings.find((finding) => {
    if (!explainsFilter(finding, filter)) return false;
    const start = finding.event_start;
    if (start === undefined) return true;
    const end = finding.event_end ?? start;
    return periods.some((period) => start <= period.to && end >= period.from);
  });
}
