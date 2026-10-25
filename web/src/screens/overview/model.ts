import type { AccountCoverage, BreakdownGroup, CostKind, Coverage, FindingSummary, Measure, Money, Period, QueryRef } from '../../api/types.ts';
import { addDays, dayCount } from '../../format/dates.ts';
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

// When the current month is not over, the bridge compares its settled days with the same days of the earlier month,
// so a month with 8 days of data never looks like a fall in every service. Otherwise it compares the whole months.
export function bridgePeriods(state: OverviewState): { a: Period; b: Period; sameDays: boolean } {
  const settled = state.coverage.reference_date;
  const { period, comparison } = state;
  if (settled === undefined || settled >= period.to || settled < period.from) return { a: comparison, b: period, sameDays: false };
  const days = dayCount({ from: period.from, to: settled });
  const end = addDays(comparison.from, days - 1);
  return { a: { from: comparison.from, to: end < comparison.to ? end : comparison.to }, b: { from: period.from, to: settled }, sameDays: true };
}

export interface AccountGap {
  account: string;
  // The days of the period with data of the account.
  days: number;
  total: number;
}

function accountDays(account: AccountCoverage, period: Period): number {
  const from = account.first_date > period.from ? account.first_date : period.from;
  const to = account.last_date < period.to ? account.last_date : period.to;
  if (from > to) return 0;
  return dayCount({ from, to }) - account.missing_days.filter((day) => day >= from && day <= to).length;
}

// The accounts of the currency that have data around the period but not on all of its days. Their cost can be
// on those days, so a value with no cost in the period is not "new" or "removed".
export function accountGaps(coverage: Coverage, currency: string, period: Period): AccountGap[] {
  const end = coverage.data_end_date;
  const to = end !== undefined && end < period.to ? end : period.to;
  if (to < period.from) return [];
  const total = dayCount({ from: period.from, to });
  return coverage.accounts
    .filter((account) => account.currencies.includes(currency) && account.last_date >= period.from)
    .map((account) => ({ account: account.billing_account_id, days: accountDays(account, { from: period.from, to }), total }))
    .filter((gap) => gap.days < gap.total);
}

// A decimal minus the sum of other decimals, exact. The rest of a bridge is its total minus its rows.
export function minusAll(total: string, parts: readonly string[]): string {
  return addRatios([total, ...parts.map((part) => (part.startsWith('-') ? part.slice(1) : `-${part}`))]);
}

// A period with data on all of its days and no provisional day. Its answer and its bridge have no notes about days.
export function isCompletePeriod(coverage: Coverage, period: Period): boolean {
  const { first_date: first, data_end_date: end, reference_date: reference } = coverage;
  if (first === undefined || end === undefined || first > period.from || end < period.to) return false;
  if (reference !== undefined && reference < period.to) return false;
  return !coverage.missing_days.some((day) => day >= period.from && day <= period.to);
}
