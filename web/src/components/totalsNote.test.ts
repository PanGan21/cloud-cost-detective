import { createIntl } from 'react-intl';
import { expect, test } from 'vitest';
import type { AccountCoverage, Coverage } from '../api/types.ts';
import { messages } from '../i18n/messages.ts';
import type { Translate } from '../i18n/t.ts';
import { keyLabel } from '../i18n/labels.ts';
import { accountTotalsNote, totalsNote } from './totalsNote.ts';

const intl = createIntl({ locale: 'en-US', messages });
const t: Translate = (id, values) => intl.formatMessage({ id }, values);

const NOTE = 'Service names of quick-start totals differ from the names in the bill.';
const OCTOBER = { from: '2026-10-01', to: '2026-10-31' };
const NOVEMBER = { from: '2026-11-01', to: '2026-11-30' };

function account(id: string, first: string, last: string, totalsMonths: string[] = []): AccountCoverage {
  return { billing_account_id: id, provider: 'AWS', currencies: ['USD'], first_date: first, last_date: last, missing_days: [], totals_months: totalsMonths };
}

function coverage(accounts: AccountCoverage[]): Coverage {
  return {
    empty: false,
    first_date: '2026-08-01',
    data_end_date: '2026-11-14',
    reference_date: '2026-11-12',
    settle_window_days: 2,
    provisional_days: 0,
    missing_days: [],
    accounts,
    currencies: [],
    time_zones: [],
    tag_keys: [],
    rollup_tag_keys: [],
    purchases_not_spread: false,
    effective_cost_missing: false,
    metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
  };
}

test('a period with quick-start totals and line items gets the note', () => {
  const both = coverage([account('111122223333', '2026-08-01', '2026-11-14', ['2026-11']), account('444455556666', '2026-09-01', '2026-11-14')]);
  expect(totalsNote(both, [NOVEMBER], t)).toBe(NOTE);
});

test('a comparison of a totals month with a month of line items gets the note', () => {
  const one = coverage([account('111122223333', '2026-08-01', '2026-11-14', ['2026-11'])]);
  expect(totalsNote(one, [NOVEMBER, OCTOBER], t)).toBe(NOTE);
  expect(totalsNote(one, [OCTOBER], t)).toBeUndefined();
});

test('only totals, or an account with no data in the period, give no note', () => {
  const totalsOnly = coverage([account('111122223333', '2026-11-01', '2026-11-14', ['2026-11']), account('444455556666', '2026-08-01', '2026-09-30')]);
  expect(totalsNote(totalsOnly, [NOVEMBER], t)).toBeUndefined();
});

test('an account with totals in one period names that period and its quick start', () => {
  const names = { earlier: 'October', later: 'November' };
  const account = { provider: 'AWS', billing_account_id: '111122223333', totals_a: false, totals_b: true, connection: 'AWS cost totals' };
  expect(accountTotalsNote([account], names, t)).toBe(
    'November has totals only, from AWS cost totals. The changes show only the total of account 111122223333.',
  );
  expect(accountTotalsNote([{ ...account, totals_a: true, totals_b: false, connection: '' }], names, t)).toBe(
    'October has totals only. The changes show only the total of account 111122223333.',
  );
  expect(accountTotalsNote(undefined, names, t)).toBeUndefined();
});

test('the row of an account total names the account', () => {
  expect(keyLabel('service', { kind: 'account', value: '111122223333' }, t)).toBe('Total of account 111122223333');
});
