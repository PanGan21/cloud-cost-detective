import { decimalLiteral, plainDecimal, ratioToPercent } from './decimal.ts';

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

// A number in a text of the server, which writes numbers in English: a number with decimals, or a whole number with groups
// of three digits. It does not start or end inside a word, an ID, a date, or a time, for example "i-0abc1.5" or "10:30".
const SERVER_NUMBER = /(?<![\w.,/:])(?<!\w-)(\d{1,3}(?:,\d{3})+(?:\.\d+)?|\d+\.\d+)(?!\w|[.,]\d|-\w)/g;
// Intl.NumberFormat accepts at most this many decimals. A number with more stays as the server wrote it.
const MAX_DECIMALS = 20;

// A text of the server, such as a finding title or a savings formula, with its numbers in the number format of the user.
// Each number keeps its decimals, for example "1.29 USD" is "1,29 USD" in de-DE. A whole number such as a year stays as it is.
export function localNumbers(locale: string, text: string): string {
  return text.replace(SERVER_NUMBER, (match, number: string) => {
    const point = number.indexOf('.');
    const decimals = point === -1 ? 0 : number.length - point - 1;
    if (decimals > MAX_DECIMALS) return match;
    return formatDecimal(locale, number.replaceAll(',', ''), { fractionDigits: { min: decimals, max: decimals }, signed: false });
  });
}

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
const BYTE_STEP = 1000;

// A size in bytes with decimal units, the same as the savings formulas, for example "5.1 TB". 1 KB is 1,000 bytes (section 5.1.9).
export function formatBytes(locale: string, value: string): string {
  let size = Number(decimalLiteral(value));
  let unit = 0;
  while (Math.abs(size) >= BYTE_STEP && unit < BYTE_UNITS.length - 1) {
    size /= BYTE_STEP;
    unit += 1;
  }
  const digits = unit === 0 ? 0 : 1;
  const number = new Intl.NumberFormat(locale, { minimumFractionDigits: digits, maximumFractionDigits: digits }).format(size);
  return withUnit(number, BYTE_UNITS[unit] ?? 'B');
}

// Kubernetes shows memory in GiB, so the memory metrics of Kubernetes do too, the same as the evidence (section 10.3).
const GIB_METRICS = new Set(['k8s_memory_request_bytes', 'k8s_memory_usage_bytes']);
const GIB = 2 ** 30;

export function isGibMetric(metric: string | undefined): boolean {
  return metric !== undefined && GIB_METRICS.has(metric);
}

// A size in bytes in GiB with at most 1 decimal, for example "10 GiB" or "3.5 GiB".
export function formatGib(locale: string, value: string): string {
  const number = new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }).format(Number(decimalLiteral(value)) / GIB);
  return withUnit(number, 'GiB');
}

// A no-break space keeps a number and its unit on one line.
export function withUnit(number: string, unit: string): string {
  return unit === '' ? number : `${number}\u00a0${unit}`;
}

// The decimal and the group separators of a number format, for example "," and "." in de-DE.
export function numberSeparators(locale: string): { decimal: string; group: string } {
  const parts = new Intl.NumberFormat(locale).formatToParts(1234.5);
  return {
    decimal: parts.find((part) => part.type === 'decimal')?.value ?? '.',
    group: parts.find((part) => part.type === 'group')?.value ?? ',',
  };
}

// A number that the user typed: the decimal for the API, or why the text is not a number.
// "grouped" is a number with group separators, "separator" is a number with the decimal separator of another number format.
export type NumberRead = { value: string; problem?: undefined } | { value?: undefined; problem: 'grouped' | 'separator' | 'invalid' };

function escaped(text: string): string {
  return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

// Reads a number in the number format of the user: "12,5" in de-DE is 12.5. The field accepts the decimal separator of
// the number format only. It refuses group separators, because "1.000" is 1000 in de-DE but 1 in en-US (section 13.3.2).
export function readNumber(locale: string, text: string): NumberRead {
  const { decimal, group } = numberSeparators(locale);
  const typed = text.trim().replace(/^−/, '-');
  if (new RegExp(`^-?\\d+(${escaped(decimal)}\\d+)?$`).test(typed)) return { value: typed.replace(decimal, '.') };
  if (new RegExp(`^-?\\d{1,3}(${escaped(group)}\\d{3})+(${escaped(decimal)}\\d+)?$`).test(typed)) return { problem: 'grouped' };
  if (/^-?\d*[.,]\d+$/.test(typed)) return { problem: 'separator' };
  return { problem: 'invalid' };
}

// A decimal from the API as the text of a field, in the number format of the user: "12.50" is "12,5" in de-DE.
export function inputNumber(locale: string, value: string): string {
  return plainDecimal(value).replace('.', numberSeparators(locale).decimal);
}
