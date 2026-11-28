import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { ApiError } from './client.ts';
import { api } from './endpoints.ts';
import { createQueryClient, keys, useConnectionProblem, useNewAnalysisRuns } from './queries.ts';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const networkError = new ApiError('network', 0);

function Problem() {
  return <p>{useConnectionProblem() ?? 'none'}</p>;
}

function Watched({ fails }: { fails: { current: boolean } }) {
  useQuery({
    queryKey: ['watched'],
    queryFn: () => (fails.current ? Promise.reject(networkError) : Promise.resolve('ok')),
  });
  return null;
}

function renderWith(client: QueryClient, watched?: { current: boolean }) {
  return render(
    <QueryClientProvider client={client}>
      <Problem />
      {watched === undefined ? null : <Watched fails={watched} />}
    </QueryClientProvider>,
  );
}

test('a network error of a query that no screen shows is not a connection problem', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  await client.query({ queryKey: ['hidden'], queryFn: () => Promise.reject(networkError) }).catch(() => undefined);
  expect(client.getQueryState(['hidden'])?.status).toBe('error');
  renderWith(client);
  expect(screen.getByText('none')).toBeDefined();
});

test('the network problem ends when the shown query succeeds again', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const fails = { current: true };
  renderWith(client, fails);
  expect(await screen.findByText('network')).toBeDefined();
  fails.current = false;
  await act(() => client.refetchQueries({ queryKey: ['watched'] }));
  await waitFor(() => {
    expect(screen.getByText('none')).toBeDefined();
  });
});

test('a network failure gets one retry, and a Problem answer gets none', () => {
  const retry = createQueryClient().getDefaultOptions().queries?.retry;
  if (typeof retry !== 'function') throw new Error('The retry option is not a function.');
  const expired = new ApiError('problem', 401);
  expect([retry(0, networkError), retry(1, networkError), retry(0, expired)]).toEqual([true, false, false]);
});

function NewRuns() {
  useNewAnalysisRuns();
  return null;
}

test('the first answer about analysis runs fetches the findings again, so a run that ended at load shows', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const run = { id: 1, finished_at: '2026-11-28T10:00:00Z' } as unknown as Awaited<ReturnType<typeof api.analysisRuns>>['runs'][number];
  vi.spyOn(api, 'analysisRuns').mockResolvedValue({ runs: [run] });
  const invalidate = vi.spyOn(client, 'invalidateQueries');
  render(
    <QueryClientProvider client={client}>
      <NewRuns />
    </QueryClientProvider>,
  );
  await waitFor(() => {
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['findings'] });
  });
});

test('the end of the last active job asks for the latest analysis run at once', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const job = { id: 'j1', status: 'running' } as unknown as Awaited<ReturnType<typeof api.jobs>>['jobs'][number];
  const jobs = vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [job] });
  const runs = vi.spyOn(api, 'analysisRuns').mockResolvedValue({ runs: [] });
  render(
    <QueryClientProvider client={client}>
      <NewRuns />
    </QueryClientProvider>,
  );
  await waitFor(() => {
    expect(runs).toHaveBeenCalledTimes(1);
  });
  await waitFor(() => {
    expect(client.getQueryData(keys.activeJobs)).toEqual({ jobs: [job] });
  });
  jobs.mockResolvedValue({ jobs: [] });
  await act(() => client.refetchQueries({ queryKey: keys.activeJobs }));
  await waitFor(() => {
    expect(runs).toHaveBeenCalledTimes(2);
  });
});
