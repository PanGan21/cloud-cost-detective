import type { CostKind, Measure, MetricSamplesRequest, Money, Period, QueryRef, Scope, TagValues } from '../api/types.ts';
import { isIsoDate } from '../format/dates.ts';
import { toScope, type QueryFilter } from './exploreQuery.ts';

// Everything the records drawer needs to list the cost records behind one amount. It lives in ?records=.
export interface RecordsTarget {
  // Null when the value behind the records is not money, for example a resource name in an evidence item.
  amount: Money | null;
  // The total of each period of a target with two periods. The drawer shows them next to the periods. When the amount
  // is one of these totals and not a change, the heading shows the total of the selected period.
  periodAmounts?: Money[];
  // The heading when the value is not money, for example the label of an evidence item. Without it, the heading is "Cost records".
  title?: string;
  // The text instead of the count when the period has no records on purpose, for example the days before a new cost.
  emptyText?: string;
  costKind: CostKind;
  context: string[];
  scope: Scope;
  periods: Period[];
  measure: Measure;
  tagValues: TagValues;
  ref: QueryRef | null;
}

// The metric samples or the inventory records behind an evidence item. It lives in ?records= too, and `kind` tells it apart.
export type SamplesTarget = {
  title: string;
  context: string[];
} & ({ kind: 'metric_samples'; request: MetricSamplesRequest } | { kind: 'inventory_records'; resource: string });

// The records behind an amount are only the records in the currency of that amount.
export function recordsScope(filters: readonly QueryFilter[], costKind: CostKind, amount: Money): Scope {
  return { ...toScope(filters, [costKind]), currencies: [amount.currency] };
}

function toBase64Url(text: string): string {
  let binary = '';
  for (const byte of new TextEncoder().encode(text)) binary += String.fromCharCode(byte);
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function fromBase64Url(text: string): string {
  const binary = atob(text.replace(/-/g, '+').replace(/_/g, '/'));
  return new TextDecoder().decode(Uint8Array.from(binary, (char) => char.charCodeAt(0)));
}

export function encodeRecordsTarget(target: RecordsTarget | SamplesTarget): string {
  return toBase64Url(JSON.stringify(target));
}

export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export function isPeriod(value: unknown): value is Period {
  return (
    isRecord(value) &&
    typeof value.from === 'string' &&
    typeof value.to === 'string' &&
    isIsoDate(value.from) &&
    isIsoDate(value.to) &&
    value.from <= value.to
  );
}

function isMoney(value: unknown): boolean {
  return isRecord(value) && typeof value.amount === 'string' && typeof value.currency === 'string';
}

function isTarget(value: unknown): value is RecordsTarget {
  if (!isRecord(value)) return false;
  const { amount, context, scope, periods } = value;
  return (
    (amount === null || isMoney(amount)) &&
    (value.title === undefined || typeof value.title === 'string') &&
    (value.emptyText === undefined || typeof value.emptyText === 'string') &&
    (value.periodAmounts === undefined || (Array.isArray(value.periodAmounts) && value.periodAmounts.every(isMoney))) &&
    typeof value.costKind === 'string' &&
    Array.isArray(context) &&
    context.every((line) => typeof line === 'string') &&
    isRecord(scope) &&
    Array.isArray(periods) &&
    periods.length > 0 &&
    periods.every(isPeriod) &&
    typeof value.measure === 'string' &&
    typeof value.tagValues === 'string'
  );
}

// A user can edit a link by hand, so a value that does not decode gives undefined instead of an error.
function decodeTarget<T>(text: string, guard: (value: unknown) => value is T): T | undefined {
  try {
    const value: unknown = JSON.parse(fromBase64Url(text));
    return guard(value) ? value : undefined;
  } catch {
    return undefined;
  }
}

export function decodeRecordsTarget(text: string): RecordsTarget | undefined {
  return decodeTarget(text, isTarget);
}

function isSamplesTarget(value: unknown): value is SamplesTarget {
  if (!isRecord(value) || typeof value.title !== 'string' || !Array.isArray(value.context)) return false;
  if (!value.context.every((line) => typeof line === 'string')) return false;
  if (value.kind === 'inventory_records') return typeof value.resource === 'string';
  const request = value.request;
  return (
    value.kind === 'metric_samples' &&
    isRecord(request) &&
    typeof request.resource === 'string' &&
    typeof request.metric === 'string' &&
    isPeriod(request.period)
  );
}

export function decodeSamplesTarget(text: string): SamplesTarget | undefined {
  return decodeTarget(text, isSamplesTarget);
}
