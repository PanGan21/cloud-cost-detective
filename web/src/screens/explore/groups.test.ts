import { expect, test } from 'vitest';
import type { Coverage } from '../../api/types.ts';
import { mainCurrencyFirst } from './groups.ts';

const COVERAGE = {
  currencies: [
    { currency: 'USD', resource_id_share: '0.88', tag_shares: [] },
    { currency: 'EUR', resource_id_share: '0.5', tag_shares: [] },
  ],
} as Pick<Coverage, 'currencies'> as Coverage;

test('puts the main currency first, even when the API sends the groups in another order', () => {
  const groups = [
    { currency: 'EUR', cost_kind: 'actual' },
    { currency: 'USD', cost_kind: 'actual' },
  ];
  expect(mainCurrencyFirst(groups, COVERAGE).map((group) => group.currency)).toEqual(['USD', 'EUR']);
  expect(groups.map((group) => group.currency)).toEqual(['EUR', 'USD']);
});
