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
  expect(screen.queryByLabelText('by')).toBeNull();
  expect(screen.queryByRole('navigation', { name: 'Drill-down steps' })).toBeNull();
});
