import { QueryClient } from '@tanstack/react-query';
import { createMemoryHistory } from '@tanstack/react-router';
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { App } from './App.tsx';
import { createAppRouter } from './router.tsx';

// The screen file does not load.
vi.mock('./screens/settings/SettingsScreen.tsx', () => {
  throw new Error('The screen file is not on the server.');
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

// The page itself answers or not. The API requests of the shell wait forever.
function serverAnswers(reachable: boolean) {
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string) => {
      if (input !== '/') return new Promise(() => undefined);
      return reachable ? Promise.resolve(new Response(null, { status: 200 })) : Promise.reject(new TypeError('Failed to fetch'));
    }),
  );
}

function renderSettings() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<App router={createAppRouter(createMemoryHistory({ initialEntries: ['/settings'] }))} queryClient={queryClient} />);
}

test('a screen that does not load because the server stopped says so inside the app, with the top bar', async () => {
  serverAnswers(false);
  renderSettings();
  expect(await screen.findByRole('heading', { level: 1, name: 'This screen did not load' })).toBeDefined();
  expect(screen.getByText('The tool cannot reach its local server.')).toBeDefined();
  expect(screen.getByText('Start it again with ccd start, then open the address that it prints.')).toBeDefined();
  expect(screen.getByRole('navigation', { name: 'Main' })).toBeDefined();
});

test('a screen that does not load while the server runs is not a network problem', async () => {
  serverAnswers(true);
  renderSettings();
  expect(await screen.findByRole('heading', { level: 1, name: 'This screen did not load' })).toBeDefined();
  expect(screen.getByText('Reload the page and try again.')).toBeDefined();
  expect(screen.queryByText('The tool cannot reach its local server.')).toBeNull();
});
