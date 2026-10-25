import { cleanup, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test } from 'vitest';
import { renderWithApp } from '../test/render.tsx';
import { BridgeChart, type BridgeRow } from './BridgeChart.tsx';

afterEach(cleanup);

const usd = (amount: string) => ({ amount, currency: 'USD' });

const ROWS: BridgeRow[] = [
  { id: 'start', type: 'total', label: 'August', amount: usd('3776.3'), costKind: 'actual' },
  {
    id: 'storage',
    type: 'change',
    label: 'Object Storage',
    amount: usd('612.4'),
    costKind: 'actual',
    split: { available: true, volume: usd('540.1'), price: usd('72.3'), new_or_removed: usd('0') },
  },
  {
    id: 'compute',
    type: 'change',
    label: 'Compute',
    amount: usd('120'),
    costKind: 'actual',
    split: {
      available: true,
      volume: usd('0'),
      price: usd('145'),
      new_or_removed: usd('0'),
      without_quantity: usd('-25'),
      without_quantity_reason: 'credits',
    },
  },
  {
    id: 'vector',
    type: 'change',
    label: 'Vector DB',
    amount: usd('100.8'),
    costKind: 'actual',
    split: { available: true, volume: usd('0'), price: usd('0'), new_or_removed: usd('100.8') },
  },
  {
    id: 'credits',
    type: 'change',
    label: 'Compute credits',
    amount: usd('-68.2'),
    costKind: 'actual',
    split: { available: false, reason: 'no_quantity' },
  },
  { id: 'rest', type: 'change', label: '11 other services', amount: usd('0'), costKind: 'actual' },
  { id: 'end', type: 'total', label: 'September', amount: usd('4320.5'), costKind: 'actual' },
];

function renderChart() {
  return renderWithApp(<BridgeChart caption="How August became September" summary="Summary" rows={ROWS} reveal={false} currentName="September" />);
}

test('shows the same values as a table, for screen readers and for copying', async () => {
  renderChart();
  await userEvent.click(await screen.findByRole('button', { name: 'Show as table' }));

  const table = screen.getByRole('table', { name: 'How August became September' });
  const rows = within(table).getAllByRole('row').slice(1);
  expect(rows.map((row) => Array.from(row.children, (cell) => cell.textContent))).toEqual([
    ['August', '3,776.30 USD', '–', '–', '–', '–'],
    ['Object Storage', '+612.40 USD', '+540.10 USD', '+72.30 USD', '0.00 USD', '–'],
    ['Compute', '+120.00 USD', '0.00 USD', '+145.00 USD', '0.00 USD', '−25.00 USDCredits have no usage quantity.'],
    ['Vector DB', '+100.80 USD', '0.00 USD', '0.00 USD', '+100.80 USD', '–'],
    ['Compute credits', '−68.20 USD', '–', '–', '–', '–'],
    ['11 other services', '0.00 USD', '–', '–', '–', '–'],
    ['September', '4,320.50 USD', '–', '–', '–', '–'],
  ]);

  await userEvent.click(screen.getByRole('button', { name: 'Show as chart' }));
  expect(screen.queryByRole('table')).toBeNull();
});

test('expands a row to show the usage and price split, or why it is not available', async () => {
  renderChart();
  await userEvent.click(await screen.findByRole('button', { name: 'Usage and price for Object Storage' }));
  const split = screen.getByText((_, element) => element?.tagName === 'P' && element.textContent === 'Usage +540.10 USD, price +72.30 USD');
  expect(split).toBeDefined();

  await userEvent.click(screen.getByRole('button', { name: 'Usage and price for Compute credits' }));
  expect(screen.getByText('No usage quantity in the file.')).toBeDefined();
});

test('splits the usage of a service with credits, and names the part without usage quantity and why', async () => {
  renderChart();
  await userEvent.click(await screen.findByRole('button', { name: 'Usage and price for Compute' }));
  expect(
    screen.getByText(
      (_, element) =>
        element?.tagName === 'P' &&
        element.textContent === 'Usage 0.00 USD, price +145.00 USD Without usage quantity: −25.00 USD. Credits have no usage quantity.',
    ),
  ).toBeDefined();
});

test('says that a row with only new items is new in the later period', async () => {
  renderChart();
  await userEvent.click(await screen.findByRole('button', { name: 'Usage and price for Vector DB' }));
  expect(screen.getByText((_, element) => element?.tagName === 'P' && element.textContent === 'New in September: +100.80 USD')).toBeDefined();
});

test('marks increases and decreases with a sign, not with color alone', async () => {
  renderChart();
  expect(await screen.findByText('+612.40 USD')).toBeDefined();
  expect(screen.getByText('−68.20 USD')).toBeDefined();
});

test('starts the scale near the totals when the changes are small, and says so', async () => {
  renderChart();
  expect(await screen.findByText('The bars do not start at zero, so the changes are easier to see.')).toBeDefined();
});

test('keeps the scale at zero when the changes are large', async () => {
  const large: BridgeRow[] = [
    { id: 'start', type: 'total', label: 'August', amount: usd('100'), costKind: 'actual' },
    { id: 'jump', type: 'change', label: 'Compute', amount: usd('400'), costKind: 'actual' },
    { id: 'end', type: 'total', label: 'September', amount: usd('500'), costKind: 'actual' },
  ];
  renderWithApp(<BridgeChart caption="How August became September" summary="Summary" rows={large} reveal={false} />);
  expect(await screen.findByText('Compute')).toBeDefined();
  expect(screen.queryByText('The bars do not start at zero, so the changes are easier to see.')).toBeNull();
});

test('names the chart with a section heading', async () => {
  renderChart();
  const heading = await screen.findByRole('heading', { level: 2, name: 'How August became September' });
  expect(screen.getByRole('figure', { name: 'How August became September' }).contains(heading)).toBe(true);
});

test('keeps "Show as table" in one place, with or without the zoom note', async () => {
  const zoomed = ROWS.map((row) => (row.id === 'end' ? { ...row, amount: usd('3800') } : row));
  const first = renderChart();
  const plain = (await screen.findByRole('button', { name: 'Show as table' })).parentElement?.firstElementChild?.textContent;
  first.unmount();
  renderWithApp(<BridgeChart caption="Zoomed" summary="Summary" rows={zoomed} reveal={false} />);
  const button = await screen.findByRole('button', { name: 'Show as table' });
  expect(screen.getByText('The bars do not start at zero, so the changes are easier to see.')).toBeDefined();
  expect(button.parentElement?.firstElementChild).toBe(button);
  expect(plain).toBe('Show as table');
});

test('marks only the rows that a finding explains, not simply the largest change', async () => {
  const rows = ROWS.map((row) =>
    row.id === 'credits'
      ? {
          ...row,
          finding: {
            href: '/findings/a.b.0000000000000000',
            title: 'Credits ended',
          },
        }
      : row,
  );
  const { container } = renderWithApp(<BridgeChart caption="How August became September" summary="Summary" rows={rows} reveal={false} />);
  await screen.findByText('Compute credits');
  const marked = [...container.querySelectorAll('[class*="marker"]')].map((element) => element.textContent);
  expect(marked).toEqual(['Compute credits']);
});

test('draws no bar for a change of zero', async () => {
  const { container } = renderChart();
  await screen.findByText('11 other services');
  // Two totals and four changes have bars. The change of zero has none.
  expect(container.querySelectorAll('[class*="bar"][style*="width"]')).toHaveLength(6);
});

test('mutes the up and down colors and shows the note before the bars when the totals do not compare', async () => {
  const { container } = renderWithApp(
    <BridgeChart
      caption="How June became July"
      summary="Summary"
      rows={ROWS}
      reveal={false}
      muted
      note={<p>June has data on 18 of 30 days.</p>}
    />,
  );
  const note = await screen.findByText('June has data on 18 of 30 days.');
  const firstRow = screen.getByText('August');
  expect(note.compareDocumentPosition(firstRow) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(container.querySelector('[class*="increase"], [class*="decrease"]')).toBeNull();
  expect(container.querySelectorAll('[class*="neutral"]')).toHaveLength(4);
});
