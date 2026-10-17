import { QueryClient } from '@tanstack/react-query';
import { createMemoryHistory } from '@tanstack/react-router';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { App } from '../App.tsx';
import { createAppRouter } from '../router.tsx';

function answerAll(response: () => Promise<Response>) {
  vi.stubGlobal('fetch', vi.fn(response));
}

function problem(status: number, detail: string) {
  return () =>
    Promise.resolve(
      new Response(JSON.stringify({ type: 'about:blank', title: 'Problem', status, detail, fix: 'Fix it.' }), {
        status,
        headers: { 'Content-Type': 'application/problem+json' },
      }),
    );
}

function renderApp(path: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createAppRouter(createMemoryHistory({ initialEntries: [path] }));
  render(<App router={router} queryClient={queryClient} />);
  return { router, queryClient };
}

beforeEach(() => {
  vi.spyOn(navigator, 'language', 'get').mockReturnValue('en-US');
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

test('shows one page that says the link has expired when the server refuses the token', async () => {
  answerAll(problem(401, 'This link has expired.'));
  renderApp('/findings');
  expect(await screen.findByRole('heading', { level: 1, name: 'This link has expired' })).toBeDefined();
  expect(screen.getAllByText('Open the address that ccd start printed in the terminal.')).toHaveLength(1);
  expect(screen.queryByRole('navigation', { name: 'Main' })).toBeNull();
  expect(document.title).toBe('This link has expired – Cloud Cost Detective');
});

test('keeps the expired page after the failed queries leave the cache', async () => {
  answerAll(problem(401, 'This link has expired.'));
  const { queryClient } = renderApp('/');
  await screen.findByRole('heading', { level: 1, name: 'This link has expired' });
  act(() => {
    queryClient.clear();
  });
  expect(screen.getByRole('heading', { level: 1, name: 'This link has expired' })).toBeDefined();
  expect(screen.queryByRole('navigation', { name: 'Main' })).toBeNull();
});

test('says once, under the top bar, that the server does not answer', async () => {
  answerAll(() => Promise.reject(new TypeError('Failed to fetch')));
  renderApp('/');
  expect(await screen.findByRole('alert')).toBeDefined();
  await waitFor(() => {
    expect(screen.getAllByText('The tool cannot reach its local server.')).toHaveLength(1);
  });
  expect(screen.getByText('Start it again with ccd start, then open the address that it prints.')).toBeDefined();
});

test('names the screen in the page title', async () => {
  answerAll(problem(501, 'This endpoint is not available yet.'));
  const { router } = renderApp('/findings');
  await waitFor(() => {
    expect(document.title).toBe('Findings – Cloud Cost Detective');
  });
  await router.navigate({ to: '/settings' });
  await waitFor(() => {
    expect(document.title).toBe('Settings – Cloud Cost Detective');
  });
  await router.navigate({ to: '/nowhere' });
  await waitFor(() => {
    expect(document.title).toBe('This page does not exist – Cloud Cost Detective');
  });
});

test('moves focus to the content after a change of screen, not on the first load', async () => {
  answerAll(problem(501, 'This endpoint is not available yet.'));
  const { router } = renderApp('/findings');
  await screen.findAllByText('This endpoint is not available yet.');
  expect(document.activeElement).toBe(document.body);
  await router.navigate({ to: '/data' });
  await waitFor(() => {
    expect(document.activeElement?.id).toBe('main');
  });
});
