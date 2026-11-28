import { QueryClient } from '@tanstack/react-query';
import { createMemoryHistory } from '@tanstack/react-router';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import type {
  BreakdownResponse,
  CompareResponse,
  ContributorsResponse,
  Coverage,
  ImportDetail,
  ImportList,
  MappingProfileList,
  PeriodStatus,
  Settings,
  SummaryResponse,
  TrendResponse,
  Workspace,
} from './api/types.ts';
import { App } from './App.tsx';
import { createAppRouter } from './router.tsx';
import { findingList, newCostSummary, spikeRule, spikeSummary } from './test/findings.ts';

const usd = (amount: string) => ({ amount, currency: 'USD' });
const ref = { function: 'compare' as const, params: {} };
const september: PeriodStatus = { period: { from: '2026-09-01', to: '2026-09-30' }, day_count: 30, days_with_data: 30, provisional_days: 0, partial: false };
const august: PeriodStatus = { period: { from: '2026-08-01', to: '2026-08-31' }, day_count: 31, days_with_data: 31, provisional_days: 0, partial: false };

const workspace: Workspace = { name: 'default', path: '/home/me/.cloud-cost-detective/default', version: '0.1.0', empty: false, local_path_imports: true };
const coverage: Coverage = {
  empty: false,
  first_date: '2026-06-03',
  data_end_date: '2026-10-10',
  reference_date: '2026-10-08',
  settle_window_days: 2,
  provisional_days: 2,
  missing_days: [],
  accounts: [{ provider: 'aws', billing_account_id: 'prod-main', first_date: '2026-06-03', last_date: '2026-10-10', missing_days: ['2026-07-04'], totals_months: [], currencies: ['USD'] }],
  currencies: [{ currency: 'USD', resource_id_share: '0.88', tag_shares: [{ key: 'env', share: '0.34' }] }],
  time_zones: ['UTC', 'America/Los_Angeles'],
  tag_keys: ['env'],
  rollup_tag_keys: ['env'],
  purchases_not_spread: false,
  effective_cost_missing: false,
  metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
};
const compare: CompareResponse = {
  query_ref: ref,
  measure: 'effective',
  dimension: 'service',
  period_a: august,
  period_b: september,
  reads_records: false,
  groups: [
    {
      currency: 'USD',
      cost_kind: 'actual',
      total: { a: usd('3776.3'), b: usd('4812.4'), daily_average_a: usd('121.82'), daily_average_b: usd('160.41'), change: usd('1036.1'), daily_average_change: usd('38.59'), relative_change: '0.2743' },
      rows: [
        {
          key: { kind: 'value', value: 'Object Storage' },
          values: { a: usd('702.1'), b: usd('1314.5'), daily_average_a: usd('22.65'), daily_average_b: usd('43.82'), change: usd('612.4'), daily_average_change: usd('21.17'), relative_change: '0.8722', share_of_change: '0.591' },
        },
        {
          key: { kind: 'missing' },
          values: { a: usd('220.4'), b: usd('212'), daily_average_a: usd('7.11'), daily_average_b: usd('7.07'), change: usd('-8.4'), daily_average_change: usd('-0.04'), relative_change: '-0.0381' },
        },
      ],
    },
  ],
};
const contributors: ContributorsResponse = {
  query_ref: ref,
  measure: 'effective',
  dimension: 'service',
  period_a: august,
  period_b: september,
  groups: [
    {
      currency: 'USD',
      cost_kind: 'actual',
      total_a: usd('3776.3'),
      total_b: usd('4812.4'),
      change: usd('1036.1'),
      contributors: [
        { dimension: 'service', key: { kind: 'value', value: 'Object Storage' }, status: 'changed', a: usd('702.1'), b: usd('1314.5'), change: usd('612.4'), share_of_change: '0.591', split: { available: true, volume: usd('540.1'), price: usd('72.3'), new_or_removed: usd('0') } },
        { dimension: 'service', key: { kind: 'value', value: 'Vector DB' }, status: 'new', a: usd('0'), b: usd('190'), change: usd('190'), share_of_change: '0.1834', split: { available: false, reason: 'no_quantity' } },
      ],
      rest: { count: 11, change: usd('233.7') },
    },
  ],
};
const summary: SummaryResponse = {
  query_ref: ref,
  measure: 'effective',
  period: september,
  main_currency: 'USD',
  groups: [{ currency: 'USD', cost_kind: 'actual', gross: usd('4954.4'), credits: usd('-142'), refunds: usd('0'), net: usd('4812.4'), record_count: 12402 }],
};
const breakdown: BreakdownResponse = {
  query_ref: ref,
  measure: 'effective',
  dimension: 'service',
  period: september,
  reads_records: false,
  groups: [
    {
      currency: 'USD',
      cost_kind: 'actual',
      total: usd('4812.4'),
      rows: [
        { key: { kind: 'value', value: 'Compute' }, amount: usd('1973.08'), share: '0.41' },
        { key: { kind: 'other', other_count: 12 }, amount: usd('2839.32'), share: '0.59' },
      ],
    },
  ],
};
const trend: TrendResponse = {
  query_ref: ref,
  measure: 'effective',
  grain: 'day',
  period: september,
  reads_records: false,
  groups: [
    {
      currency: 'USD',
      cost_kind: 'actual',
      series: [
        {
          points: [
            { start: '2026-10-09', end: '2026-10-09', day_count: 1, provisional: true, amount: usd('96.1') },
            { start: '2026-10-10', end: '2026-10-10', day_count: 1, provisional: true, amount: usd('80') },
          ],
        },
      ],
    },
  ],
};
const importDetail: ImportDetail = {
  id: 'imp-1',
  source_name: 'billing-sep.csv',
  input_method: 'upload',
  kind: 'billing',
  state: 'received',
  created_at: '2026-10-02T10:00:00Z',
  fingerprint: 'abc123',
  currencies: [],
  rows_new: 0,
  rows_duplicate: 0,
  rows_conflict: 0,
  rows_rejected: 0,
  record_count: 0,
  superseded_records: 0,
  replaced: false,
  files: [{ name: 'billing-sep.csv', size_bytes: 1024, sha256: 'abc123', archived: true }],
  columns: [
    { name: 'usage_date', samples: ['2026-09-01', '2026-09-01', '2026-09-02'] },
    { name: 'cost', samples: ['12.40', '0.03', '101.22'] },
    { name: 'product_name', samples: ['Object Storage', 'Compute', 'DNS'] },
  ],
  preview_rows: [],
  mapping: {
    fields: [
      { field: 'ChargePeriodStart', columns: ['usage_date'] },
      { field: 'BilledCost', columns: ['cost'] },
      { field: 'ServiceName', columns: ['product_name'] },
    ],
    source_time_zone: 'UTC',
  },
  partitions: [],
  totals: [],
  events: [{ at: '2026-10-02T10:00:00Z', to_state: 'received' }],
};
const imports: ImportList = { imports: [{ ...importDetail, state: 'committed', record_count: 12402, rows_new: 12402, rows_duplicate: 1204, rows_rejected: 3, charge_period: { from: '2026-09-01', to: '2026-09-30' } }] };
const mappings: MappingProfileList = { profiles: [{ id: 'generic', name: 'Generic', version: 1, built_in: true, mapping: importDetail.mapping ?? { fields: [], source_time_zone: 'UTC' } }] };
const settings: Settings = { settle_window_days: 2, reporting_time_zone: 'UTC', upload_limit_bytes: 2147483648, number_format: 'en-US', theme: 'system', lookback_window_days: 90 };

const notImplemented = {
  type: 'about:blank',
  title: 'Not Implemented',
  status: 501,
  detail: 'This endpoint is not available yet.',
  fix: 'Update to a newer version of Cloud Cost Detective.',
};

type Answers = Record<string, unknown>;

const FULL: Answers = {
  'GET /workspace': workspace,
  'GET /coverage': coverage,
  'GET /settings': settings,
  'GET /jobs': { jobs: [] },
  'GET /imports': imports,
  'GET /imports/imp-1': importDetail,
  'GET /mappings': mappings,
  'GET /connections': { connections: [] },
  'GET /connectors': { connectors: [] },
  'GET /plugins': { folder: '/home/me/.cloud-cost-detective/plugins', plugins: [], problems: [] },
  'GET /views': { views: [] },
  'POST /query/compare': compare,
  'POST /query/contributors': contributors,
  'POST /query/summary': summary,
  'POST /query/breakdown': breakdown,
  'POST /query/trend': trend,
  'GET /findings': findingList([newCostSummary, spikeSummary], 9),
  'GET /rules': { rules: [spikeRule] },
  'GET /suppressions': { suppressions: [] },
};

function serve(answers: Answers) {
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string, init?: RequestInit) => {
      const path = input.replace('/api/v1', '').split('?')[0] ?? '';
      const body = answers[`${init?.method ?? 'GET'} ${path}`];
      return Promise.resolve(
        body === undefined
          ? new Response(JSON.stringify(notImplemented), { status: 501, headers: { 'Content-Type': 'application/problem+json' } })
          : new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }),
      );
    }),
  );
}

function renderApp(path: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<App router={createAppRouter(createMemoryHistory({ initialEntries: [path] }))} queryClient={queryClient} />);
}

beforeEach(() => {
  vi.spyOn(navigator, 'language', 'get').mockReturnValue('en-US');
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('the app', () => {
  test('says what is wrong and how to fix it when the server has no answer yet', async () => {
    serve({});
    renderApp('/');
    expect(await screen.findByText('This endpoint is not available yet.')).toBeDefined();
    expect(screen.getByText('Update to a newer version of Cloud Cost Detective.')).toBeDefined();
  });

  test('shows first start with sample data as the primary action in an empty workspace', async () => {
    serve({ ...FULL, 'GET /workspace': { ...workspace, empty: true } });
    renderApp('/');
    expect(await screen.findByRole('button', { name: 'Try with sample data' })).toBeDefined();
    expect(screen.getByText('Everything runs on this computer. Nothing leaves it.')).toBeDefined();
    expect(screen.queryByRole('navigation', { name: 'Main' })).toBeNull();
  });

  test('answers on the Overview, with the bridge chart and where the money goes', async () => {
    serve(FULL);
    renderApp('/');
    const answer = await screen.findByRole('heading', { level: 1, name: /^You spent/ });
    expect(answer.textContent).toContain('You spent 4,812.40 USD in September.');
    expect(answer.textContent).toContain('That is 1,036.10 USD more than August (+27.4\u00a0%), or 38.59 USD more each day.');
    expect(await screen.findByText('How August became September')).toBeDefined();
    expect(screen.getByText('New: Vector DB')).toBeDefined();
    expect(screen.getByText('11 other services')).toBeDefined();
    expect(await screen.findByText('Daily cost, last 90 days and 2 provisional days')).toBeDefined();
    // The tag rows of the period have no "(no tag)" row, so all cost has tags, whatever the workspace share is.
    expect(screen.queryByText(/have tags/)).toBeNull();
    expect(screen.getByText('Data: Jun 3 to Oct 10, 1 account, last 2 days provisional')).toBeDefined();
  });

  test('keeps the previous answer, dimmed and busy, while a new measure loads', async () => {
    serve(FULL);
    renderApp('/');
    const answer = await screen.findByRole('heading', { level: 1, name: /^You spent/ });
    const served = vi.mocked(globalThis.fetch).getMockImplementation();
    // The answers for billed cost never come, so the screen stays in its loading state.
    vi.mocked(globalThis.fetch).mockImplementation((input, init) =>
      typeof init?.body === 'string' && init.body.includes('"billed"') ? new Promise<Response>(() => undefined) : (served?.(input, init) ?? Promise.reject(new Error('no answer'))),
    );
    await userEvent.click(screen.getByText('Billed cost', { exact: true }));
    await waitFor(() => {
      expect(answer.closest('[aria-busy]')?.getAttribute('aria-busy')).toBe('true');
    });
    expect(answer.textContent).toContain('You spent 4,812.40 USD in September.');
    expect(answer.closest('[aria-busy]')?.className).toMatch(/stale/);
    expect(screen.getByRole('heading', { name: 'How August became September' }).closest('section')?.getAttribute('aria-busy')).toBe('true');
  });

  test('shows what to look at next, and marks the contributor that a finding explains', async () => {
    serve(FULL);
    renderApp('/');
    const next = await screen.findByRole('heading', { name: 'What to check next' });
    const section = next.closest('section') ?? document.body;
    expect(
      await within(section).findByRole('link', {
        name: 'New service: Vector DB, 190 USD',
      }),
    ).toBeDefined();
    expect(within(section).getByText('+190.00 USD').parentElement?.textContent).toBe('+190.00 USD, a month if it continues');
    expect(within(section).getByText('Medium confidence')).toBeDefined();
    expect(within(section).getByRole('link', { name: 'See all 2 findings in USD' }).getAttribute('href')).toBe('/findings?currency=USD');
    // The Vector DB finding is in September and the Aug 26 spike is in August, so both bridge rows carry the evidence mark.
    const marks = await screen.findAllByRole('link', { name: /^Open the finding:/ });
    expect(marks.map((mark) => mark.getAttribute('aria-label'))).toEqual([
      'Open the finding: Object Storage cost increased 42 % on Aug 26',
      'Open the finding: New service: Vector DB, 190 USD',
    ]);
    expect(marks[1]?.getAttribute('href')).toBe('/findings/anomaly.new_cost.fedcba9876543210');
    expect(await screen.findByRole('link', { name: 'Findings 9 open findings' })).toBeDefined();
  });

  test('marks the contributor of a finding that is not in the top 3', async () => {
    const other = (n: number) => ({ ...spikeSummary, key: `anomaly.spike.${String(n)}`, title: `Spike ${String(n)}` });
    serve({ ...FULL, 'GET /findings': findingList([other(1), other(2), other(3), newCostSummary]) });
    renderApp('/');
    const next = await screen.findByRole('heading', { name: 'What to check next' });
    const section = next.closest('section') ?? document.body;
    expect(await within(section).findByRole('link', { name: 'Spike 3' })).toBeDefined();
    expect(within(section).queryByRole('link', { name: 'New service: Vector DB, 190 USD' })).toBeNull();
    expect(within(section).getByRole('link', { name: 'See all 4 findings in USD' })).toBeDefined();
    const marks = await screen.findAllByRole('link', { name: /^Open the finding:/ });
    expect(marks.map((mark) => mark.getAttribute('aria-label'))).toEqual(['Open the finding: Spike 1', 'Open the finding: New service: Vector DB, 190 USD']);
  });

  test('shows the Explore table with the row for missing values', async () => {
    serve(FULL);
    renderApp('/explore');
    expect(await screen.findByText('(no service)')).toBeDefined();
    expect(screen.getByRole('link', { name: 'Object Storage' }).getAttribute('href')).toContain('filter=service%3DObject+Storage');
    expect(screen.getByText('+612.40 USD')).toBeDefined();
  });

  test('shows coverage and imports on Data', async () => {
    serve(FULL);
    renderApp('/data');
    expect(await screen.findByText(/^1 day missing: /)).toBeDefined();
    expect(screen.getByText('Daily totals use dates in 2 time zones: UTC and America/Los_Angeles.')).toBeDefined();
    expect(await screen.findByText('billing-sep.csv')).toBeDefined();
    expect(screen.getByText('3 rejected')).toBeDefined();
  });

  test('proposes a column for each field in the import flow', async () => {
    serve(FULL);
    renderApp('/import?id=imp-1');
    expect(await screen.findByText('Match columns', { selector: 'h2' })).toBeDefined();
    expect(screen.getByText('2026-09-01, 2026-09-01, 2026-09-02')).toBeDefined();
    expect(screen.getByRole('button', { name: 'Continue' })).toBeDefined();
  });

  test('shows the Settings sections of this release', async () => {
    serve(FULL);
    renderApp('/settings');
    expect(await screen.findByLabelText('Settle window')).toBeDefined();
    expect(screen.getByText('This tool reads data only. It never changes your cloud infrastructure.')).toBeDefined();
    expect(await screen.findByText('/home/me/.cloud-cost-detective/default')).toBeDefined();
  });
});
