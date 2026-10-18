import { describe, expect, test } from 'vitest';
import type { BreakdownGroup, CompareGroup, CompareValues, DimensionKey, TrendGroup, TrendPoint } from '../../api/types.ts';
import { byDailyChange, chartValues, tableRows } from './tableRows.ts';
import type { ExploreRow } from './ExploreTable.tsx';

const usd = (amount: string) => ({ amount, currency: 'USD' });
const value = (name: string): DimensionKey => ({ kind: 'value', value: name });
const other = (count: number): DimensionKey => ({ kind: 'other', other_count: count });

function values(b: string): CompareValues {
  return {
    a: usd('0'),
    b: usd(b),
    daily_average_a: usd('0'),
    daily_average_b: usd('0'),
    change: usd(b),
    daily_average_change: usd('0'),
  };
}

function points(amount: string): TrendPoint[] {
  return [{ start: '2026-09-01', end: '2026-09-30', day_count: 30, provisional: false, amount: usd(amount) }];
}

const breakdown: BreakdownGroup = {
  currency: 'USD',
  cost_kind: 'actual',
  total: usd('1000'),
  rows: [
    { key: value('Compute'), amount: usd('600'), share: '0.6' },
    { key: other(12), amount: usd('400'), share: '0.4' },
  ],
};

const spark: TrendGroup = {
  currency: 'USD',
  cost_kind: 'actual',
  series: [
    { key: value('Compute'), points: points('600') },
    { key: other(3), points: points('50') },
  ],
};

describe('tableRows', () => {
  test('never joins an "other" row of the comparison with the "other" row of another query', () => {
    const compare: CompareGroup = {
      currency: 'USD',
      cost_kind: 'actual',
      total: values('1000'),
      rows: [
        { key: value('Compute'), values: values('600') },
        { key: other(5), values: values('400') },
      ],
    };
    const rows = tableRows(compare, breakdown, spark, undefined);
    expect(rows.map((row) => row.spark?.[0]?.amount.amount)).toEqual(['600', undefined]);
  });

  test('gives each compared row a share of the compared total, also for values outside the top N of the breakdown', () => {
    const compare: CompareGroup = {
      currency: 'USD',
      cost_kind: 'actual',
      total: values('1000'),
      rows: [
        { key: value('Test Storage'), values: values('108.90') },
        { key: value('Compute'), values: values('600') },
        { key: other(5), values: values('291.10') },
      ],
    };
    const rows = tableRows(compare, breakdown, spark, undefined);
    expect(rows.map((row) => row.share)).toEqual(['0.108900', '0.600000', '0.291100']);
  });

  test('keeps the share of the "other" row of the breakdown, which comes from the same query', () => {
    const rows = tableRows(undefined, breakdown, spark, undefined);
    expect(rows.map((row) => [row.share, row.spark?.[0]?.amount.amount])).toEqual([
      ['0.6', '600'],
      ['0.4', undefined],
    ]);
  });

  test('with unequal coverage, sorts the value rows by the change each day with data, and keeps "other" and missing last', () => {
    const row = (key: DimensionKey, daily: string): ExploreRow => ({
      key,
      amount: usd('1'),
      values: values('1'),
      daily: {
        days_a: 28,
        days_b: 90,
        a: usd('0'),
        b: usd('0'),
        change: usd(daily),
      },
      share: undefined,
      spark: undefined,
      split: undefined,
    });
    const rows = [
      row(value('Gone'), '-1'),
      row(value('Mover'), '-9.5'),
      row(other(3), '-20'),
      row({ kind: 'missing' }, '30'),
      row(value('Up'), '4'),
    ];
    const sorted = byDailyChange(rows);
    expect(sorted.map((item) => item.key.value ?? item.key.kind)).toEqual(['Mover', 'Up', 'Gone', 'other', 'missing']);
    expect(chartValues(sorted, 2)).toEqual(['Mover', 'Up']);
  });
});
