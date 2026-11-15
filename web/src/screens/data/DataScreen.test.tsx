import { act, cleanup, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { ImportSummary } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { DataScreen } from './DataScreen.tsx';

beforeEach(() => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const emptyCoverage = {
  accounts: [],
  currencies: [],
  effective_cost_missing: false,
  metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
  empty: true,
  missing_days: [],
  provisional_days: 0,
  purchases_not_spread: false,
  rollup_tag_keys: [],
  settle_window_days: 2,
  tag_keys: [],
  time_zones: [],
};

function anImport(id: string, state: ImportSummary['state']): ImportSummary {
  return {
    id,
    source_name: `${id}.csv`,
    input_method: 'upload',
    kind: 'billing',
    state,
    created_at: '2026-10-11T10:00:00Z',
    fingerprint: id,
    currencies: [],
    rows_new: 500,
    rows_duplicate: 20,
    rows_conflict: 0,
    rows_rejected: 0,
    record_count: 0,
    superseded_records: 0,
    replaced: false,
  };
}

describe('DataScreen imports', () => {
  test('the imports table lists only the files of the user, and a line says where the fetched imports are', async () => {
    vi.spyOn(api, 'imports').mockResolvedValue({
      imports: [
        { ...anImport('billing-sep', 'committed'), record_count: 500 },
        { ...anImport('prometheus-20261107T1000Z.metrics', 'committed'), connection_id: 'c1', connection_name: 'Prometheus' },
      ],
    });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'coverage').mockResolvedValue(emptyCoverage);
    renderWithApp(<DataScreen />, { path: '/data' });

    expect(await screen.findByRole('link', { name: 'billing-sep.csv' })).toBeDefined();
    expect(screen.queryByRole('link', { name: 'prometheus-20261107T1000Z.metrics.csv' })).toBeNull();
    expect(screen.getByText('Imports of connections are on the page of each connection.')).toBeDefined();
    expect(screen.getByRole('heading', { name: 'Connections' })).toBeDefined();
  });

  test('says what to do with an unfinished import and shows no counts for a deleted one', async () => {
    vi.spyOn(api, 'imports').mockResolvedValue({
      imports: [anImport('big', 'mapped'), anImport('old', 'deleted'), { ...anImport('stop', 'cancelled'), charge_period: { from: '2026-09-01', to: '2026-09-30' } }],
    });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'coverage').mockResolvedValue({
      accounts: [],
      currencies: [],
      effective_cost_missing: false,
      metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
      empty: true,
      missing_days: [],
      provisional_days: 0,
      purchases_not_spread: false,
      rollup_tag_keys: [],
      settle_window_days: 2,
      tag_keys: [],
      time_zones: [],
    });
    renderWithApp(<DataScreen />, { path: '/data' });

    expect(await screen.findByText('Not imported yet.')).toBeDefined();
    const unfinished = within(screen.getByRole('link', { name: 'big.csv' }).closest('tr') as HTMLElement);
    expect(unfinished.getByRole('link', { name: 'Continue import' }).getAttribute('href')).toBe('/import?id=big');
    expect(unfinished.getByRole('button', { name: 'Delete import' })).toBeDefined();
    expect(unfinished.getByText('Started Oct 11, 2026')).toBeDefined();
    // Cancelled and deleted imports wait under "Earlier attempts", and stay findable.
    expect(screen.getByText('Earlier attempts (2)')).toBeDefined();
    const cancelled = screen.getByRole('link', { name: 'stop.csv' }).closest('tr');
    expect(cancelled?.querySelector('[data-label="Period"]')?.textContent).toBe('–');
    const deleted = screen.getByRole('link', { name: 'old.csv' }).closest('tr');
    const counts = Array.from(deleted?.querySelectorAll('td.number') ?? [], (cell) => cell.textContent);
    expect(counts).toEqual(['–', '–']);
  });
});

describe('DataScreen, usability', () => {
  test('says which import replaced the rows of an import, and counts no replaced rows as skipped', async () => {
    vi.spyOn(api, 'imports').mockResolvedValue({
      imports: [
        {
          ...anImport('sep-restated', 'committed'),
          record_count: 152,
          rows_duplicate: 143,
        },
        {
          ...anImport('sep', 'committed'),
          rows_skipped: 4,
          replaced: true,
          replaced_by: [
            {
              import_id: 'sep-restated',
              source_name: 'sep-restated.csv',
              records: 152,
            },
          ],
        },
      ],
    });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'coverage').mockResolvedValue(emptyCoverage);
    renderWithApp(<DataScreen />, { path: '/data' });

    expect(await screen.findByText('152 records replaced by sep-restated.csv.')).toBeDefined();
    const restated = screen.getByRole('link', { name: 'sep-restated.csv' }).closest('tr');
    expect(restated?.querySelector('[data-label="Skipped"]')?.textContent).toBe('0');
    const original = screen.getByRole('link', { name: 'sep.csv' }).closest('tr');
    expect(original?.querySelector('[data-label="Skipped"]')?.textContent).toBe('4');
    // All its records are replaced, so it says so, not only that it is imported.
    expect(original?.querySelector('th')?.textContent).toContain('Replaced');
    expect(restated?.querySelector('th')?.textContent).not.toContain('Replaced');
  });

  test('offers the same ways to add data as Findings and Reports when the workspace is empty', async () => {
    vi.spyOn(api, 'imports').mockResolvedValue({ imports: [] });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'coverage').mockResolvedValue(emptyCoverage);
    renderWithApp(<DataScreen />, { path: '/data' });

    expect(await screen.findByText('No cost data yet. Import a billing file or try the sample data.')).toBeDefined();
    expect(screen.getByRole('link', { name: 'Import a billing file' }).getAttribute('href')).toBe('/import');
    expect(screen.getByRole('link', { name: 'Try the sample data' }).getAttribute('href')).toBe('/');
  });

  test('names the missing days of an account and links the coverage gaps to Explore', async () => {
    vi.spyOn(api, 'imports').mockResolvedValue({ imports: [] });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'coverage').mockResolvedValue({
      ...emptyCoverage,
      empty: false,
      first_date: '2026-09-01',
      data_end_date: '2026-09-30',
      accounts: [
        {
          provider: 'aws',
          billing_account_id: 'staging',
          currencies: ['USD'],
          first_date: '2026-09-01',
          last_date: '2026-09-30',
          missing_days: ['2026-09-05', '2026-09-04', '2026-09-06', '2026-09-12'],
          totals_months: [],
        },
      ],
      currencies: [
        {
          currency: 'USD',
          resource_id_share: '0.88',
          tag_shares: [{ key: 'env', share: '0.66' }],
        },
      ],
    });
    renderWithApp(<DataScreen />, { path: '/data' });

    // A range of days never breaks over two lines.
    const gap = await screen.findByRole('link', {
      name: '4 days missing: Sep\u00a04\u00a0to\u00a0Sep\u00a06 and Sep\u00a012',
    });
    expect(gap.getAttribute('href')).toContain('/explore?');
    // Explore shows the gaps with a week of data around them, inside the dates of the account.
    expect(decodeURIComponent(gap.getAttribute('href') ?? '')).toContain('period=2026-09-01');
    expect(decodeURIComponent(gap.getAttribute('href') ?? '')).toContain('2026-09-19');
    expect(screen.getByText('Sep 1')).toBeDefined();
    expect(screen.getByText('Sep 30')).toBeDefined();
    const resource = screen.getByRole('link', {
      name: /^88\.0.% of cost has a resource ID\.$/u,
    });
    expect(decodeURIComponent(resource.getAttribute('href') ?? '')).toContain('filter=resource');
    const tag = screen.getByRole('link', {
      name: /^66\.0.% has the tag "env"\.$/u,
    });
    expect(decodeURIComponent(tag.getAttribute('href') ?? '')).toContain('filter=tag:env');
  });

  test('names the months with daily totals of a quick start', async () => {
    vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
    vi.spyOn(api, 'imports').mockResolvedValue({ imports: [] });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    const account = { provider: 'AWS', currencies: ['USD'], first_date: '2026-08-01', last_date: '2026-11-10', missing_days: [] };
    vi.spyOn(api, 'coverage').mockResolvedValue({
      ...emptyCoverage,
      empty: false,
      first_date: '2026-08-01',
      data_end_date: '2026-11-10',
      accounts: [
        { ...account, billing_account_id: '111122223333', totals_months: ['2026-08', '2026-09', '2026-10'], totals_connection: 'AWS cost totals' },
        { ...account, billing_account_id: '444455556666', totals_months: [] },
        // The quick start of this account is deleted permanently.
        { ...account, billing_account_id: '777788889999', totals_months: ['2026-07'], totals_connection: '' },
      ],
    });
    renderWithApp(<DataScreen />, { path: '/data' });
    expect(await screen.findByText(/August to October 2026: totals only, from AWS cost totals/)).toBeDefined();
    expect(screen.getByText(/July 2026: totals only$/)).toBeDefined();
    expect(screen.getAllByText(/totals only/)).toHaveLength(2);
  });

  test('does not say there are no imports when all imports are earlier attempts', async () => {
    vi.spyOn(api, 'imports').mockResolvedValue({
      imports: [anImport('old', 'cancelled')],
    });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'coverage').mockResolvedValue(emptyCoverage);
    renderWithApp(<DataScreen />, { path: '/data' });

    expect(await screen.findByText('Earlier attempts (1)')).toBeDefined();
    expect(screen.queryByText('No imports yet.')).toBeNull();
  });
});

describe('DataScreen, loading and currencies', () => {
  const account = { provider: 'aws', first_date: '2026-09-01', last_date: '2026-09-30', missing_days: [], totals_months: [] };
  const coverage = {
    ...emptyCoverage,
    empty: false,
    first_date: '2026-09-01',
    data_end_date: '2026-09-30',
    accounts: [
      { ...account, billing_account_id: 'prod-main', currencies: ['USD'] },
      { ...account, billing_account_id: 'eu-prod', currencies: ['EUR'] },
    ],
    currencies: [
      { currency: 'EUR', resource_id_share: '0.9', tag_shares: [] },
      { currency: 'USD', resource_id_share: '0.8', tag_shares: [] },
    ],
  };

  test('names the currency of every account in the same way', async () => {
    vi.spyOn(api, 'imports').mockResolvedValue({ imports: [] });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'coverage').mockResolvedValue(coverage);
    renderWithApp(<DataScreen />, { path: '/data' });

    expect(await screen.findByText('Sep 1 to Sep 30 · EUR')).toBeDefined();
    expect(screen.getByText('Sep 1 to Sep 30 · USD')).toBeDefined();
  });

  test('keeps the space of the coverage and shows the sections below only when all data is there', async () => {
    let arrive: (value: typeof coverage) => void = () => undefined;
    vi.spyOn(api, 'imports').mockResolvedValue({ imports: [] });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'coverage').mockReturnValue(
      new Promise((resolve) => {
        arrive = resolve;
      }),
    );
    const { container } = renderWithApp(<DataScreen />, { path: '/data' });

    expect(await screen.findByText('Loading…')).toBeDefined();
    expect(container.querySelectorAll('li[aria-hidden="true"], ul[aria-hidden="true"] li').length).toBeGreaterThan(0);
    expect(screen.queryByRole('heading', { name: 'Imports' })).toBeNull();
    act(() => {
      arrive(coverage);
    });
    expect(await screen.findByRole('heading', { name: 'Imports' })).toBeDefined();
    expect(screen.getByRole('heading', { name: 'Mapping profiles' })).toBeDefined();
  });
});

describe('DataScreen metrics', () => {
  const coverage = {
    ...emptyCoverage,
    empty: false,
    first_date: '2026-09-01',
    data_end_date: '2026-09-30',
    reference_date: '2026-09-28',
    accounts: [{ provider: 'aws', billing_account_id: 'prod-main', first_date: '2026-09-01', last_date: '2026-09-30', missing_days: [], totals_months: [], currencies: ['USD'] }],
    currencies: [{ currency: 'USD', resource_id_share: '0.88', tag_shares: [] }],
    time_zones: ['UTC'],
  };

  function renderData(extra: object) {
    vi.spyOn(api, 'imports').mockResolvedValue({ imports: [] });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'coverage').mockResolvedValue({ ...coverage, ...extra });
    renderWithApp(<DataScreen />, { path: '/data' });
  }

  test('one line gives the metrics and the inventory, and a section links to resource matching', async () => {
    renderData({
      metrics: {
        linked_resources: 210,
        metrics: { linked: 214, unlinked: 6 },
        inventory: { linked: 4, unlinked: 0 },
        first_sample: '2026-09-01T00:00:00Z',
        last_sample: '2026-09-30T23:00:00Z',
        newest_observation: '2026-10-03T00:00:00Z',
      },
    });
    // The dates are UTC dates, the same as the dates of the imports. The counts agree with Resource matching.
    expect(await screen.findByText('Metrics: 220 resources, September 2026. Inventory: 4 resources, observed Oct 3, 2026.')).toBeDefined();
    const matching = await screen.findByRole('region', { name: 'Resource matching' });
    expect(within(matching).getByText('Metrics: 214 resources have a link, 6 do not. Inventory: All 4 resources have a link.')).toBeDefined();
    expect(within(matching).getByRole('link', { name: 'Match resources' }).getAttribute('href')).toBe('/data/resources');
  });

  test('with no resources that lack a link, the matching line is one sentence', async () => {
    renderData({
      metrics: { linked_resources: 3, metrics: { linked: 3, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 }, first_sample: '2026-09-02T23:30:00Z', last_sample: '2026-09-03T01:00:00Z' },
    });
    expect(await screen.findByText('Metrics: All 3 resources have a link.')).toBeDefined();
    expect(screen.getByText('Metrics: 3 resources, Sep 2 to Sep 3, 2026.')).toBeDefined();
  });

  test('with metrics and no cost data, the line shows and the matching section says to import a bill', async () => {
    renderData({
      ...emptyCoverage,
      metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 8 }, inventory: { linked: 0, unlinked: 0 }, first_sample: '2026-09-02T00:00:00Z', last_sample: '2026-09-03T00:00:00Z' },
    });
    expect(await screen.findByText('Metrics: 8 resources, Sep 2 to Sep 3, 2026.')).toBeDefined();
    const matching = await screen.findByRole('region', { name: 'Resource matching' });
    expect(
      within(matching).getByText('Metrics: 8 resources have no link. Import a billing file. The tool links the resources after the import.'),
    ).toBeDefined();
    expect(within(matching).queryByRole('link', { name: 'Match resources' })).toBeNull();
  });

  test('with no metrics or inventory, the line says that optimization rules need them', async () => {
    renderData({});
    expect(await screen.findByText(/No metrics or inventory yet\. Optimization rules need them\./)).toBeDefined();
    expect(screen.queryByRole('region', { name: 'Resource matching' })).toBeNull();
  });
});

