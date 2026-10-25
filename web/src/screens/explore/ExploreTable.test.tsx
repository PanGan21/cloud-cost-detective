import { cleanup, screen, within } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import type { CompareValues } from '../../api/types.ts';
import { DEFAULT_EXPLORE_QUERY } from '../../state/exploreQuery.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ExploreTable, type ExploreRow } from './ExploreTable.tsx';

afterEach(cleanup);

const usd = (amount: string) => ({ amount, currency: 'USD' });
const SEPTEMBER = { from: '2026-09-01', to: '2026-09-30' };
const AUGUST = { from: '2026-08-01', to: '2026-08-31' };

const values: CompareValues = {
  a: usd('100'),
  b: usd('150'),
  daily_average_a: usd('3.2'),
  daily_average_b: usd('5'),
  change: usd('50'),
  daily_average_change: usd('1.8'),
  relative_change: '0.5',
};

const ROW: ExploreRow = {
  key: { kind: 'value', value: 'Compute' },
  amount: usd('150'),
  values,
  daily: {
    days_a: 28,
    days_b: 90,
    a: usd('3.57'),
    b: usd('1.67'),
    change: usd('-1.9'),
  },
  share: '1',
  spark: undefined,
  split: { available: true, volume: usd('20'), price: usd('10'), new_or_removed: usd('20') },
};

function renderTable(comparable: boolean, columns = DEFAULT_EXPLORE_QUERY.columns) {
  return renderWithApp(
    <ExploreTable
      query={{ ...DEFAULT_EXPLORE_QUERY, columns }}
      costKind="actual"
      rows={[ROW]}
      period={SEPTEMBER}
      comparison={AUGUST}
      columns={columns}
      queryRef={null}
      comparable={comparable}
      dataEnd={undefined}
    />,
  );
}

test('shows the arrow and the color of a large change when the periods compare', async () => {
  const { container } = renderTable(true);
  await screen.findByText('Compute');
  expect(container.textContent).toContain('▲');
  expect(container.querySelector('.up')).not.toBeNull();
});

test('shows no arrows and no colors when the periods do not compare', async () => {
  const { container } = renderTable(false);
  await screen.findByText('Compute');
  expect(container.textContent).not.toContain('▲');
  expect(container.querySelector('.up')).toBeNull();
});

test('adds the "New or removed" part next to usage and price, so the three add up to the change', async () => {
  renderTable(true, { dailyAverage: false, usage: true, price: true });
  const table = await screen.findByRole('table');
  const headers = within(table).getAllByRole('columnheader').map((cell) => cell.textContent);
  expect(headers).toContain('New or removed');
  const cells = within(table).getAllByRole('row')[1]?.querySelectorAll('td') ?? [];
  const texts = [...cells].map((cell) => cell.textContent);
  expect(texts).toEqual(expect.arrayContaining(['+20.00 USD', '+10.00 USD']));
  expect(texts.filter((text) => text === '+20.00 USD')).toHaveLength(2);
});

test('with unequal coverage, adds the change each day with data, and leaves out the usage and price split', async () => {
  renderTable(false, { dailyAverage: true, usage: true, price: true });
  const table = await screen.findByRole('table');
  const headers = within(table)
    .getAllByRole('columnheader')
    .map((cell) => cell.textContent);
  expect(headers).toContain('Change each day with data');
  expect(headers).not.toContain('Usage effect');
  expect(headers).not.toContain('New or removed');
  const texts = [...(within(table).getAllByRole('row')[1]?.querySelectorAll('td') ?? [])].map((cell) => cell.textContent);
  // The daily average is over the days with data, not over all days of the period.
  expect(texts).toEqual(expect.arrayContaining(['−1.90 USD', '1.67 USD']));
});
