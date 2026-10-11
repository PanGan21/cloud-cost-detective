import type { BreakdownGroup, CompareGroup, ContributorsGroup, DimensionKey, TrendGroup } from '../../api/types.ts';
import { sameKey } from '../../state/dimensions.ts';
import type { ExploreRow } from './ExploreTable.tsx';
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
    share: row.share,
    spark: spark(row.key),
    split: undefined,
  }));
}
