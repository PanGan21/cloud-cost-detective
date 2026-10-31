import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test, vi } from 'vitest';
import type { BreakdownResponse, Coverage, Period } from '../../api/types.ts';
import { exploreSearch, parseExploreQuery } from '../../state/exploreQuery.ts';
import { href, parseSearch, useGo, useRawSearch } from '../../state/url.ts';
import { renderWithApp } from '../../test/render.tsx';
import { QuerySentence } from './QuerySentence.tsx';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const COVERAGE: Coverage = {
  empty: false,
  first_date: '2026-06-03',
  data_end_date: '2026-10-10',
  reference_date: '2026-10-08',
  settle_window_days: 2,
  provisional_days: 2,
  missing_days: [],
  accounts: [],
  currencies: [],
  time_zones: ['UTC'],
  tag_keys: ['env', 'team'],
  rollup_tag_keys: ['env'],
  purchases_not_spread: false,
  effective_cost_missing: false,
  metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
};

// Explore keeps the whole question in the URL: the sentence reads it from there and writes it there.
function ExploreUrl({ period }: { period?: Period }) {
  const query = parseExploreQuery(useRawSearch());
  const go = useGo();
  return (
    <QuerySentence
      query={query}
      coverage={COVERAGE}
      period={period}
      onChange={(next) => {
        go(href('/explore', exploreSearch(next)));
      }}
    />
  );
}

test('each edit of the sentence goes into the URL, and the URL fills the sentence', async () => {
  const start = '/explore?measure=effective&by=service&period=last-30-days&grain=day&compare=previous&filter=service%3DCompute';
  const { router } = renderWithApp(<ExploreUrl />, { path: start });

  await userEvent.click(await screen.findByRole('radio', { name: 'Billed cost' }));
  await userEvent.selectOptions(screen.getByLabelText('by'), 'tag team');
  await userEvent.selectOptions(screen.getByLabelText('for'), 'September 2026');
  await userEvent.selectOptions(screen.getByLabelText('per'), 'week');
  await userEvent.selectOptions(screen.getByLabelText('compared with'), 'same period last year');

  const query = parseExploreQuery(parseSearch(router.state.location.searchStr));
  expect(query).toEqual({
    measure: 'billed',
    by: 'tag:team',
    period: '2026-09',
    grain: 'week',
    compare: 'last-year',
    filters: [{ dimension: 'service', values: ['Compute'], missing: false }],
    costKinds: [],
    tagValues: 'as_charged',
    columns: { dailyAverage: false, usage: false, price: false },
  });
  expect(screen.getByText('Service is Compute')).toBeDefined();

  await userEvent.click(screen.getByRole('button', { name: 'Remove the filter Service is Compute' }));
  expect(parseExploreQuery(parseSearch(router.state.location.searchStr)).filters).toEqual([]);

  router.history.back();
  expect(await screen.findByText('Service is Compute')).toBeDefined();
  expect(screen.getByRole<HTMLInputElement>('radio', { name: 'Billed cost' }).checked).toBe(true);
});

test('keeps room for a custom range next to the period and comparison selects, so a custom range does not move the sentence', async () => {
  renderWithApp(<ExploreUrl />, { path: '/explore?period=2026-09-01..2026-09-15' });
  const sizers = await screen.findAllByText('Sep 30 to Dec 31, 2026');
  expect(sizers.map((sizer) => sizer.parentElement?.querySelector('select')?.id)).toEqual([
    screen.getByLabelText('for').id,
    screen.getByLabelText('compared with').id,
  ]);
  expect(screen.getByRole('option', { name: 'Sep 1 to Sep 15, 2026' })).toBeDefined();
});

test('moves focus to the next chip, then to "+ add filter", when the user removes a chip', async () => {
  renderWithApp(<ExploreUrl />, { path: '/explore?filter=service%3DCompute&filter=region%3Deu-west-1' });

  await userEvent.click(await screen.findByRole('button', { name: 'Remove the filter Service is Compute' }));
  expect(document.activeElement).toBe(await screen.findByRole('button', { name: 'Remove the filter Region is eu-west-1' }));

  await userEvent.click(screen.getByRole('button', { name: 'Remove the filter Region is eu-west-1' }));
  expect(document.activeElement).toBe(screen.getByText('+ add filter'));
});

test('reads the cost kind and tag value filters as chips that the user can remove', async () => {
  const { router } = renderWithApp(<ExploreUrl />, { path: '/explore?kind=actual&kind=allocated&tags=latest' });
  const search = () => parseExploreQuery(parseSearch(router.state.location.searchStr));

  await userEvent.click(await screen.findByRole('button', { name: 'Remove the filter Cost kind is actual or allocated' }));
  expect(search().costKinds).toEqual([]);
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Remove the filter Tags as latest' }));

  await userEvent.click(screen.getByRole('button', { name: 'Remove the filter Tags as latest' }));
  expect(search().tagValues).toBe('as_charged');
  expect(screen.queryByText('Tags as latest')).toBeNull();
});

test('closes the filter menu after the user adds a filter', async () => {
  const values: BreakdownResponse = {
    query_ref: { function: 'breakdown', params: {} },
    measure: 'effective',
    dimension: 'service',
    period: { period: { from: '2026-09-01', to: '2026-09-30' }, day_count: 30, days_with_data: 30, provisional_days: 0, partial: false },
    reads_records: false,
    groups: [
      { currency: 'USD', cost_kind: 'actual', total: { amount: '10', currency: 'USD' }, rows: [{ key: { kind: 'value', value: 'Compute' }, amount: { amount: '10', currency: 'USD' }, share: '1' }] },
    ],
  };
  vi.stubGlobal(
    'fetch',
    vi.fn(() => Promise.resolve(new Response(JSON.stringify(values), { status: 200, headers: { 'Content-Type': 'application/json' } }))),
  );
  const { router } = renderWithApp(<ExploreUrl period={{ from: '2026-09-01', to: '2026-09-30' }} />, { path: '/explore' });
  const summary = await screen.findByText('+ add filter');
  await userEvent.click(summary);
  await userEvent.selectOptions(await screen.findByLabelText('Value'), await screen.findByRole('option', { name: 'Compute' }));
  await userEvent.click(screen.getByRole('button', { name: 'Add filter' }));

  expect(parseExploreQuery(parseSearch(router.state.location.searchStr)).filters).toEqual([{ dimension: 'service', values: ['Compute'], missing: false }]);
  expect((summary.closest('details') as HTMLDetailsElement).open).toBe(false);
  expect(document.activeElement).toBe(summary);
});

test('custom dates open with the dates of the current period and comparison', async () => {
  renderWithApp(<ExploreUrl period={{ from: '2026-09-09', to: '2026-10-08' }} />, { path: '/explore?period=last-30-days&compare=previous' });
  await userEvent.selectOptions(await screen.findByLabelText('for'), 'custom dates');
  expect(screen.getByLabelText<HTMLInputElement>('From').value).toBe('2026-09-09');
  expect(screen.getByLabelText<HTMLInputElement>('To').value).toBe('2026-10-08');
  await userEvent.click(screen.getByRole('button', { name: 'Cancel' }));
  await userEvent.selectOptions(screen.getByLabelText('compared with'), 'custom dates');
  expect(screen.getByLabelText<HTMLInputElement>('From').value).toBe('2026-08-10');
  expect(screen.getByLabelText<HTMLInputElement>('To').value).toBe('2026-09-08');
});
