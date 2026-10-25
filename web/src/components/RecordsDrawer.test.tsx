import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { api } from '../api/endpoints.ts';
import { encodeRecordsTarget, recordsScope, type RecordsTarget } from '../state/records.ts';
import { renderWithApp } from '../test/render.tsx';
import { RecordsDrawer } from './RecordsDrawer.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const SEPTEMBER = { from: '2026-09-01', to: '2026-09-30' };
const USD = { amount: '612.4', currency: 'USD' };

describe('RecordsDrawer', () => {
  test('lists and downloads only the records in the currency of the amount', async () => {
    const records = vi.spyOn(api, 'records').mockResolvedValue({
      records: [],
      sources: [],
      total_count: 0,
      query_ref: { function: 'records', params: {} },
    });
    const download = vi.spyOn(api, 'downloadRecords').mockResolvedValue('cost-records.csv');
    const target: RecordsTarget = {
      amount: USD,
      costKind: 'actual',
      context: ['Total'],
      scope: recordsScope([], 'actual', USD),
      periods: [SEPTEMBER],
      measure: 'effective',
      tagValues: 'as_charged',
      ref: null,
    };
    renderWithApp(<RecordsDrawer />, { path: `/?records=${encodeRecordsTarget(target)}` });

    expect(await screen.findByText('No active cost records in this period.')).toBeDefined();
    const scope = { cost_kinds: ['actual'], currencies: ['USD'] };
    expect(records).toHaveBeenCalledWith({ scope, tag_values: 'as_charged', period: SEPTEMBER, limit: 100 });

    await userEvent.click(screen.getByRole('button', { name: 'Download CSV' }));
    expect(download).toHaveBeenCalledWith({ scope, tag_values: 'as_charged', period: SEPTEMBER });
  });

  test('keeps focus on Download CSV while it waits, so Escape still closes the drawer', async () => {
    vi.spyOn(api, 'records').mockResolvedValue({
      records: [],
      sources: [],
      total_count: 0,
      query_ref: { function: 'records', params: {} },
    });
    const download = vi.spyOn(api, 'downloadRecords').mockReturnValue(new Promise(() => undefined));
    const target: RecordsTarget = {
      amount: USD,
      costKind: 'actual',
      context: ['Total'],
      scope: recordsScope([], 'actual', USD),
      periods: [SEPTEMBER],
      measure: 'effective',
      tagValues: 'as_charged',
      ref: null,
    };
    const { router } = renderWithApp(<RecordsDrawer />, { path: `/?records=${encodeRecordsTarget(target)}` });
    const button = await screen.findByRole('button', { name: 'Download CSV' });
    await userEvent.click(button);
    await userEvent.click(button);
    expect(download).toHaveBeenCalledTimes(1);
    expect(button.getAttribute('aria-disabled')).toBe('true');
    expect(document.activeElement).toBe(button);
    await userEvent.keyboard('{Escape}');
    expect(router.state.location.search).toEqual({});
  });

  test('shows the sign of a change in the header', async () => {
    vi.spyOn(api, 'records').mockResolvedValue({
      records: [],
      sources: [],
      total_count: 0,
      query_ref: { function: 'records', params: {} },
    });
    const change = { amount: '100.8', currency: 'USD' };
    const target: RecordsTarget = {
      amount: change,
      costKind: 'actual',
      context: ['Change'],
      scope: recordsScope([], 'actual', change),
      periods: [SEPTEMBER, { from: '2026-08-01', to: '2026-08-31' }],
      measure: 'effective',
      tagValues: 'as_charged',
      ref: null,
    };
    renderWithApp(<RecordsDrawer />, { path: `/?records=${encodeRecordsTarget(target)}` });
    expect((await screen.findByRole('heading', { level: 2 })).textContent).toBe('+100.80 USD');
  });

  test('wraps long IDs so they show in full, and shows the full query', async () => {
    const usdMoney = { amount: '41.2', currency: 'USD' };
    vi.spyOn(api, 'records').mockResolvedValue({
      records: [
        {
          id: 'r1',
          import_id: 'i1',
          billed_cost: usdMoney,
          effective_cost: usdMoney,
          billing_account_id: 'prod-main',
          billing_period_start: '2026-09-01',
          charge_category: 'usage',
          charge_date: '2026-09-30',
          charge_frequency: 'usage_based',
          charge_frequency_inferred: false,
          charge_period_start: '2026-09-30T00:00:00Z',
          charge_period_end: '2026-10-01T00:00:00Z',
          cost_kind: 'actual',
          missing_fields: [],
          provider: 'aws',
          resource_id: 'logs-archive-eu',
          service_name: 'Object Storage',
          sku_id: 'storage-standard-eu-west-1',
          source_file: 'billing-sep.csv',
          source_row: 2,
          tags: {},
        },
      ],
      sources: [],
      total_count: 1,
      query_ref: { function: 'records', params: {} },
    });
    const target: RecordsTarget = {
      amount: USD,
      costKind: 'actual',
      context: ['Total'],
      scope: recordsScope([], 'actual', USD),
      periods: [SEPTEMBER],
      measure: 'effective',
      tagValues: 'as_charged',
      ref: { function: 'compare', params: { service: 'Object Storage', period_b: '2026-09-01/2026-09-30' } },
    };
    renderWithApp(<RecordsDrawer />, { path: `/?records=${encodeRecordsTarget(target)}` });

    // The whole ID is in the cell, not only in a tooltip.
    expect((await screen.findByText('storage-standard-eu-west-1')).textContent).toBe('storage-standard-eu-west-1');
    await userEvent.click(screen.getByText('Query'));
    expect(screen.getByText('compare({"service":"Object Storage","period_b":"2026-09-01/2026-09-30"})')).toBeDefined();
  });
});

describe('RecordsDrawer amounts in the period', () => {
  const usd = (amount: string) => ({ amount, currency: 'USD' });
  const record = {
    id: 'r1',
    import_id: 'imp-1',
    source_file: 'bill.csv',
    source_row: 1576,
    charge_date: '2026-09-01',
    charge_period_start: '2026-09-01T00:00:00Z',
    charge_period_end: '2026-10-01T00:00:00Z',
    billing_period_start: '2026-09-01',
    provider: 'aws',
    billing_account_id: 'acct-1',
    service_name: 'DNS',
    charge_category: 'usage' as const,
    charge_frequency: 'recurring' as const,
    charge_frequency_inferred: false,
    cost_kind: 'actual' as const,
    billed_cost: usd('15'),
    effective_cost: usd('15'),
    tags: {},
    missing_fields: [],
    period_cost: { billed_cost: usd('0.5'), effective_cost: usd('0.5') },
  };
  const day = { from: '2026-09-15', to: '2026-09-15' };

  function target(scope: RecordsTarget['scope']): RecordsTarget {
    return { amount: usd('0.5'), costKind: 'actual', context: ['DNS'], scope, periods: [day], measure: 'effective', tagValues: 'as_charged', ref: null };
  }

  test('shows a change in the heading, the total of each period on its button, and names the period of the download', async () => {
    vi.spyOn(api, 'records').mockResolvedValue({ records: [], sources: [], total_count: 0, query_ref: { function: 'records', params: {} } });
    const september = { from: '2026-09-01', to: '2026-09-30' };
    const august = { from: '2026-08-01', to: '2026-08-31' };
    const change: RecordsTarget = { ...target({}), amount: usd('-20'), periods: [september, august], periodAmounts: [usd('80'), usd('100')] };
    renderWithApp(<RecordsDrawer />, { path: `/?records=${encodeRecordsTarget(change)}` });
    expect(await screen.findByRole('button', { name: /2026: 80\.00 USD$/ })).toBeDefined();
    expect(screen.getByRole('button', { name: /2026: 100\.00 USD$/ })).toBeDefined();
    expect(screen.getAllByText('−20.00 USD')[0]).toBeDefined();
    expect(screen.getByRole('button', { name: /^Download CSV for .*2026$/ })).toBeDefined();
  });

  test('shows the part of a long charge inside the period next to its full amount, and a single source row', async () => {
    vi.spyOn(api, 'records').mockResolvedValue({
      records: [record],
      sources: [{ import_id: 'imp-1', source_name: 'bill.csv', imported_at: '2026-10-02T09:00:00Z', first_row: 1576, last_row: 1576, record_count: 1 }],
      total_count: 1,
      query_ref: { function: 'records', params: {} },
    });
    renderWithApp(<RecordsDrawer />, { path: `/?records=${encodeRecordsTarget(target({}))}` });
    const cell = await screen.findByText('of 15.00 USD');
    expect(cell.parentElement?.textContent).toBe('0.50 USDof 15.00 USD');
    expect(screen.getByText('Source: bill.csv, row 1,576')).toBeDefined();
  });

  test('opens Explore by the dimension of an exclude filter, with the filter', async () => {
    vi.spyOn(api, 'records').mockResolvedValue({
      records: [],
      sources: [],
      total_count: 0,
      query_ref: { function: 'records', params: {} },
    });
    const scope = {
      filters: [
        { dimension: 'provider', values: ['aws'] },
        { dimension: 'sku', values: ['vm'], missing: true, exclude: true },
      ],
    };
    renderWithApp(<RecordsDrawer />, {
      path: `/?records=${encodeRecordsTarget(target(scope))}`,
    });
    const link = await screen.findByRole('link', { name: 'Open in Explore' });
    const href = decodeURIComponent(link.getAttribute('href') ?? '');
    expect(href).toContain('by=sku');
    expect(href).toContain('filter=provider=aws');
    expect(href).toContain('filter=sku!=vm&filter=sku!');
  });
});
