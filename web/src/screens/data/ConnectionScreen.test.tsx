import { cleanup, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { FetchImport } from '../../api/types.ts';
import { aBillingConnection, aConnection, aFetch, allConnectors, billingConnectors, untested } from '../../test/connections.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ConnectionScreen } from './ConnectionScreen.tsx';

const PATH = '/data/connections/c1';

beforeEach(() => {
  vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: allConnectors });
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

function cellsOf(row: HTMLElement | null): (string | null)[] {
  return Array.from(row?.children ?? [], (cell) => cell.textContent);
}

test('the page names the connection, its schedule, and its next fetch, and lists its fetches', async () => {
  vi.spyOn(api, 'connection').mockResolvedValue(aConnection({ next_fetch_at: '2026-11-08T10:00:00Z' }));
  vi.spyOn(api, 'connectionFetches').mockResolvedValue({
    fetches: [
      aFetch(),
      aFetch({
        id: 'f2',
        started_at: '2026-11-06T10:00:00Z',
        status: 'failed',
        imports: [],
        rows: {},
        error: { title: 'Fetch failed', detail: 'Nothing answers at 127.0.0.1:9090.', fix: 'Start the server, or start kubectl port-forward to it. Then test again.' },
      }),
      // The period ends at midnight, so its last UTC day is the day before.
      aFetch({ id: 'f3', started_at: '2026-11-05T10:00:00Z', period_from: '2026-11-04T00:00:00Z', period_to: '2026-11-05T00:00:00Z', imports: [], rows: {}, notes: [] }),
    ],
  });
  renderWithApp(<ConnectionScreen />, { path: PATH });
  expect(await screen.findByRole('heading', { level: 1, name: 'Prometheus' })).toBeDefined();
  const line = 'Prometheus at 127.0.0.1:9090. Every 24 hours. Next fetch Nov 8 at 10:00 AM.';
  expect(await screen.findByText((_, element) => element?.tagName === 'P' && element.textContent === line)).toBeDefined();
  const rows = await screen.findAllByRole('row');
  expect(cellsOf(rows[1] ?? null)).toEqual(['Nov 7, 10:00 AM', '86,400 samples', 'Nov 6 to Nov 7, 2026', 'Metrics']);
  expect(cellsOf(rows[2] ?? null)).toEqual([
    'Nov 6, 10:00 AM',
    'Failed: Nothing answers at 127.0.0.1:9090.Start the server, or start kubectl port-forward to it. Then test again.',
    '–',
    '–',
  ]);
  expect(cellsOf(rows[3] ?? null)[1]).toBe('No new data');
  expect(cellsOf(rows[3] ?? null)[2]).toBe('Nov 4, 2026');
  expect(screen.getByRole('link', { name: 'Metrics' }).getAttribute('href')).toBe('/data/imports/imp-1');
  expect(screen.getByRole('link', { name: 'Edit in Settings' }).getAttribute('href')).toBe('/settings#connection-c1-edit');
  expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
});

test('a fetch with no rows says No new data one time, also with the note of an earlier version', async () => {
  vi.spyOn(api, 'connection').mockResolvedValue(aConnection());
  vi.spyOn(api, 'connectionFetches').mockResolvedValue({ fetches: [aFetch({ imports: [], rows: {}, notes: ['No new data.', 'The server sent 3 samples with no value.'] })] });
  renderWithApp(<ConnectionScreen />, { path: PATH });
  const rows = await screen.findAllByRole('row');
  expect(cellsOf(rows[1] ?? null)[1]).toBe('No new dataThe server sent 3 samples with no value.');
});

test('while the page loads, it keeps the place of the name line and the table', async () => {
  vi.spyOn(api, 'connection').mockReturnValue(new Promise(() => undefined));
  vi.spyOn(api, 'connectionFetches').mockReturnValue(new Promise(() => undefined));
  renderWithApp(<ConnectionScreen />, { path: PATH });
  expect(await screen.findByText('Loading…')).toBeDefined();
  expect(document.querySelectorAll('li[aria-hidden], [aria-hidden="true"] li').length).toBeGreaterThan(0);
});

test('Fetch now is the primary action and says Fetching while the fetch runs', async () => {
  vi.spyOn(api, 'connection').mockResolvedValue(aConnection());
  vi.spyOn(api, 'connectionFetches').mockResolvedValue({ fetches: [aFetch()] });
  const job = { id: 'job-9', kind: 'connector_fetch' as const, status: 'queued' as const, progress: 0, message: '', created_at: '2026-11-07T12:00:00Z' };
  vi.spyOn(api, 'fetchConnection').mockResolvedValue({ job });
  vi.spyOn(api, 'job').mockResolvedValue(job);
  renderWithApp(<ConnectionScreen />, { path: PATH });
  const button = await screen.findByRole('button', { name: 'Fetch now' });
  expect(button.className).toContain('button-primary');
  await userEvent.click(button);
  expect((await screen.findByRole('button', { name: 'Fetching' })).getAttribute('aria-disabled')).toBe('true');
});

test('a full page of fetches has Show more, which asks for the next 20', async () => {
  vi.spyOn(api, 'connection').mockResolvedValue(aConnection());
  const list = vi
    .spyOn(api, 'connectionFetches')
    .mockResolvedValue({ fetches: Array.from({ length: 20 }, (_, index) => aFetch({ id: `f${String(index)}` })) });
  renderWithApp(<ConnectionScreen />, { path: PATH });
  await userEvent.click(await screen.findByRole('button', { name: 'Show more' }));
  expect(list).toHaveBeenLastCalledWith('c1', 40);
});

test('when Show more goes away after the last page, the focus goes to the first new row', async () => {
  vi.spyOn(api, 'connection').mockResolvedValue(aConnection());
  const page = (count: number) => Array.from({ length: count }, (_, index) => aFetch({ id: `f${String(index)}`, started_at: `2026-10-${String(index + 1).padStart(2, '0')}T10:00:00Z` }));
  vi.spyOn(api, 'connectionFetches').mockImplementation((_, limit) => Promise.resolve({ fetches: page(limit === 20 ? 20 : 25) }));
  renderWithApp(<ConnectionScreen />, { path: PATH });
  await userEvent.click(await screen.findByRole('button', { name: 'Show more' }));
  await waitFor(() => {
    expect(screen.queryByRole('button', { name: 'Show more' })).toBeNull();
  });
  await waitFor(() => {
    expect(document.activeElement?.textContent).toBe('Oct 21, 10:00 AM');
  });
});

test('with no fetches, the page says when the first fetch starts and links to the test', async () => {
  vi.spyOn(api, 'connection').mockResolvedValue(aConnection());
  vi.spyOn(api, 'connectionFetches').mockResolvedValue({ fetches: [] });
  renderWithApp(<ConnectionScreen />, { path: PATH });
  expect(await screen.findByText(/^No fetches yet\. The first fetch starts after a test passes\./)).toBeDefined();
  expect(screen.getByRole('link', { name: 'Test it in Settings' }).getAttribute('href')).toBe('/settings#connection-c1');
});

test('a connection that is not ready says how to make it ready, as the Data screen does', async () => {
  vi.spyOn(api, 'connection').mockResolvedValue(aConnection({ ready: false, tested_at: '2026-11-07T10:00:00Z', next_fetch_at: '2026-11-08T10:00:00Z' }));
  vi.spyOn(api, 'connectionFetches').mockResolvedValue({ fetches: [] });
  renderWithApp(<ConnectionScreen />, { path: PATH });
  const line = await screen.findByText(/The test failed\./);
  expect(line.textContent).toMatch(/The test failed\. Test it in Settings\.$/);
  expect(line.textContent).not.toContain('Next fetch');
  // The text with no fetches does not repeat the link of the name line.
  expect(await screen.findByText('No fetches yet. The first fetch starts after a test passes.')).toBeDefined();
  expect(screen.getAllByRole('link', { name: 'Test it in Settings' })).toHaveLength(1);
  cleanup();
  vi.spyOn(api, 'connection').mockResolvedValue(untested());
  renderWithApp(<ConnectionScreen />, { path: PATH });
  expect((await screen.findByText(/Not tested\./)).textContent).toMatch(/Not tested\. Test it in Settings\.$/);
});

test('an unknown or deleted connection says that it does not exist and links to Data', async () => {
  vi.spyOn(api, 'connection').mockRejectedValue(new ApiError('problem', 404, { type: 'about:blank', title: 'Not Found', status: 404, detail: 'No connection has this ID.' }));
  vi.spyOn(api, 'connectionFetches').mockResolvedValue({ fetches: [] });
  renderWithApp(<ConnectionScreen />, { path: PATH });
  expect(await screen.findByRole('heading', { name: 'This connection does not exist' })).toBeDefined();
  expect(screen.getByRole('link', { name: 'Open Data' }).getAttribute('href')).toBe('/data');
});

test('a billing connection says what it watches, and each import names its month', async () => {
  vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: billingConnectors });
  vi.spyOn(api, 'connection').mockResolvedValue(aBillingConnection());
  const month = (id: string, value: string, state: 'committed' | 'deleted'): FetchImport => ({
    id,
    kind: 'billing',
    source_name: `aws-billing-${value}`,
    state,
    problems: [],
    rows_new: 1,
    rows_duplicate: 0,
    rows_conflict: 0,
    rows_rejected: 0,
    month: value,
  });
  vi.spyOn(api, 'connectionFetches').mockResolvedValue({
    fetches: [
      aFetch({
        period_from: '2026-07-01T00:00:00Z',
        period_to: '2026-11-01T00:00:00Z',
        rows: { billing: 1_204_332 },
        imports: [month('m9', '2026-09', 'committed'), month('m10', '2026-10', 'committed'), month('m8', '2026-08', 'deleted')],
        notes: ['The fetch replaced September 2026 of the file billing-sep.csv. Totals changed by −1,204.10 USD.'],
      }),
    ],
  });
  renderWithApp(<ConnectionScreen />, { path: '/data/connections/b1' });
  const line = 'AWS billing export at s3://my-billing/billing/ccd-focus. Watches July to October 2026. Every 24 hours.';
  expect(await screen.findByText((_, element) => element?.tagName === 'P' && element.textContent === line)).toBeDefined();
  const rows = await screen.findAllByRole('row');
  expect(cellsOf(rows[1] ?? null).slice(1)).toEqual([
    '1,204,332 cost recordsThe fetch replaced September 2026 of the file billing-sep.csv. Totals changed by −1,204.10 USD.',
    'July to October 2026',
    'September 2026October 2026August 2026 Replaced by a later fetch',
  ]);
  expect(screen.getByRole('link', { name: 'September 2026' }).getAttribute('href')).toBe('/data/imports/m9');
  expect(screen.queryByRole('link', { name: /August 2026/ })).toBeNull();
});

test('a quick start counts daily totals', async () => {
  vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: billingConnectors });
  vi.spyOn(api, 'connection').mockResolvedValue(aBillingConnection({ connector: 'aws_cost_api', name: 'AWS cost totals', target: 'Cost Explorer, account 111122223333' }));
  vi.spyOn(api, 'connectionFetches').mockResolvedValue({ fetches: [aFetch({ rows: { billing: 2_340 }, imports: [] })] });
  renderWithApp(<ConnectionScreen />, { path: '/data/connections/b1' });
  expect(await screen.findByText('2,340 daily totals')).toBeDefined();
});
