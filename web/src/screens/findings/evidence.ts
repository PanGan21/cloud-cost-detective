import type { EvidenceItem, MetricDailyRequest, Money, Period, QueryRef, Scope, TrendRequest } from '../../api/types.ts';
import { dayCount } from '../../format/dates.ts';
import { MEASURES } from '../../state/exploreQuery.ts';
import { isPeriod, isRecord, type RecordsTarget, type SamplesTarget } from '../../state/records.ts';

// The periods of a query: its one period, or the later and the earlier period of a comparison.
function queryPeriods(ref: QueryRef): Period[] {
  const params = ref.params;
  if (!isRecord(params)) return [];
  if (isPeriod(params.period)) return [params.period];
  if (isPeriod(params.period_b) && isPeriod(params.period_a)) return [params.period_b, params.period_a];
  return [];
}

function samePeriod(a: Period, b: Period): boolean {
  return a.from === b.from && a.to === b.to;
}

// The records behind an evidence item, from the query that made it. A query with no period has no records to list.
export function queryTarget(ref: QueryRef, amount: Money | null, context: string[], title?: string): RecordsTarget | undefined {
  const params = ref.params;
  const periods = queryPeriods(ref);
  if (!isRecord(params) || periods.length === 0) return undefined;
  const scope = (isRecord(params.scope) ? params.scope : {}) as Scope;
  const kinds = scope.cost_kinds ?? [];
  const currencies = scope.currencies ?? [];
  return {
    amount,
    ...(title === undefined ? {} : { title }),
    costKind: kinds.length === 1 && kinds[0] !== undefined ? kinds[0] : 'actual',
    context,
    // The records behind an amount are only the records in its currency.
    scope: amount === null || currencies.length > 0 ? scope : { ...scope, currencies: [amount.currency] },
    periods,
    measure: MEASURES.find((measure) => measure === params.measure) ?? 'effective',
    tagValues: params.tag_values === 'latest' ? 'latest' : 'as_charged',
    ref,
  };
}

// The records behind an evidence item. Only a value that equals the sum of its records shows as the heading of the drawer.
// A calculated value, such as a count or an average, gives the heading to the label and `usedForValue` to the context.
export function evidenceTarget(item: EvidenceItem, findingTitle: string, usedForValue: string): RecordsTarget | undefined {
  if (item.query_ref === undefined) return undefined;
  const money = item.value_is_total === true ? item.value.money : undefined;
  if (money === undefined) return queryTarget(item.query_ref, null, [findingTitle, usedForValue], item.label);
  const target = queryTarget(item.query_ref, money, [findingTitle, item.label]);
  const previous = item.previous?.money;
  // With two periods, the sum of the later period equals the value, and the sum of the earlier period equals the previous value.
  if (target === undefined || target.periods.length < 2 || previous === undefined) return target;
  return { ...target, periodAmounts: [money, previous] };
}

const SAMPLE_LIMIT = 100;

// The metric samples or the inventory records behind an evidence item from metrics or inventory (section 13.5.6).
// The Ask panel uses it too, for the evidence of the AI assistant.
export function samplesTarget(item: Pick<EvidenceItem, 'label' | 'query_ref'>, context: string): SamplesTarget | undefined {
  const ref = item.query_ref;
  if (ref === undefined || !isRecord(ref.params) || typeof ref.params.resource !== 'string') return undefined;
  const base = { title: item.label, context: [context] };
  if (ref.function === 'inventory_records') return { ...base, kind: 'inventory_records', resource: ref.params.resource };
  const { resource, metric, period, limit } = ref.params;
  if (ref.function !== 'metric_samples' || typeof metric !== 'string' || !isPeriod(period)) return undefined;
  return { ...base, kind: 'metric_samples', request: { resource, metric, period, limit: typeof limit === 'number' ? limit : SAMPLE_LIMIT } };
}

// The days of an evidence item whose records are empty on purpose, such as the days before a new cost.
// The drawer then says why instead of "0 cost records".
export function noCostDays(item: EvidenceItem): number | undefined {
  // "These days" names one period. A comparison has two, and its drawer can show records of either.
  const periods = item.query_ref === undefined ? [] : queryPeriods(item.query_ref);
  const period = periods.length === 1 ? periods[0] : undefined;
  return item.no_records_expected === true && period !== undefined ? dayCount(period) : undefined;
}

function contains(outer: Period, inner: Period): boolean {
  return outer.from <= inner.from && outer.to >= inner.to;
}

export interface ChartMark {
  period: Period;
  label: string;
}

// The mark of the chart when no evidence item covers the period of the finding.
const PLAIN_MARK = 'E';

// The evidence item that covers the most of the finding inside the chart gives the mark, for example the counted weeks
// of a growth. An item that covers the whole chart marks nothing. Without such an item, the period of the finding gets "E".
export function chartMark(evidence: readonly { id: string; query_ref?: QueryRef }[], finding: Period, chart: Period): ChartMark {
  let best: ChartMark | undefined;
  for (const item of evidence) {
    const period = item.query_ref === undefined ? undefined : queryPeriods(item.query_ref)[0];
    if (period === undefined || !contains(period, finding) || !contains(chart, period) || samePeriod(period, chart)) continue;
    if (best === undefined || dayCount(period) > dayCount(best.period)) best = { period, label: item.id };
  }
  return best ?? { period: finding, label: PLAIN_MARK };
}

export function trendRequestOf(ref: QueryRef | undefined): TrendRequest | undefined {
  if (ref?.function !== 'trend' || !isRecord(ref.params) || !isPeriod(ref.params.period)) return undefined;
  return ref.params as TrendRequest;
}

// The request of the metric chart of an optimization finding (section 13.5.6).
export function metricDailyRequestOf(ref: QueryRef | undefined): MetricDailyRequest | undefined {
  if (ref?.function !== 'metric_daily' || !isRecord(ref.params)) return undefined;
  const { resource, metric, period, idle_below: idleBelow } = ref.params;
  if (typeof resource !== 'string' || typeof metric !== 'string' || !isPeriod(period)) return undefined;
  return { resource, metric, period, ...(typeof idleBelow === 'string' ? { idle_below: idleBelow } : {}) };
}
