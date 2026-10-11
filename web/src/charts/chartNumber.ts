import { decimalLiteral } from '../format/decimal.ts';

// The only conversion of an amount to a floating-point number. Charts use it to place marks.
// Labels and tables always show the decimal string from the API.
export function chartNumber(decimal: string): number {
  return Number(decimalLiteral(decimal));
}

export interface Domain {
  min: number;
  max: number;
}

export function domainOf(values: readonly number[]): Domain {
  const min = Math.min(0, ...values);
  const max = Math.max(0, ...values);
  return min === max ? { min, max: min + 1 } : { min, max };
}

// The position of a value inside the domain, from 0 to 100 percent.
export function percentOf(value: number, domain: Domain): number {
  return ((value - domain.min) / (domain.max - domain.min)) * 100;
}

const SERIES_SLOTS = 6;

// The fill of a series. A single series stays quiet. Several series take the validated categorical slots
// in order, and the "Other" series is always neutral.
export function seriesFill(index: number, id: string, count: number): string {
  if (count <= 1) return 'var(--bar-quiet)';
  if (id.startsWith('other:') || index >= SERIES_SLOTS) return 'var(--series-other)';
  return `var(--series-${String(index + 1)})`;
}
