const DECIMAL_PATTERN = /^-?[0-9]+(\.[0-9]+)?$/;
const ZERO_PATTERN = /^-?0+(\.0+)?$/;

// Intl.NumberFormat formats a string of this form as an exact decimal.
type DecimalLiteral = `${number}`;

export type Sign = -1 | 0 | 1;

export function decimalLiteral(value: string): DecimalLiteral {
  if (!DECIMAL_PATTERN.test(value)) {
    throw new Error(
      `"${value}" is not a decimal from the API. Expected digits with an optional decimal point, for example "12.50".`,
    );
  }
  return value as DecimalLiteral;
}

export function decimalSign(value: string): Sign {
  const literal = decimalLiteral(value);
  if (ZERO_PATTERN.test(literal)) return 0;
  return literal.startsWith('-') ? -1 : 1;
}

export function absDecimal(value: string): DecimalLiteral {
  const literal = decimalLiteral(value);
  return (literal.startsWith('-') ? literal.slice(1) : literal) as DecimalLiteral;
}

function splitDecimal(value: string): { negative: boolean; whole: string; fraction: string } {
  const literal = decimalLiteral(value);
  const negative = literal.startsWith('-');
  const [whole = '0', fraction = ''] = (negative ? literal.slice(1) : literal).split('.');
  return { negative, whole, fraction };
}

// Moves the decimal point two places, so that a ratio becomes a percent with no rounding.
export function ratioToPercent(ratio: string): DecimalLiteral {
  const { negative, whole, fraction } = splitDecimal(ratio);
  const digits = (whole + fraction.slice(0, 2).padEnd(2, '0')).replace(/^0+(?=\d)/, '');
  const rest = fraction.slice(2);
  return `${negative ? '-' : ''}${digits}${rest === '' ? '' : `.${rest}`}` as DecimalLiteral;
}

function scaled(value: string, scale: number): bigint {
  const { negative, whole, fraction } = splitDecimal(value);
  const magnitude = BigInt(whole + fraction.padEnd(scale, '0'));
  return negative ? -magnitude : magnitude;
}

function fractionLength(value: string): number {
  return value.split('.')[1]?.length ?? 0;
}

export function compareDecimals(a: string, b: string): Sign {
  const scale = Math.max(fractionLength(a), fractionLength(b));
  const difference = scaled(a, scale) - scaled(b, scale);
  if (difference === 0n) return 0;
  return difference < 0n ? -1 : 1;
}

// Shares of a change are ratios, not money, so the UI can add them to say how much a few changes explain.
export function addRatios(ratios: readonly string[]): DecimalLiteral {
  const scale = Math.max(0, ...ratios.map(fractionLength));
  const total = ratios.reduce((sum, ratio) => sum + scaled(ratio, scale), 0n);
  const negative = total < 0n;
  const digits = (negative ? -total : total).toString().padStart(scale + 1, '0');
  const whole = digits.slice(0, digits.length - scale);
  const fraction = digits.slice(digits.length - scale);
  return `${negative ? '-' : ''}${whole}${scale > 0 ? `.${fraction}` : ''}` as DecimalLiteral;
}

// The shortest text of a decimal from the API, for an input field: "20.0000000000" becomes "20".
export function plainDecimal(value: string): string {
  const literal = decimalLiteral(value);
  if (!literal.includes('.')) return literal;
  const trimmed = literal.replace(/0+$/, '').replace(/\.$/, '');
  return trimmed === '-0' ? '0' : trimmed;
}

export function isDecimal(value: string): boolean {
  return DECIMAL_PATTERN.test(value);
}
