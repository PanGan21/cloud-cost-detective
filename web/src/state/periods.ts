import type { Period } from '../api/types.ts';
import { addDays, dayCount, isIsoDate, isWholeMonth, monthOf, shiftMonths, shiftYears } from '../format/dates.ts';

export const PERIOD_PRESETS = ['last-7-days', 'last-30-days', 'last-90-days', 'this-month', 'last-month'] as const;
type PeriodPreset = (typeof PERIOD_PRESETS)[number];

export const COMPARISONS = ['none', 'previous', 'last-year'] as const;
type Comparison = (typeof COMPARISONS)[number];

const MONTH_TOKEN = /^(\d{4})-(\d{2})$/;
const RANGE_SEPARATOR = '..';

export function isPeriodPreset(token: string): token is PeriodPreset {
  return (PERIOD_PRESETS as readonly string[]).includes(token);
}

export function isComparison(token: string): token is Comparison {
  return (COMPARISONS as readonly string[]).includes(token);
}

// The last month that the data covers completely, or the month of the reference date if none is complete.
export function lastFullMonth(referenceDate: string): Period {
  const month = monthOf(referenceDate);
  return month.to === referenceDate ? month : shiftMonths(month, -1);
}

// The newest month that has data on all of its days up to the reference date. If no month is complete,
// the month of the reference date, which is the newest month with data. The Overview opens on it.
export function defaultMonth(firstDate: string, referenceDate: string): Period {
  const full = lastFullMonth(referenceDate);
  return full.from >= firstDate ? full : monthOf(referenceDate);
}

// A period after the data end date has no data yet, so a link with one is not valid.
export function isFuturePeriod(period: Period, dataEndDate: string): boolean {
  return period.from > dataEndDate;
}

function lastDays(referenceDate: string, days: number): Period {
  return { from: addDays(referenceDate, 1 - days), to: referenceDate };
}

function presetPeriod(preset: PeriodPreset, referenceDate: string): Period {
  switch (preset) {
    case 'last-7-days':
      return lastDays(referenceDate, 7);
    case 'last-30-days':
      return lastDays(referenceDate, 30);
    case 'last-90-days':
      return lastDays(referenceDate, 90);
    case 'this-month':
      return monthOf(referenceDate);
    case 'last-month':
      return lastFullMonth(referenceDate);
  }
}

export function rangeToken(period: Period): string {
  return `${period.from}${RANGE_SEPARATOR}${period.to}`;
}

export function isRelativePreset(token: string): boolean {
  return token === 'last-7-days' || token === 'last-30-days' || token === 'last-90-days';
}

export function parseRange(token: string): Period | undefined {
  const [from, to, extra] = token.split(RANGE_SEPARATOR);
  if (from === undefined || to === undefined || extra !== undefined) return undefined;
  if (!isIsoDate(from) || !isIsoDate(to) || from > to) return undefined;
  return { from, to };
}

export function monthToken(period: Period): string {
  return period.from.slice(0, 7);
}

export function parseMonth(token: string): Period | undefined {
  const match = MONTH_TOKEN.exec(token);
  if (match === null) return undefined;
  const first = `${token}-01`;
  return isIsoDate(first) ? monthOf(first) : undefined;
}

// A period token is a preset, a month such as "2026-09", or a range such as "2026-09-01..2026-09-15".
export function isPeriodToken(token: string): boolean {
  return isPeriodPreset(token) || parseMonth(token) !== undefined || parseRange(token) !== undefined;
}

export function resolvePeriod(token: string, referenceDate: string): Period | undefined {
  if (isPeriodPreset(token)) return presetPeriod(token, referenceDate);
  return parseMonth(token) ?? parseRange(token);
}

export function periodToken(period: Period): string {
  return isWholeMonth(period) ? monthToken(period) : rangeToken(period);
}

export function previousPeriod(period: Period): Period {
  if (isWholeMonth(period)) return shiftMonths(period, -1);
  const length = dayCount(period);
  return { from: addDays(period.from, -length), to: addDays(period.from, -1) };
}

export function isComparisonToken(token: string): boolean {
  return isComparison(token) || parseRange(token) !== undefined;
}

// Returns null for "no comparison".
export function resolveComparison(token: string, period: Period): Period | null | undefined {
  switch (token) {
    case 'none':
      return null;
    case 'previous':
      return previousPeriod(period);
    case 'last-year':
      return { from: shiftYears(period.from, -1), to: shiftYears(period.to, -1) };
    default:
      return parseRange(token);
  }
}
