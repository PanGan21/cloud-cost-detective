import { expect, test } from 'vitest';
import type { DimensionKey } from '../../api/types.ts';
import { otherScope } from './otherScope.ts';

const SHOWN: DimensionKey[] = [{ kind: 'value', value: 'Compute' }, { kind: 'value', value: 'Storage' }, { kind: 'other', other_count: 4 }, { kind: 'missing' }];
const USD = { amount: '12.5', currency: 'USD' };

test('without a filter on the dimension, "other" excludes the shown values and the records with no value', () => {
  const scope = otherScope([{ dimension: 'provider', values: ['aws'], missing: false }], 'service', SHOWN, 'actual', USD);
  expect(scope).toEqual({
    filters: [
      { dimension: 'provider', values: ['aws'] },
      { dimension: 'service', values: ['Compute', 'Storage'], missing: true, exclude: true },
    ],
    cost_kinds: ['actual'],
    currencies: ['USD'],
  });
});

test('with a filter on the dimension, "other" keeps the filtered values that have no row', () => {
  const filters = [{ dimension: 'service', values: ['Compute', 'Storage', 'DNS', 'CDN'], missing: true }];
  expect(otherScope(filters, 'service', SHOWN, 'actual', USD)?.filters).toEqual([{ dimension: 'service', values: ['DNS', 'CDN'] }]);
});

test('with a filter whose values all have rows, "other" has no records', () => {
  expect(otherScope([{ dimension: 'service', values: ['Compute'], missing: false }], 'service', SHOWN, 'actual', USD)).toBeUndefined();
});

test('with a filter that leaves values out, "other" leaves out those values and the shown ones', () => {
  const filters = [{ dimension: 'service', values: ['GPU'], missing: false, exclude: true }];
  expect(otherScope(filters, 'service', SHOWN, 'actual', USD)?.filters).toEqual([
    {
      dimension: 'service',
      values: ['GPU', 'Compute', 'Storage'],
      missing: true,
      exclude: true,
    },
  ]);
});
