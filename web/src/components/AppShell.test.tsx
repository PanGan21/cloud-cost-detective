import { focusManager, QueryClient } from '@tanstack/react-query';
import { createMemoryHistory } from '@tanstack/react-router';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import userEvent from '@testing-library/user-event';
import { ApiError } from '../api/client.ts';
import { App } from '../App.tsx';
import { createAppRouter } from '../router.tsx';
import { ScreenError } from '../screens/ScreenError.tsx';
import { renderWithApp } from '../test/render.tsx';
import { restoreReturnPath } from './returnPath.ts';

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
  answerAll(problem(401, 'No access to this app.'));
  renderApp('/findings');
  expect(
    await screen.findByRole('heading', {
      level: 1,
      name: 'No access to this app',
    }),
  ).toBeDefined();
  expect(screen.getAllByText('Open this app from the address that ccd start printed.')).toHaveLength(1);
  expect(screen.queryByRole('navigation', { name: 'Main' })).toBeNull();
  expect(document.title).toBe('No access to this app – Cloud Cost Detective');
});

test('a refused token stops the requests, and no query asks again', async () => {
  answerAll(problem(401, 'No access to this app.'));
  renderApp('/');
  await screen.findByRole('heading', { level: 1, name: 'No access to this app' });
  // The first request checks the token. Its 401 stops all other requests.
  const calls = () => vi.mocked(fetch).mock.calls.map(([url]) => (url instanceof Request ? url.url : url.toString()));
  expect(calls()).toEqual(['/api/v1/settings']);
  // The workspace refetches when the window gets focus again.
  act(() => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
  });
  await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
  expect(calls()).toHaveLength(1);
  focusManager.setFocused(undefined);
});

test('keeps the expired page after the failed queries leave the cache', async () => {
  answerAll(problem(401, 'No access to this app.'));
  const { queryClient } = renderApp('/');
  await screen.findByRole('heading', { level: 1, name: 'No access to this app' });
  act(() => {
    queryClient.clear();
  });
  expect(screen.getByRole('heading', { level: 1, name: 'No access to this app' })).toBeDefined();
  expect(screen.queryByRole('navigation', { name: 'Main' })).toBeNull();
});

test('says once, under the top bar, that the server does not answer', async () => {
  answerAll(() => Promise.reject(new TypeError('Failed to fetch')));
  renderApp('/');
  expect(await screen.findByRole('alert')).toBeDefined();
  await waitFor(() => {
    expect(screen.getAllByText('The tool cannot reach its local server.')).toHaveLength(1);
  });
  expect(screen.getByText(/Start it again with ccd start, then open the address that it prints\./)).toBeDefined();
  // The page keeps room for the message, so a focused control does not scroll under it.
  expect(document.documentElement.style.getPropertyValue('--connection-height')).toMatch(/px$/);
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
  // The first part of the path names a screen, but the route does not exist.
  await router.navigate({ to: '/data/resources' });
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

test('focus in the old screen moves to the content when the new screen shows, not to the body', async () => {
  answerAll(problem(501, 'This endpoint is not available yet.'));
  const { router } = renderApp('/findings');
  await screen.findAllByText('This endpoint is not available yet.');
  const main = document.getElementById('main') as HTMLElement;
  const [control] = within(main).getAllByRole('combobox');
  if (control === undefined) throw new Error('The findings screen has no select.');
  control.focus();
  expect(document.activeElement).toBe(control);
  await router.navigate({ to: '/data' });
  await waitFor(() => {
    expect(document.activeElement?.id).toBe('main');
  });
});

test('a link that opens with no token is opened again after the user opens the address of ccd start', async () => {
  answerAll(problem(401, 'No access to this app.'));
  renderApp('/findings?status=dismissed');
  await screen.findByRole('heading', {
    level: 1,
    name: 'No access to this app',
  });
  expect(sessionStorage.getItem('ccd.returnPath')).toBe('/findings?status=dismissed');

  window.history.replaceState(null, '', '/');
  restoreReturnPath();
  expect(window.location.pathname + window.location.search).toBe('/findings?status=dismissed');
  expect(sessionStorage.getItem('ccd.returnPath')).toBeNull();
});

test('a remembered path that leads to another site is not used', () => {
  sessionStorage.setItem('ccd.returnPath', '//evil.example/x');
  window.history.replaceState(null, '', '/');
  restoreReturnPath();
  expect(window.location.pathname).toBe('/');
});

test('a screen that did not load offers to try again', async () => {
  renderWithApp(<ScreenError error={new Error('The screen file did not load.')} reset={() => undefined} info={{ componentStack: '' }} />);
  expect(await screen.findByRole('heading', { name: 'This screen did not load' })).toBeDefined();
  expect(screen.getByRole('button', { name: 'Try again' })).toBeDefined();
});

test('after a network failure, try again loads the route again', async () => {
  const reset = vi.fn();
  const { router } = renderWithApp(<ScreenError error={new ApiError('network', 0)} reset={reset} info={{ componentStack: '' }} />);
  const invalidate = vi.spyOn(router, 'invalidate').mockResolvedValue();
  await userEvent.click(await screen.findByRole('button', { name: 'Try again' }));
  expect(reset).toHaveBeenCalled();
  expect(invalidate).toHaveBeenCalled();
});
