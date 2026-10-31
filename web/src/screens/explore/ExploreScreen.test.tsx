import { cleanup, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import type { Coverage } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ExploreScreen } from './ExploreScreen.tsx';

const EMPTY: Coverage = {
  empty: true,
  settle_window_days: 2,
  provisional_days: 0,
  missing_days: [],
  accounts: [],
  currencies: [],
  time_zones: [],
  tag_keys: [],
  rollup_tag_keys: [],
  purchases_not_spread: false,
  effective_cost_missing: false,
  metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test('links to the import in an empty workspace, with no query sentence or breadcrumbs', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(() => Promise.resolve(new Response(JSON.stringify(EMPTY), { status: 200, headers: { 'Content-Type': 'application/json' } }))),
  );
  renderWithApp(<ExploreScreen />, { path: '/explore' });

  expect(await screen.findByText('No cost data yet.', { exact: false })).toBeDefined();
  expect(screen.getByRole('link', { name: 'Import a billing file' }).getAttribute('href')).toBe('/import');
  expect(screen.getByRole('link', { name: 'Try the sample data' }).getAttribute('href')).toBe('/');
  expect(screen.queryByLabelText('by')).toBeNull();
  expect(screen.queryByRole('navigation', { name: 'Drill-down steps' })).toBeNull();
});

const DATA: Coverage = {
  ...EMPTY,
  empty: false,
  first_date: '2026-06-13',
  data_end_date: '2026-10-10',
  reference_date: '2026-10-08',
  provisional_days: 2,
  currencies: [{ currency: 'USD', resource_id_share: '1', tag_shares: [] }],
};

function withData() {
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string) =>
      Promise.resolve(
        input.endsWith('/coverage')
          ? new Response(JSON.stringify(DATA), {
              status: 200,
              headers: { 'Content-Type': 'application/json' },
            })
          : new Response(null, { status: 503 }),
      ),
    ),
  );
}

test.each(['2026-10-09..2026-09-01', 'garbage', '2099-01'])(
  'shows the last 30 days and says so when the address has the period %s',
  async (period) => {
    withData();
    renderWithApp(<ExploreScreen />, { path: `/explore?period=${period}` });
    expect(await screen.findByText(/The address had a period that is not valid\. It shows the last 30 days\./)).toBeDefined();
    expect(screen.getByLabelText<HTMLSelectElement>('for').value).toBe('last-30-days');
    expect(screen.getByText(/Dates: Sep 9 to Oct 8, 2026\./)).toBeDefined();
  },
);

test('treats a tag key that no record has as not valid, and says so', async () => {
  withData();
  renderWithApp(<ExploreScreen />, { path: '/explore?by=tag:nosuchkey' });
  expect(await screen.findByText(/The address had parts that are not valid\. Explore uses its defaults for them: dimension\./)).toBeDefined();
  expect(screen.getByLabelText<HTMLSelectElement>('by').value).toBe('service');
});
