import { decimalLiteral } from '../../format/decimal.ts';

const SHARE_DIGITS = 6;

function scaled(value: string, scale: number): bigint {
  const literal = decimalLiteral(value);
  const negative = literal.startsWith('-');
  const [whole = '0', fraction = ''] = (negative ? literal.slice(1) : literal).split('.');
  const magnitude = BigInt(whole + fraction.padEnd(scale, '0'));
  return negative ? -magnitude : magnitude;
}

function fractionLength(value: string): number {
  return value.split('.')[1]?.length ?? 0;
}

// A share is a ratio of two API amounts, not money, so the UI divides them exactly and rounds half up.
// Returns undefined when the total is zero.
export function shareOf(part: string, total: string): string | undefined {
  const scale = Math.max(fractionLength(part), fractionLength(total));
  const numerator = scaled(part, scale);
  const denominator = scaled(total, scale);
  if (denominator === 0n) return undefined;
  const negative = numerator < 0n !== denominator < 0n;
  const a = (numerator < 0n ? -numerator : numerator) * 10n ** BigInt(SHARE_DIGITS);
  const b = denominator < 0n ? -denominator : denominator;
  const quotient = (2n * a + b) / (2n * b);
  const digits = quotient.toString().padStart(SHARE_DIGITS + 1, '0');
  const ratio = `${digits.slice(0, -SHARE_DIGITS)}.${digits.slice(-SHARE_DIGITS)}`;
  return negative && quotient !== 0n ? `-${ratio}` : ratio;
}
