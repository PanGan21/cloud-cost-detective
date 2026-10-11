import { describe, expect, test } from 'vitest';
import { shareOf } from './share.ts';

describe('shareOf', () => {
  test('divides two API amounts exactly and rounds half up', () => {
    expect(shareOf('108.90', '1000.00')).toBe('0.108900');
    expect(shareOf('1', '3')).toBe('0.333333');
    expect(shareOf('2', '3')).toBe('0.666667');
    expect(shareOf('1000', '1000.00')).toBe('1.000000');
  });

  test('keeps the sign of a credit', () => {
    expect(shareOf('-25', '100')).toBe('-0.250000');
    expect(shareOf('0', '-100')).toBe('0.000000');
  });

  test('has no share when the total is zero', () => {
    expect(shareOf('5', '0.00')).toBeUndefined();
  });
});
