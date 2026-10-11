import type { Coverage } from '../../api/types.ts';

// Orders result groups like the coverage lists currencies, so the main currency of the workspace comes first.
export function mainCurrencyFirst<T extends { currency: string }>(groups: readonly T[], coverage: Coverage): T[] {
  const rank = (currency: string) => coverage.currencies.findIndex((item) => item.currency === currency);
  return [...groups].sort((a, b) => rank(a.currency) - rank(b.currency));
}
