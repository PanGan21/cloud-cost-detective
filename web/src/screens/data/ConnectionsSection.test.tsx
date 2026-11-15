import { cleanup, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { Job } from '../../api/types.ts';
import { aBillingConnection, aConnection, billingConnectors, lastFetch, untested } from '../../test/connections.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ConnectionsSection } from './ConnectionsSection.tsx';

const NOW = new Date('2026-11-07T12:00:00Z');

function fetchJob(patch: Partial<Job> = {}): Job {
  return { id: 'job-9', kind: 'connector_fetch', status: 'running', progress: 20, message: 'Reading Prometheus: day 12 of 60', created_at: '2026-11-07T12:00:00Z', ...patch };
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] });
  vi.setSystemTime(NOW);
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

function rowOf(name: string): HTMLElement {
  const row = screen.getByRole('rowheader', { name }).closest('tr');
  if (row === null) throw new Error(`No row for ${name}.`);
  return row;
}

test('with no connections, the section says what a connection does and links to Settings', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  renderWithApp(<ConnectionsSection />);
  expect(await screen.findByText(/^No connections yet\. A connection fetches billing data, metrics, inventory, or allocated cost with no files\./)).toBeDefined();
  expect(screen.getByRole('link', { name: 'Add connection' }).getAttribute('href')).toBe('/settings#connections');
});

test('each row shows the place, the last fetch, and the next fetch, sorted by name', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({
    connections: [
      aConnection({
        id: 'c2',
        connector: 'opencost',
        name: 'OpenCost',
        target: '127.0.0.1:9003',
        last_fetch: lastFetch({
          status: 'failed',
          started_at: '2026-11-07T10:58:00Z',
          finished_at: '2026-11-07T11:00:00Z',
          error: { title: 'Fetch failed', detail: 'Nothing answers at 127.0.0.1:9003.', fix: 'Start the server.' },
        }),
      }),
      aConnection({
        last_fetch: lastFetch({ status: 'succeeded', started_at: '2026-11-07T10:00:00Z', finished_at: '2026-11-07T10:00:30Z', rows: { metrics: 86_400 } }),
        next_fetch_at: '2026-11-07T14:00:00Z',
      }),
    ],
  });
  renderWithApp(<ConnectionsSection />);
  await screen.findByRole('rowheader', { name: 'OpenCost' });
  expect(screen.getAllByRole('rowheader').map((cell) => cell.textContent)).toEqual(['OpenCost', 'Prometheus']);
  expect(rowOf('Prometheus').textContent).toContain('127.0.0.1:9090Fetched 1 hour ago: 86,400 samplesNext fetch at 2:00 PM');
  expect(rowOf('OpenCost').textContent).toContain('Failed 1 hour ago: Nothing answers at 127.0.0.1:9003.');
  expect(screen.getByRole('link', { name: 'Prometheus' }).getAttribute('href')).toBe('/data/connections/c1');
  expect(within(rowOf('Prometheus')).getByRole('button', { name: 'Fetch now from Prometheus' })).toBeDefined();
});

test('a connection that is not ready links to its test and still has Fetch now', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [untested()] });
  renderWithApp(<ConnectionsSection />);
  await screen.findByRole('rowheader', { name: 'Prometheus' });
  expect(rowOf('Prometheus').textContent).toContain('Not tested. Test it in Settings.');
  expect(screen.getByRole('link', { name: 'Test it in Settings' }).getAttribute('href')).toBe('/settings#connection-c1');
  expect(within(rowOf('Prometheus')).getByRole('button', { name: 'Fetch now from Prometheus' })).toBeDefined();
});

test('a connection whose test failed says so and still has Fetch now', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aConnection({ ready: false, tested_at: '2026-11-07T11:00:00Z' })] });
  renderWithApp(<ConnectionsSection />);
  await screen.findByRole('rowheader', { name: 'Prometheus' });
  expect(rowOf('Prometheus').textContent).toContain('The test failed. Test it in Settings.');
  expect(within(rowOf('Prometheus')).getByRole('button', { name: 'Fetch now from Prometheus' })).toBeDefined();
});

test('a connection that is not ready keeps its status and shows the error of its failed fetch', async () => {
  const failed = lastFetch({
    status: 'failed',
    started_at: '2026-11-07T11:59:40Z',
    finished_at: '2026-11-07T11:59:50Z',
    error: { title: 'Fetch failed', detail: 'Nothing answers at 127.0.0.1:9090.', fix: 'Start the server.' },
  });
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [untested({ last_fetch: failed })] });
  renderWithApp(<ConnectionsSection />);
  await screen.findByRole('rowheader', { name: 'Prometheus' });
  expect(rowOf('Prometheus').textContent).toContain('Not tested. Test it in Settings.Failed just now: Nothing answers at 127.0.0.1:9090.');
});

test('a connection that this server cannot use says why and has no Fetch now', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({
    connections: [aConnection({ connector: 'docker', name: 'Docker', target: '/var/run/docker.sock', available: false, reason: 'Not available on Windows.' })],
  });
  renderWithApp(<ConnectionsSection />);
  await screen.findByRole('rowheader', { name: 'Docker' });
  expect(rowOf('Docker').textContent).toContain('Not available on Windows.');
  expect(screen.queryByRole('button', { name: /Fetch now/ })).toBeNull();
});

test('Fetch now starts a fetch, and the row shows the progress of the job while the button says Fetching', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aConnection()] });
  const start = vi.spyOn(api, 'fetchConnection').mockResolvedValue({ job: fetchJob() });
  vi.spyOn(api, 'job').mockResolvedValue(fetchJob());
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Fetch now from Prometheus' }));
  expect(start).toHaveBeenCalledWith('c1');
  const busy = await screen.findByRole('button', { name: 'Fetching from Prometheus' });
  expect(busy.getAttribute('aria-disabled')).toBe('true');
  expect(busy.textContent).toBe('Fetching');
  expect(await screen.findByText('Reading Prometheus: day 12 of 60')).toBeDefined();
  await userEvent.click(busy);
  expect(start).toHaveBeenCalledTimes(1);
});

test('after a fetch of the user ends, the row follows the next fetch that runs', async () => {
  const running = aConnection({ last_fetch: lastFetch({ status: 'running', job_id: 'job-2', started_at: '2026-11-07T11:59:00Z' }) });
  vi.spyOn(api, 'connections').mockResolvedValueOnce({ connections: [aConnection()] }).mockResolvedValue({ connections: [running] });
  vi.spyOn(api, 'fetchConnection').mockResolvedValue({ job: fetchJob({ id: 'job-1' }) });
  vi.spyOn(api, 'job').mockImplementation((id: string) =>
    Promise.resolve(id === 'job-1' ? fetchJob({ id, status: 'succeeded', progress: 100 }) : fetchJob({ id, message: 'Reading Prometheus: day 3 of 60' })),
  );
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Fetch now from Prometheus' }));
  expect(await screen.findByText('Reading Prometheus: day 3 of 60')).toBeDefined();
});

test('a fetch that the schedule started also shows as Fetching', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({
    connections: [aConnection({ last_fetch: lastFetch({ status: 'running', job_id: 'job-9', started_at: '2026-11-07T11:59:00Z' }) })],
  });
  vi.spyOn(api, 'job').mockResolvedValue(fetchJob());
  renderWithApp(<ConnectionsSection />);
  expect((await screen.findByRole('button', { name: 'Fetching from Prometheus' })).getAttribute('aria-disabled')).toBe('true');
});

test('the first fetch after a passed test shows as Fetching when it starts', async () => {
  const list = vi
    .spyOn(api, 'connections')
    .mockResolvedValueOnce({ connections: [aConnection({ next_fetch_at: '2026-11-07T12:00:00Z' })] })
    .mockResolvedValue({ connections: [aConnection({ last_fetch: lastFetch({ status: 'running', job_id: 'job-9', started_at: '2026-11-07T12:00:00Z' }) })] });
  vi.spyOn(api, 'job').mockResolvedValue(fetchJob());
  renderWithApp(<ConnectionsSection />);
  // The first fetch is due, so the row says Fetching at once. The list asks again until the fetch shows.
  expect(await screen.findByRole('button', { name: 'Fetching from Prometheus' })).toBeDefined();
  expect(await within(rowOf('Prometheus')).findByText('Reading Prometheus: day 12 of 60', {}, { timeout: 4000 })).toBeDefined();
  expect(list.mock.calls.length).toBeGreaterThan(1);
});

test('a fetch with no rows says No new data', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({
    connections: [aConnection({ last_fetch: lastFetch({ status: 'succeeded', started_at: '2026-11-07T11:59:00Z', finished_at: '2026-11-07T11:59:30Z', rows: {} }) })],
  });
  renderWithApp(<ConnectionsSection />);
  await screen.findByRole('rowheader', { name: 'Prometheus' });
  expect(rowOf('Prometheus').textContent).toContain('Fetched just now: No new data');
});

test('a fetch that ended less than one minute ago says just now', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({
    connections: [aConnection({ last_fetch: lastFetch({ status: 'succeeded', started_at: '2026-11-07T11:59:00Z', finished_at: '2026-11-07T11:59:30Z', rows: { metrics: 40 } }) })],
  });
  renderWithApp(<ConnectionsSection />);
  await screen.findByRole('rowheader', { name: 'Prometheus' });
  expect(rowOf('Prometheus').textContent).toContain('Fetched just now: 40 samples');
});

test('a billing connection counts cost records, a quick start counts daily totals, and a long place is cut', async () => {
  vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: billingConnectors });
  vi.spyOn(api, 'connections').mockResolvedValue({
    connections: [
      aBillingConnection({
        target: 's3://my-billing-exports-of-the-company/billing/ccd-focus',
        last_fetch: lastFetch({ finished_at: '2026-11-07T09:00:00Z', rows: { billing: 1_204_332 } }),
      }),
      aConnection({
        id: 'q1',
        connector: 'aws_cost_api',
        name: 'AWS cost totals',
        target: 'Cost Explorer, account 111122223333',
        last_fetch: lastFetch({ finished_at: '2026-11-07T09:00:00Z', rows: { billing: 2_340 } }),
      }),
    ],
  });
  renderWithApp(<ConnectionsSection />);
  expect(await screen.findByText('Fetched 3 hours ago: 1,204,332 cost records')).toBeDefined();
  expect(await screen.findByText('Fetched 3 hours ago: 2,340 daily totals')).toBeDefined();
  const place = within(rowOf('AWS billing')).getByTitle('s3://my-billing-exports-of-the-company/billing/ccd-focus');
  expect(place.textContent).toBe('s3://my-billing-exports-of-the-comp…');
});
