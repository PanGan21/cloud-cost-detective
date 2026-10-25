import { cleanup, fireEvent, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test, vi } from 'vitest';
import type { TrendPoint } from '../api/types.ts';
import { decodeRecordsTarget, recordsScope, type RecordsTarget } from '../state/records.ts';
import { firstValue, parseSearch } from '../state/url.ts';
import { renderWithApp } from '../test/render.tsx';
import { axisTicks, completeBuckets } from './chartNumber.ts';
import { TrendChart } from './TrendChart.tsx';

afterEach(cleanup);

function point(start: string, amount: string, provisional = false, end = start, dayCount = 1): TrendPoint {
  return { start, end, day_count: dayCount, provisional, amount: { amount, currency: 'USD' } };
}

const DAYS = [point('2026-10-08', '96.1'), point('2026-10-09', '120.4'), point('2026-10-10', '80', true)];

test('names the chart with a section heading', async () => {
  renderWithApp(
    <TrendChart
      caption="Daily cost, last 90 days"
      summary="Summary"
      costKind="actual"
      series={[{ id: 'total', label: 'Daily cost', points: DAYS }]}
      bucketLabel={(item) => item.start}
      records={() => undefined}
    />,
  );
  const heading = await screen.findByRole('heading', { level: 2, name: 'Daily cost, last 90 days' });
  expect(screen.getByRole('figure', { name: 'Daily cost, last 90 days' }).contains(heading)).toBe(true);
});

function target(item: TrendPoint): RecordsTarget {
  return {
    amount: item.amount,
    costKind: 'actual',
    context: ['Total', item.start],
    scope: recordsScope([], 'actual', item.amount),
    periods: [{ from: item.start, to: item.end }],
    measure: 'effective',
    tagValues: 'as_charged',
    ref: null,
  };
}

function renderDaily() {
  return renderWithApp(
    <TrendChart
      caption="Daily cost"
      summary="Summary"
      costKind="actual"
      series={[{ id: 'total', label: 'Daily cost', points: DAYS }]}
      bucketLabel={(item) => item.start}
      records={(_, item) => target(item)}
    />,
  );
}

test('shows the date and the amount of a bucket on hover, with "provisional" where it applies', async () => {
  const { container } = renderDaily();
  const bucket = await screen.findByRole('link', { name: '2026-10-10: 80.00 USD provisional' });
  fireEvent.mouseEnter(bucket);
  const tooltip = container.querySelector('[class*="tooltip"]');
  expect(tooltip?.textContent).toBe('2026-10-1080.00 USD provisional');
});

test('opens the records of a bucket, and the arrow keys move between buckets', async () => {
  const { router } = renderDaily();
  await userEvent.tab();
  expect(document.activeElement?.getAttribute('aria-label')).toBe('2026-10-10: 80.00 USD provisional');
  await userEvent.keyboard('{ArrowLeft}');
  expect(document.activeElement?.getAttribute('aria-label')).toBe('2026-10-09: 120.40 USD');
  await userEvent.keyboard('{Enter}');
  const encoded = firstValue(parseSearch(router.state.location.searchStr), 'records');
  const opened = encoded === undefined ? undefined : decodeRecordsTarget(encoded);
  expect(opened?.amount).toEqual({ amount: '120.4', currency: 'USD' });
  expect(opened?.periods).toEqual([{ from: '2026-10-09', to: '2026-10-09' }]);
});

test('labels the top of the scale with a round value above the highest bucket', async () => {
  renderDaily();
  expect(await screen.findByText('150 USD')).toBeDefined();
});

test('with stacked series, the top of the scale is above the tallest stack, not the tallest segment', async () => {
  const { container } = renderWithApp(
    <TrendChart
      caption="Cost by service"
      summary="Summary"
      costKind="actual"
      series={[
        { id: 'value:Compute', label: 'Compute', points: [point('2026-10-08', '50'), point('2026-10-09', '60')] },
        { id: 'value:DNS', label: 'DNS', points: [point('2026-10-08', '5'), point('2026-10-09', '15')] },
      ]}
      bucketLabel={(item) => item.start}
      records={() => undefined}
    />,
  );
  expect(await screen.findByText('80 USD')).toBeDefined();
  const tops = [...container.querySelectorAll('rect[fill]')].map((rect) => Number(rect.getAttribute('y')));
  expect(Math.min(...tops)).toBeGreaterThanOrEqual(0);
});

test('with several series the tooltip shows the bucket total and each series, and a click opens the records of a segment', async () => {
  const { container, router } = renderWithApp(
    <TrendChart
      caption="Cost by service"
      summary="Summary"
      costKind="actual"
      series={[
        { id: 'value:Compute', label: 'Compute', points: [point('2026-10-08', '50'), point('2026-10-09', '60')] },
        { id: 'other:', label: 'Other', points: [point('2026-10-08', '5'), point('2026-10-09', '6')] },
      ]}
      bucketLabel={(item) => item.start}
      records={(_, item) => target(item)}
    />,
  );
  await screen.findByText('Cost by service');
  expect(screen.queryAllByRole('link')).toEqual([]);
  const buckets = container.querySelectorAll('[class*="bucket"]');
  fireEvent.mouseEnter(buckets[buckets.length - 1] as Element);
  const bucket = buckets[buckets.length - 1] as HTMLElement;
  fireEvent.mouseEnter(bucket);
  expect(container.querySelector('[class*="tooltip"]')?.textContent).toBe('2026-10-09Total 66.00 USDCompute: 60.00 USDOther: 6.00 USD');
  // The scale ends at 80 USD. A click at 30 USD is in the Compute segment, which holds 0 to 60 USD.
  vi.spyOn(bucket, 'getBoundingClientRect').mockReturnValue(DOMRect.fromRect({ x: 0, y: 0, width: 10, height: 180 }));
  fireEvent.click(bucket, { clientY: 180 * (50 / 80) });
  const encoded = firstValue(parseSearch(router.state.location.searchStr), 'records');
  const opened = encoded === undefined ? undefined : decodeRecordsTarget(encoded);
  expect(opened?.amount).toEqual({ amount: '60', currency: 'USD' });
});

test('a zero bucket draws no bar and no outline, also when it is partial', async () => {
  const { container } = renderWithApp(
    <TrendChart
      caption="Cost by week"
      summary="Summary"
      costKind="actual"
      grain="week"
      series={[{ id: 'total', label: 'Total', points: [point('2026-10-05', '70', false, '2026-10-11', 7), point('2026-10-12', '0', false, '2026-10-12', 1)] }]}
      bucketLabel={(item) => item.start}
      records={() => undefined}
    />,
  );
  await screen.findByText('Cost by week');
  expect(container.querySelectorAll('svg rect[fill]')).toHaveLength(1);
  expect(container.querySelectorAll('svg line[class*="provisionalEdge"]')).toHaveLength(0);
});

test('marks short weeks as partial and says so in the legend', async () => {
  const weeks = [
    point('2026-07-11', '20', false, '2026-07-12', 2),
    point('2026-07-13', '70', false, '2026-07-19', 7),
    point('2026-07-20', '30', false, '2026-07-22', 3),
  ];
  renderWithApp(
    <TrendChart
      caption="Weekly cost"
      summary="Summary"
      costKind="actual"
      series={[{ id: 'total', label: 'Cost', points: weeks }]}
      bucketLabel={(item) => `${item.start} to ${item.end}`}
      records={(_, item) => target(item)}
    />,
  );
  expect(await screen.findByRole('link', { name: '2026-07-11 to 2026-07-12 (2 of 7 days): 20.00 USD' })).toBeDefined();
  expect(screen.getByRole('link', { name: '2026-07-13 to 2026-07-19: 70.00 USD' })).toBeDefined();
  expect(screen.getByRole('list', { name: 'Legend' }).textContent).toContain('Part of a week, or days that can still change');
});

test('a full month is not partial, a short month is', async () => {
  const months = [point('2026-06-13', '20', false, '2026-06-30', 18), point('2026-07-01', '70', false, '2026-07-31', 31)];
  renderWithApp(
    <TrendChart
      caption="Monthly cost"
      summary="Summary"
      costKind="actual"
      series={[{ id: 'total', label: 'Cost', points: months }]}
      bucketLabel={(item) => item.start}
      records={(_, item) => target(item)}
    />,
  );
  expect(await screen.findByRole('link', { name: '2026-06-13 (18 of 30 days): 20.00 USD' })).toBeDefined();
  expect(screen.getByRole('link', { name: '2026-07-01: 70.00 USD' })).toBeDefined();
  expect(screen.getByRole('list', { name: 'Legend' }).textContent).toContain('Part of a month');
});

test('a baseline shows as a dashed line labeled with its value, and the mark covers the full height', async () => {
  const { container } = renderWithApp(
    <TrendChart
      caption="Daily cost"
      summary="Summary"
      costKind="actual"
      series={[{ id: 'total', label: 'Cost', points: DAYS }]}
      bucketLabel={(item) => item.start}
      records={() => undefined}
      mark={{ period: { from: '2026-10-09', to: '2026-10-09' }, label: 'E1' }}
      baseline={{ amount: '90.5', currency: 'USD' }}
    />,
  );
  expect(await screen.findByText('Usual cost 90.50 USD')).toBeDefined();
  // The band spans the whole slot of the marked day, not only the space beside its bar.
  expect(container.querySelector('svg rect[x="10"][width="10"][y="0"][height="180"]')).not.toBeNull();
});

test('draws no scale label over a chart with only zero values', async () => {
  const { container } = renderWithApp(
    <TrendChart
      caption="Zero"
      summary="Summary"
      costKind="actual"
      series={[{ id: 'total', label: 'Cost', points: [point('2026-10-08', '0'), point('2026-10-09', '0')] }]}
      bucketLabel={(item) => item.start}
      records={() => undefined}
    />,
  );
  await screen.findByText('Zero');
  expect(container.querySelector('[class*="gridLabel"]')).toBeNull();
});

test('labels the bottom of the scale when the chart has only negative values', async () => {
  renderWithApp(
    <TrendChart
      caption="Credits"
      summary="Summary"
      costKind="actual"
      series={[{ id: 'total', label: 'Credits', points: [point('2026-10-08', '-25'), point('2026-10-09', '-10')] }]}
      bucketLabel={(item) => item.start}
      records={() => undefined}
    />,
  );
  expect(await screen.findByText('−25 USD')).toBeDefined();
});

test('labels the first and the last bucket, and evenly spaced buckets between them', () => {
  expect(axisTicks(90, 'day')).toEqual([0, 15, 30, 45, 60, 75, 89]);
  expect(axisTicks(5, 'week')).toEqual([0, 2, 4]);
  expect(axisTicks(31, 'day')).toEqual([0, 5, 10, 15, 20, 25, 30]);
  expect(axisTicks(30, 'day')).toEqual([0, 5, 10, 15, 20, 25, 29]);
  expect(axisTicks(2, 'month')).toEqual([0, 1]);
  expect(axisTicks(1, 'day')).toEqual([0]);
  expect(axisTicks(0, 'day')).toEqual([]);
});

test('a sparkline leaves out a short or provisional bucket at either end', () => {
  const weeks = [
    point('2026-09-03', '30', false, '2026-09-06', 4),
    point('2026-09-07', '70', false, '2026-09-13', 7),
    point('2026-09-14', '71', false, '2026-09-20', 7),
    point('2026-09-21', '72', false, '2026-09-27', 7),
    point('2026-09-28', '20', true, '2026-09-30', 3),
  ];
  expect(completeBuckets(weeks).map((item) => item.start)).toEqual(['2026-09-07', '2026-09-14', '2026-09-21']);
  expect(completeBuckets([point('2026-10-10', '5', true)])).toEqual([]);
});
