import { decimalLiteral, ratioToPercent } from './decimal.ts';

// The ISO 4217 currencies whose minor units are not 2. It matches internal/domain/iso4217.go.
// This code does not use Intl because CLDR differs from ISO 4217 for some currencies, for example IQD and RSD.
const MINOR_UNITS: Readonly<Record<string, number>> = {
  BHD: 3, BIF: 0, CLF: 4, CLP: 0, DJF: 0, GNF: 0, IQD: 3, ISK: 0, JOD: 3, JPY: 0, KMF: 0, KRW: 0, KWD: 3,
  LYD: 3, OMR: 3, PYG: 0, RWF: 0, TND: 3, UGX: 0, UYI: 0, UYW: 4, VND: 0, VUV: 0, XAF: 0, XOF: 0, XPF: 0,
};

function minorUnits(currency: string): number {
  return MINOR_UNITS[currency] ?? 2;
}

interface NumberOptions {
  fractionDigits: { min: number; max: number };
  signed: boolean;
}

// Formats a decimal string exactly, with round-half-even, and with the true minus sign.
export function formatDecimal(locale: string, value: string, options: NumberOptions): string {
  const format = new Intl.NumberFormat(locale, {
    minimumFractionDigits: options.fractionDigits.min,
    maximumFractionDigits: options.fractionDigits.max,
    roundingMode: 'halfEven',
    signDisplay: options.signed ? 'exceptZero' : 'negative',
  });
  return format
    .formatToParts(decimalLiteral(value))
    .map((part) => (part.type === 'minusSign' ? '−' : part.value))
    .join('');
}

export function formatMoneyNumber(locale: string, amount: string, currency: string, signed: boolean): string {
  const digits = minorUnits(currency);
  return formatDecimal(locale, amount, { fractionDigits: { min: digits, max: digits }, signed });
}

// The rule texts show a cost for each unit with 4 decimals, so the numbers next to them do too. A currency with more minor units keeps them.
const RATE_DIGITS = 4;

export function formatRateNumber(locale: string, rate: string, currency: string): string {
  const digits = Math.max(RATE_DIGITS, minorUnits(currency));
  return formatDecimal(locale, rate, { fractionDigits: { min: digits, max: digits }, signed: false });
}

export function formatPercentNumber(locale: string, ratio: string, signed: boolean): string {
  return formatDecimal(locale, ratioToPercent(ratio), { fractionDigits: { min: 1, max: 1 }, signed });
}

export function formatCount(locale: string, count: number): string {
  return new Intl.NumberFormat(locale, { maximumFractionDigits: 0 }).format(count);
}

export function supportedLocale(preference: string, fallback: string): string {
  try {
    return Intl.NumberFormat.supportedLocalesOf([preference]).length > 0 ? preference : fallback;
  } catch {
    return fallback;
  }
}

// A no-break space keeps a number and its unit on one line.
export function withUnit(number: string, unit: string): string {
  return unit === '' ? number : `${number}\u00a0${unit}`;
}
