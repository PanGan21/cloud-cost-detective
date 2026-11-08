import { cleanup, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test, vi } from 'vitest';
import { api } from '../api/endpoints.ts';
import { encodeRecordsTarget, type SamplesTarget } from '../state/records.ts';
import { renderWithApp } from '../test/render.tsx';
import { RecordsDrawer } from './RecordsDrawer.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const request = { resource: 'i-web-2', metric: 'cpu_utilization_pct', period: { from: '2026-09-09', to: '2026-10-08' }, limit: 100 };
const samples: SamplesTarget = { kind: 'metric_samples', title: 'CPU p95, last 30 days', context: ['Server i-web-2 may be idle'], request };

test('"See samples" lists the samples with their time, metric, value, and source row, with a CSV download', async () => {
  const list = vi.spyOn(api, 'metricSamples').mockResolvedValue({
    query_ref: { function: 'metric_samples', params: {} },
    total_count: 1,
    samples: [
      {
        ts: '2026-10-08T09:00:00Z',
        alias: 'i-web-2:9100',
        metric_name: 'cpu_utilization_pct',
        value: 3.5,
        labels: {},
        import_id: 'imp-3',
        unit: 'percent',
        source_file: 'metrics-sep.csv',
        source_row: 12,
      },
    ],
  });
  const download = vi.spyOn(api, 'downloadMetricSamples').mockResolvedValue('metric-samples.csv');
  renderWithApp(<RecordsDrawer />, { path: `/?records=${encodeRecordsTarget(samples)}` });
  const drawer = await screen.findByRole('dialog', { name: 'CPU p95, last 30 days' });
  expect(await within(drawer).findByText('1 metric sample')).toBeDefined();
  expect(list).toHaveBeenCalledWith(request);
  const row = within(drawer).getAllByRole('row')[1];
  // The times are UTC, the same as the hours and days of the rules. The file name shows once, under the table.
  expect(Array.from(row?.children ?? [], (cell) => cell.textContent)).toEqual(['Oct 8, 9:00 AM UTC', '3.5\u00a0%', '12']);
  expect(within(drawer).getByText('Source: metrics-sep.csv')).toBeDefined();
  await userEvent.click(within(drawer).getByRole('button', { name: 'Download CSV' }));
  expect(download).toHaveBeenCalledWith(request);
});

test('the memory samples of a Kubernetes workload show in GiB, the same as the evidence', async () => {
  const memory = { ...request, resource: 'prod-eks/shop/deployment/checkout', metric: 'k8s_memory_request_bytes' };
  vi.spyOn(api, 'metricSamples').mockResolvedValue({
    query_ref: { function: 'metric_samples', params: {} },
    total_count: 1,
    samples: [
      {
        ts: '2026-10-08T09:00:00Z',
        alias: 'checkout',
        metric_name: 'k8s_memory_request_bytes',
        value: 10737418240,
        labels: {},
        import_id: 'imp-3',
        unit: 'bytes',
        source_file: 'k8s.csv',
        source_row: 12,
      },
    ],
  });
  const target: SamplesTarget = { ...samples, title: 'Memory request, last 7 days', request: memory };
  renderWithApp(<RecordsDrawer />, { path: `/?records=${encodeRecordsTarget(target)}` });
  const drawer = await screen.findByRole('dialog', { name: 'Memory request, last 7 days' });
  expect(await within(drawer).findByText(/^10\sGiB$/)).toBeDefined();
});

test('"See record" shows the inventory records with their file and row', async () => {
  vi.spyOn(api, 'inventoryRecords').mockResolvedValue({
    query_ref: { function: 'inventory_records', params: {} },
    records: [
      {
        alias: 'vol-orphan-1',
        observed_at: '2026-10-03T00:00:00Z',
        resource_type: 'volume',
        state: 'available',
        size_bytes: 107374182400,
        labels: {},
        import_id: 'imp-4',
        source_file: 'inventory-oct.csv',
        source_row: 4,
      },
    ],
  });
  const target: SamplesTarget = { kind: 'inventory_records', title: 'Attachment', context: ['Volume vol-orphan-1 is not attached'], resource: 'vol-orphan-1' };
  renderWithApp(<RecordsDrawer />, { path: `/?records=${encodeRecordsTarget(target)}` });
  const drawer = await screen.findByRole('dialog', { name: 'Attachment' });
  expect(await within(drawer).findByText('vol-orphan-1')).toBeDefined();
  expect(within(drawer).getByText('Not attached')).toBeDefined();
  expect(within(drawer).getByText('Not known')).toBeDefined();
  expect(within(drawer).getByText('inventory-oct.csv, row 4')).toBeDefined();
  // A size shows with a decimal unit, and the observation shows its date.
  expect(within(drawer).getByText(/^107\.4\sGB$/)).toBeDefined();
  expect(within(drawer).getByText('Oct 3, 2026')).toBeDefined();
  expect(within(drawer).queryByRole('button', { name: 'Download CSV' })).toBeNull();
});

test('a failed request says what went wrong in the drawer', async () => {
  vi.spyOn(api, 'metricSamples').mockRejectedValue(new Error('boom'));
  renderWithApp(<RecordsDrawer />, { path: `/?records=${encodeRecordsTarget(samples)}` });
  const drawer = await screen.findByRole('dialog', { name: 'CPU p95, last 30 days' });
  expect(await within(drawer).findByRole('alert')).toBeDefined();
});
