import { describe, expect, test } from 'vitest';
import type { CompareValues } from '../../api/types.ts';
import { changeArrow } from './changeArrow.ts';

const usd = (amount: string) => ({ amount, currency: 'USD' });

function values(a: string, change: string, relative?: string): CompareValues {
  return {
    a: usd(a),
    b: usd('0'),
    daily_average_a: usd('0'),
    daily_average_b: usd('0'),
    change: usd(change),
    daily_average_change: usd('0'),
    ...(relative === undefined ? {} : { relative_change: relative }),
  };
}

describe('changeArrow', () => {
  test('marks changes larger than 10 %', () => {
    expect(changeArrow(values('702.10', '438.10', '0.624'))).toBe('▲');
    expect(changeArrow(values('220.40', '-30.00', '-0.136'))).toBe('▼');
    expect(changeArrow(values('598.30', '13.70', '0.0229'))).toBeUndefined();
  });

  test('marks a row that goes up from zero, which has no relative change', () => {
    expect(changeArrow(values('0.00', '151.20'))).toBe('▲');
    expect(changeArrow(values('0.00', '0.00'))).toBeUndefined();
  });
});
