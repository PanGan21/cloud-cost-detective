import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { SavedView } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { SavedViews } from './SavedViews.tsx';

let views: SavedView[] = [];

beforeEach(() => {
  views = [
    { id: 'v1', name: 'Storage by resource', created_at: '2026-10-01T09:00:00Z', query: { by: 'resource', filter: 'service=Object Storage' } },
  ];
  vi.stubGlobal(
    'fetch',
    vi.fn((_input: string, init?: RequestInit) => {
      if (init?.method === 'DELETE') {
        views = [];
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      return Promise.resolve(new Response(JSON.stringify({ views }), { status: 200, headers: { 'Content-Type': 'application/json' } }));
    }),
  );
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function menuOf(element: HTMLElement): HTMLDetailsElement {
  return element.closest('details') as HTMLDetailsElement;
}

test('closes the menu when the user chooses a saved view', async () => {
  const { router } = renderWithApp(<SavedViews />, { path: '/explore' });
  const link = await screen.findByRole('link', { name: 'Storage by resource' });
  await userEvent.click(screen.getByText(/^Saved views/));
  expect(menuOf(link).open).toBe(true);

  await userEvent.click(link);
  expect(menuOf(link).open).toBe(false);
  expect(router.state.location.searchStr).toContain('by=resource');
});

test('gives focus back to the menu link after a view is deleted', async () => {
  renderWithApp(<SavedViews />, { path: '/explore' });
  await screen.findByRole('link', { name: 'Storage by resource' });
  await userEvent.click(screen.getByText(/^Saved views/));

  await userEvent.click(screen.getByRole('button', { name: /^Delete/ }));
  expect(await screen.findByText('No saved views yet.')).toBeDefined();
  expect(document.activeElement).toBe(screen.getByText(/^Saved views/));
});
