import type { BreakdownGroup, CompareGroup, ContributorsGroup, DimensionKey, TrendGroup, TrendPoint } from '../../api/types.ts';
import { sameKey } from '../../state/dimensions.ts';
import type { ExploreRow } from './ExploreTable.tsx';
import { absDecimal, compareDecimals } from '../../format/decimal.ts';
import { shareOf } from './share.ts';

// An "other" row holds the values below a top N, and each query ranks its own top N.
// So it never joins with a row of another query, which can hold a different set of values.
function findJoined<T extends { key?: DimensionKey }>(items: readonly T[] | undefined, key: DimensionKey): T | undefined {
  if (key.kind === 'other') return undefined;
  return items?.find((item) => sameKey(item.key, key));
}

export function tableRows(
  compareGroup: CompareGroup | undefined,
  breakdownGroup: BreakdownGroup | undefined,
  sparkGroup: TrendGroup | undefined,
  splitGroup: ContributorsGroup | undefined,
): ExploreRow[] {
  const spark = (key: DimensionKey) => findJoined(sparkGroup?.series, key)?.points;
  if (compareGroup !== undefined) {
    return compareGroup.rows.map((row) => ({
      key: row.key,
      amount: row.values.b,
      values: row.values,
      daily: row.data_day_averages,
      // The breakdown ranks its own top N by amount, so the share comes from the same comparison.
      share: shareOf(row.values.b.amount, compareGroup.total.b.amount),
      spark: spark(row.key),
      split: findJoined(splitGroup?.contributors, row.key)?.split,
    }));
  }
  return (breakdownGroup?.rows ?? []).map((row) => ({
    key: row.key,
    amount: row.amount,
    values: undefined,
    daily: undefined,
    share: row.share,
    spark: spark(row.key),
    split: undefined,
  }));
}

// When the periods have data on a different share of their days, the totals do not compare. The rows with a value
// then sort by the change of their daily average over the days with data. "Other" and the missing row stay last.
export function byDailyChange(rows: readonly ExploreRow[]): ExploreRow[] {
  const size = (row: ExploreRow) => absDecimal(row.daily?.change.amount ?? '0');
  const values = rows.filter((row) => row.key.kind === 'value').sort((a, b) => compareDecimals(size(b), size(a)));
  return [...values, ...rows.filter((row) => row.key.kind !== 'value')];
}

// The values of the first rows of the table, which the chart shows as its series, so the two agree.
export function chartValues(rows: readonly ExploreRow[], count: number): string[] {
  return rows.flatMap((row) => (row.key.kind === 'value' && row.key.value !== undefined ? [row.key.value] : [])).slice(0, count);
}

// The buckets that start on or before the data end date. Later buckets have no data yet.
export function untilDataEnd(points: readonly TrendPoint[], dataEnd: string | undefined): TrendPoint[] {
  return dataEnd === undefined ? [...points] : points.filter((point) => point.start <= dataEnd);
}
