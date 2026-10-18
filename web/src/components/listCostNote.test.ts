import { expect, test } from 'vitest';
import type { Formatters } from '../format/useFormat.ts';
import type { Translate } from '../i18n/t.ts';
import { listCostNote } from './listCostNote.ts';

// The note uses only the translation and the money format, so the test gives only those.
const t = ((id: string, values?: Record<string, unknown>) => `${id} ${JSON.stringify(values)}`) as unknown as Translate;
const format = {
  money: (money: { amount: string; currency: string }) => `${money.amount} ${money.currency}`,
} as unknown as Formatters;

test('names the cost with no list cost in each period that has some, and nothing when every record has one', () => {
  const missing = {
    effective_cost: { amount: '150.00', currency: 'USD' },
    record_count: 1,
  };
  const note = listCostNote(
    [
      { missing, period: 'September' },
      { missing: undefined, period: 'August' },
    ],
    t,
    format,
  );
  expect(note).toBe('measure.listMissing {"amount":"150.00 USD","period":"September"}');
  expect(listCostNote([{ missing: undefined, period: 'August' }], t, format)).toBeUndefined();
});
