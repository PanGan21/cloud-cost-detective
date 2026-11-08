import { cleanup, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { FindingDetail, QueryRef } from '../../api/types.ts';
import { findingsCoverage, retentionDetail, spikeRule } from '../../test/findings.ts';
import { renderWithApp } from '../../test/render.tsx';
import { FindingDetailScreen } from './FindingDetailScreen.tsx';

const request = { resource: 'i-web-2', metric: 'cpu_utilization_pct', period: { from: '2026-09-09', to: '2026-10-08' } };
const chart: QueryRef = { function: 'metric_daily', params: request };
const oversized: FindingDetail = {
  ...retentionDetail,
  key: 'optimize.oversized.abc',
  rule_id: 'optimize.oversized',
  title: 'Instance i-web-2 may be oversized',
  observation: { ...retentionDetail.observation, chart, chart_limit: { number: '40', unit: '%' } },
};
const points = [
  { date: '2026-10-07', p95: 18, max: 35.5, average: 12, samples: 24 },
  { date: '2026-10-08', p95: 21.25, max: 44, average: 14, samples: 1440 },
];

beforeEach(() => {
  vi.spyOn(api, 'coverage').mockResolvedValue(findingsCoverage);
  vi.spyOn(api, 'finding').mockResolvedValue(oversized);
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule] });
  vi.spyOn(api, 'suppressions').mockResolvedValue({ suppressions: [] });
  vi.spyOn(api, 'analysisRuns').mockResolvedValue({ runs: [] });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test('an optimization finding charts the daily p95 and maximum with the limit of the rule, from zero', async () => {
  const daily = vi.spyOn(api, 'metricDaily').mockResolvedValue({ query_ref: chart, kind: 'levels', unit: 'percent', points });
  renderWithApp(<FindingDetailScreen />, { path: `/findings/${oversized.key}` });
  const figure = await screen.findByRole('figure', { name: 'CPU use each day' });
  expect(daily).toHaveBeenCalledWith(request);
  expect(within(figure).getByText(/^Limit of the rule, 40\s%$/)).toBeDefined();
  expect(within(figure).getByText(/The dashed line shows the limit of the rule, 40.%\./)).toBeDefined();
  expect(figure.querySelectorAll('polyline')).toHaveLength(2);
  // The scale shows its top and zero. The table gives percents with one decimal.
  expect(within(figure).getByText(/^0\s%$/)).toBeDefined();

  await userEvent.click(within(figure).getByRole('button', { name: 'Show as table' }));
  const rows = within(figure).getAllByRole('row').slice(1);
  expect(Array.from(rows[1]?.children ?? [], (cell) => cell.textContent)).toEqual(['Oct 8', '21.2 %', '44.0 %', '1,440']);
});

test('the CPU use of a Kubernetes workload has a plain name, its line is the CPU p95 limit, and 1 core is singular', async () => {
  const k8s = { resource: 'prod-eks/shop/deployment/checkout', metric: 'k8s_cpu_usage_cores', period: request.period };
  const k8sChart: QueryRef = { function: 'metric_daily', params: k8s };
  vi.spyOn(api, 'finding').mockResolvedValue({ ...oversized, observation: { ...oversized.observation, chart: k8sChart, chart_limit: { number: '2', unit: 'cores' } } });
  const cores = [
    { date: '2026-10-07', p95: 1, max: 1.2, average: 0.6, samples: 24 },
    { date: '2026-10-08', p95: 0.9, max: 1.4, average: 0.6, samples: 24 },
  ];
  vi.spyOn(api, 'metricDaily').mockResolvedValue({ query_ref: k8sChart, kind: 'levels', unit: 'cores', points: cores });
  renderWithApp(<FindingDetailScreen />, { path: `/findings/${oversized.key}` });
  const figure = await screen.findByRole('figure', { name: 'CPU use each day' });
  // The line has the name of the CPU limit, so it does not look like the limit of a memory finding.
  expect(within(figure).getByText(/^CPU p95 limit, 2\scores$/)).toBeDefined();
  expect(within(figure).getByText(/The dashed line shows the CPU p95 limit, 2.cores\./)).toBeDefined();
  // The scale has a middle value too, so small values are easy to read.
  expect(within(figure).getByText(/^1\score$/)).toBeDefined();
  await userEvent.click(within(figure).getByRole('button', { name: 'Show as table' }));
  const rows = within(figure).getAllByRole('row').slice(1);
  expect(Array.from(rows[0]?.children ?? [], (cell) => cell.textContent)).toEqual(['Oct 7', '1\u00a0core', '1.2\u00a0cores', '24']);
});

test('the stored size shows one line, the size of each day, with no limit and a decimal unit', async () => {
  const stored: QueryRef = { function: 'metric_daily', params: { ...request, metric: 'storage_used_bytes' } };
  vi.spyOn(api, 'finding').mockResolvedValue({ ...oversized, observation: { ...retentionDetail.observation, chart: stored } });
  vi.spyOn(api, 'metricDaily').mockResolvedValue({
    query_ref: chart,
    kind: 'levels',
    unit: 'bytes',
    points: [{ date: '2026-10-08', p95: 5_100_000_000_000, max: 5_200_000_000_000, average: 5_000_000_000_000, samples: 24 }],
  });
  renderWithApp(<FindingDetailScreen />, { path: `/findings/${oversized.key}` });
  const figure = await screen.findByRole('figure', { name: 'Stored size each day' });
  expect(within(figure).queryByText(/Limit of the rule/)).toBeNull();
  expect(within(figure).queryByText('Daily maximum')).toBeNull();
  expect(figure.querySelectorAll('polyline')).toHaveLength(1);
  await userEvent.click(within(figure).getByRole('button', { name: 'Show as table' }));
  expect(within(figure).getAllByRole('columnheader').map((cell) => cell.textContent)).toEqual(['Day', 'Stored size', 'Samples']);
  expect(within(figure).getByText(/^5\.0\sTB$/)).toBeDefined();
});

test('while the chart loads, its place keeps the height of a chart, and a metric with no samples says so', async () => {
  let answer: (value: Awaited<ReturnType<typeof api.metricDaily>>) => void = () => undefined;
  vi.spyOn(api, 'metricDaily').mockReturnValue(
    new Promise((resolve) => {
      answer = resolve;
    }),
  );
  const { container } = renderWithApp(<FindingDetailScreen />, { path: `/findings/${oversized.key}` });
  await screen.findByRole('heading', { name: 'What we saw' });
  expect(container.querySelector('[class*="chartLoading"]')).not.toBeNull();
  answer({ query_ref: chart, kind: 'levels', unit: 'percent', points: [] });
  expect(await screen.findByText('No samples in this period.')).toBeDefined();
});

test('a count shows its total of each day, and the idle GPU rule its idle share with the limit', async () => {
  const daily = vi.spyOn(api, 'metricDaily').mockResolvedValue({
    query_ref: chart,
    kind: 'total',
    unit: 'tokens',
    points: [{ date: '2026-10-08', total: 1200, samples: 24 }],
  });
  renderWithApp(<FindingDetailScreen />, { path: `/findings/${oversized.key}` });
  let figure = await screen.findByRole('figure');
  expect(within(figure).getByText('Total of the day')).toBeDefined();
  expect(figure.querySelectorAll('polyline')).toHaveLength(1);
  cleanup();

  const idle: QueryRef = { function: 'metric_daily', params: { ...request, metric: 'gpu_utilization_pct', idle_below: '10' } };
  vi.spyOn(api, 'finding').mockResolvedValue({ ...oversized, observation: { ...oversized.observation, chart: idle, chart_limit: { number: '30', unit: '%' } } });
  daily.mockResolvedValue({ query_ref: idle, kind: 'idle_share', unit: 'percent', points: [{ date: '2026-10-08', idle_share: '50', samples: 24 }] });
  renderWithApp(<FindingDetailScreen />, { path: `/findings/${oversized.key}` });
  figure = await screen.findByRole('figure', { name: 'Idle hours each day' });
  expect(daily).toHaveBeenLastCalledWith({ ...request, metric: 'gpu_utilization_pct', idle_below: '10' });
  expect(within(figure).getByText('Idle share of the hours')).toBeDefined();
  expect(within(figure).getByText(/^Limit of the rule, 30\s%$/)).toBeDefined();
});
