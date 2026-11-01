import { expect, test } from 'vitest';
import { listSearch, parseListState, toFindingsQuery } from './listQuery.ts';

test('reads the list from the URL and ignores values that it does not know', () => {
  expect(parseListState({ status: 'ended', confidence: 'medium', currency: 'EUR', type: 'savings' })).toEqual({
    tab: 'ended',
    type: 'savings',
    confidence: 'medium',
    currency: 'EUR',
  });
  expect(parseListState({ status: 'closed', confidence: 'low', currency: 'euro', type: 'anomaly' })).toEqual({
    tab: 'open',
    type: undefined,
    confidence: undefined,
    currency: undefined,
  });
});

test('reads a currency code in lowercase', () => {
  expect(parseListState({ currency: 'usd' }).currency).toBe('USD');
});

test('keeps the defaults out of the URL and sends only the filters that are set', () => {
  const state = parseListState({ currency: 'USD' });
  expect(listSearch(state)).toEqual({ currency: 'USD' });
  expect(toFindingsQuery(state, 100)).toEqual({ status: 'open', currency: 'USD', limit: 100 });
});
