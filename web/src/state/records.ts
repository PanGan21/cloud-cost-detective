import type { CostKind, Measure, Money, Period, QueryRef, Scope, TagValues } from '../api/types.ts';
import { isIsoDate } from '../format/dates.ts';
import { toScope, type QueryFilter } from './exploreQuery.ts';

// Everything the records drawer needs to list the cost records behind one amount. It lives in ?records=.
export interface RecordsTarget {
  amount: Money;
  costKind: CostKind;
  context: string[];
  scope: Scope;
  periods: Period[];
  measure: Measure;
  tagValues: TagValues;
  ref: QueryRef | null;
}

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

export function encodeRecordsTarget(target: RecordsTarget): string {
  return toBase64Url(JSON.stringify(target));
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isPeriod(value: unknown): value is Period {
  return (
    isRecord(value) &&
    typeof value.from === 'string' &&
    typeof value.to === 'string' &&
    isIsoDate(value.from) &&
    isIsoDate(value.to) &&
    value.from <= value.to
  );
}

function isTarget(value: unknown): value is RecordsTarget {
  if (!isRecord(value)) return false;
  const { amount, context, scope, periods } = value;
  return (
    isRecord(amount) &&
    typeof amount.amount === 'string' &&
    typeof amount.currency === 'string' &&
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

// A link can be edited by hand, so a value that does not decode gives undefined instead of an error.
export function decodeRecordsTarget(text: string): RecordsTarget | undefined {
  try {
    const value: unknown = JSON.parse(fromBase64Url(text));
    return isTarget(value) ? value : undefined;
  } catch {
    return undefined;
  }
}
