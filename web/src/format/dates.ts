import type { Period } from '../api/types.ts';

const ISO_DATE = /^(\d{4})-(\d{2})-(\d{2})$/;
const DAY_MS = 86_400_000;

export function isIsoDate(value: string): boolean {
  const match = ISO_DATE.exec(value);
  if (match === null) return false;
  return toIsoDate(parseIsoDate(value)) === value;
}

// Calendar dates use UTC midnight, so that no time zone moves them to another day.
export function parseIsoDate(value: string): Date {
  const match = ISO_DATE.exec(value);
  if (match === null) {
    throw new Error(`"${value}" is not a date. Use the form YYYY-MM-DD, for example "2026-09-30".`);
  }
  return new Date(Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3])));
}

function toIsoDate(date: Date): string {
  return date.toISOString().slice(0, 10);
}

export function addDays(iso: string, days: number): string {
  return toIsoDate(new Date(parseIsoDate(iso).getTime() + days * DAY_MS));
}

export function dayCount(period: Period): number {
  return Math.round((parseIsoDate(period.to).getTime() - parseIsoDate(period.from).getTime()) / DAY_MS) + 1;
}

function monthPeriod(year: number, monthIndex: number): Period {
  const first = new Date(Date.UTC(year, monthIndex, 1));
  const last = new Date(Date.UTC(year, monthIndex + 1, 0));
  return { from: toIsoDate(first), to: toIsoDate(last) };
}

export function monthOf(iso: string): Period {
  const date = parseIsoDate(iso);
  return monthPeriod(date.getUTCFullYear(), date.getUTCMonth());
}

export function shiftMonths(period: Period, months: number): Period {
  const date = parseIsoDate(period.from);
  return monthPeriod(date.getUTCFullYear(), date.getUTCMonth() + months);
}

export function isWholeMonth(period: Period): boolean {
  const month = monthOf(period.from);
  return month.from === period.from && month.to === period.to;
}

export function shiftYears(iso: string, years: number): string {
  const date = parseIsoDate(iso);
  const target = new Date(Date.UTC(date.getUTCFullYear() + years, date.getUTCMonth(), 1));
  const lastDay = new Date(Date.UTC(target.getUTCFullYear(), target.getUTCMonth() + 1, 0)).getUTCDate();
  target.setUTCDate(Math.min(date.getUTCDate(), lastDay));
  return toIsoDate(target);
}

// The months that have data, newest first.
export function monthsBetween(first: string, last: string): Period[] {
  const months: Period[] = [];
  let month = monthOf(last);
  const start = monthOf(first).from;
  while (month.from >= start) {
    months.push(month);
    month = shiftMonths(month, -1);
  }
  return months;
}
