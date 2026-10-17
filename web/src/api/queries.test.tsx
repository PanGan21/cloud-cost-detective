import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import { ApiError } from './client.ts';
import { createQueryClient, useConnectionProblem } from './queries.ts';

afterEach(cleanup);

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
