import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test } from 'vitest';
import type { Coverage } from '../../api/types.ts';
import { exploreSearch, parseExploreQuery } from '../../state/exploreQuery.ts';
import { href, parseSearch, useGo, useRawSearch } from '../../state/url.ts';
import { renderWithApp } from '../../test/render.tsx';
import { QuerySentence } from './QuerySentence.tsx';

afterEach(cleanup);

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
};

// Explore keeps the whole question in the URL: the sentence reads it and writes it back.
function ExploreUrl() {
  const query = parseExploreQuery(useRawSearch());
  const go = useGo();
  return (
    <QuerySentence
      query={query}
      coverage={COVERAGE}
      period={undefined}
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
