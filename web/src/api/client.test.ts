import { afterEach, expect, test, vi } from 'vitest';
import { ApiError, apiJson } from './client.ts';

afterEach(() => {
  vi.unstubAllGlobals();
});

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

const problem = (status: number) => ({ type: 'about:blank', title: 'Problem', status, detail: `Status ${String(status)}.` });

test.each([
  ['a network failure', () => Promise.reject(new TypeError('Failed to fetch'))],
  ['a 500', () => Promise.resolve(json(500, problem(500)))],
])('after %s of the first request, the later requests still go', async (_, first) => {
  const fetchMock = vi.fn(first);
  fetchMock.mockImplementation(() => Promise.resolve(json(200, { ok: true })));
  fetchMock.mockImplementationOnce(first);
  vi.stubGlobal('fetch', fetchMock);
  const results = await Promise.allSettled([apiJson('GET', '/settings'), apiJson('GET', '/workspace'), apiJson('GET', '/coverage')]);
  expect(results[0].status).toBe('rejected');
  expect(results.slice(1).map((result) => result.status)).toEqual(['fulfilled', 'fulfilled']);
  expect(fetchMock).toHaveBeenCalledTimes(3);
});

test('after a 401 of the first request, no later request goes to the server', async () => {
  const fetchMock = vi.fn(() => Promise.resolve(json(401, problem(401))));
  vi.stubGlobal('fetch', fetchMock);
  const results = await Promise.allSettled([apiJson('GET', '/settings'), apiJson('GET', '/workspace')]);
  expect(results.map((result) => result.status === 'rejected' && result.reason instanceof ApiError && result.reason.status)).toEqual([401, 401]);
  await expect(apiJson('GET', '/coverage')).rejects.toBeInstanceOf(ApiError);
  expect(fetchMock).toHaveBeenCalledTimes(1);
});
