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
});
