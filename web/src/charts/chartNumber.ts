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

// Fills for the series of a stacked chart: the ink color at steps of opacity, largest series darkest.
const SERIES_OPACITY = [1, 0.78, 0.6, 0.46, 0.34, 0.24, 0.16] as const;

export function seriesOpacity(index: number): number {
  return SERIES_OPACITY[Math.min(index, SERIES_OPACITY.length - 1)] ?? 1;
}
