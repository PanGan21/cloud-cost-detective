import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import type { Coverage, SummaryGroup } from '../../api/types.ts';
import { decodeRecordsTarget } from '../../state/records.ts';
import { firstValue, parseSearch } from '../../state/url.ts';
import { renderWithApp } from '../../test/render.tsx';
import { pickGroup, recordsTarget, type OverviewState } from './model.ts';
import { OtherCurrencies } from './OtherCurrencies.tsx';

afterEach(cleanup);

function summary(currency: string, costKind: SummaryGroup['cost_kind'], net: string): SummaryGroup {
  const money = (amount: string) => ({ amount, currency });
  return { currency, cost_kind: costKind, gross: money(net), credits: money('0'), refunds: money('0'), net: money(net), record_count: 1 };
}

const GROUPS = [summary('EUR', 'actual', '820'), summary('USD', 'actual', '4812.4'), summary('USD', 'allocated', '1200')];

const COVERAGE: Coverage = {
  empty: false,
  first_date: '2026-06-03',
  data_end_date: '2026-10-10',
  reference_date: '2026-10-08',
  settle_window_days: 2,
  provisional_days: 2,
  missing_days: [],
  accounts: [
    { provider: 'aws', billing_account_id: 'prod-main', first_date: '2026-06-03', last_date: '2026-10-10', missing_days: [], totals_months: [], currencies: ['USD'] },
    { provider: 'aws', billing_account_id: 'eu-prod', first_date: '2026-06-03', last_date: '2026-10-10', missing_days: [], totals_months: [], currencies: ['EUR'] },
  ],
  currencies: [
    { currency: 'USD', resource_id_share: '0.88', tag_shares: [] },
    { currency: 'EUR', resource_id_share: '0.5', tag_shares: [] },
  ],
  time_zones: ['UTC'],
  tag_keys: [],
  rollup_tag_keys: [],
  purchases_not_spread: false,
  effective_cost_missing: false,
  metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
};

function state(currency: string): OverviewState {
  return {
    coverage: COVERAGE,
    period: { from: '2026-09-01', to: '2026-09-30' },
    comparison: { from: '2026-08-01', to: '2026-08-31' },
    measure: 'effective',
    currency,
    names: { current: 'September', previous: 'August' },
  };
}

describe('currency separation', () => {
  test('the Overview takes the actual cost of one currency and never adds groups', () => {
    expect(pickGroup(GROUPS, 'USD')).toBe(GROUPS[1]);
    expect(pickGroup(GROUPS, 'EUR')).toBe(GROUPS[0]);
    expect(pickGroup(GROUPS, 'JPY')).toBeUndefined();
    expect(pickGroup([summary('USD', 'allocated', '1200')], 'USD')?.cost_kind).toBe('allocated');
  });

  test('other currencies show on their own line with a link to their own overview', async () => {
    renderWithApp(<OtherCurrencies state={state('USD')} groups={GROUPS} queryRef={null} search={{ period: '2026-09' }} />);
    expect(await screen.findByText(/Also in this workspace:/)).toBeDefined();
    const line = screen.getByText(/Also in this workspace:/).textContent;
    expect(line).toBe('Also in this workspace: 820.00 EUR in account eu-prod. Shown separately.');
    expect(line).not.toContain('USD');
    expect(screen.getByRole('link', { name: 'Open EUR overview' }).getAttribute('href')).toBe('/?period=2026-09&currency=EUR');
    expect(screen.getByText('The tool shows EUR costs separately. It does not convert currencies.')).toBeDefined();
  });

  test('the amount of another currency opens its records, only in that currency, for the Overview period', async () => {
    const { router } = renderWithApp(<OtherCurrencies state={state('USD')} groups={GROUPS} queryRef={null} search={{}} />);
    await userEvent.click(await screen.findByRole('link', { name: '820.00 EUR' }));
    const encoded = firstValue(parseSearch(router.state.location.searchStr), 'records');
    const target = encoded === undefined ? undefined : decodeRecordsTarget(encoded);
    expect(target?.scope).toEqual({ cost_kinds: ['actual'], currencies: ['EUR'] });
    expect(target?.periods).toEqual([{ from: '2026-09-01', to: '2026-09-30' }]);
  });

  test('a records target keeps only the currency of its amount', () => {
    const filters = [{ dimension: 'service', values: ['Compute'], missing: false }];
    const target = recordsTarget(state('USD'), { amount: '612.4', currency: 'USD' }, 'actual', [], [state('USD').period], filters, null);
    expect(target.scope).toEqual({ filters: [{ dimension: 'service', values: ['Compute'] }], cost_kinds: ['actual'], currencies: ['USD'] });
  });

  test('the overview of the second currency links back to the main currency', async () => {
    renderWithApp(<OtherCurrencies state={state('EUR')} groups={GROUPS} queryRef={null} search={{ currency: 'EUR' }} />);
    const line = await screen.findByText(/Also in this workspace:/);
    expect(line.textContent).toBe('Also in this workspace: 4,812.40 USD in account prod-main. Shown separately.');
    expect(screen.getByRole('link', { name: 'Open USD overview' })).toBeDefined();
  });

  test('a workspace with one currency has no currency line', async () => {
    renderWithApp(
      <div data-testid="root">
        <OtherCurrencies
          state={{ ...state('USD'), coverage: { ...COVERAGE, currencies: COVERAGE.currencies.slice(0, 1) } }}
          groups={GROUPS}
          queryRef={null}
          search={{}}
        />
      </div>,
    );
    expect((await screen.findByTestId('root')).textContent).toBe('');
  });
});
