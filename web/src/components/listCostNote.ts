import type { MissingListCost } from '../api/types.ts';
import type { Formatters } from '../format/useFormat.ts';
import type { Translate } from '../i18n/t.ts';

// List cost sums leave out the records with no list cost, so the answer notes say how much that is in each period.
export function listCostNote(
  parts: readonly { missing: MissingListCost | undefined; period: string }[],
  t: Translate,
  format: Formatters,
): string | undefined {
  const sentences = parts.flatMap(({ missing, period }) =>
    missing === undefined
      ? []
      : [
          t('measure.listMissing', {
            amount: format.money(missing.effective_cost),
            period,
          }),
        ],
  );
  return sentences.length === 0 ? undefined : sentences.join(' ');
}
