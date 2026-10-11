import { cleanup, screen } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import type { TrendPoint } from '../api/types.ts';
import { renderWithApp } from '../test/render.tsx';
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
