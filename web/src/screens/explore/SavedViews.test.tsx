import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { SavedView } from '../../api/types.ts';
import { DEFAULT_EXPLORE_QUERY } from '../../state/exploreQuery.ts';
import { renderWithApp } from '../../test/render.tsx';
import { SavedViews } from './SavedViews.tsx';

let views: SavedView[] = [];
let requests: { method: string; url: string; body: unknown }[] = [];

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

beforeEach(() => {
  requests = [];
  views = [
    { id: 'v1', name: 'Storage by resource', created_at: '2026-10-01T09:00:00Z', query: { by: 'resource', filter: 'service=Object Storage' } },
  ];
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      const body: unknown = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined;
      requests.push({ method, url: input, body });
      if (method === 'DELETE') {
        views = [];
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (method === 'POST' || method === 'PUT') {
        const request = body as {
          name: string;
          query: Record<string, unknown>;
        };
        const view = {
          id: method === 'PUT' ? 'v1' : 'v2',
          name: request.name,
          created_at: '2026-10-02T09:00:00Z',
          query: request.query,
        };
        views = [view];
        return Promise.resolve(json(view));
      }
      return Promise.resolve(json({ views }));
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

function render() {
  return renderWithApp(<SavedViews query={DEFAULT_EXPLORE_QUERY} />, {
    path: '/explore',
  });
}

test('closes the menu when the user chooses a saved view', async () => {
  const { router } = render();
  const link = await screen.findByRole('link', { name: 'Storage by resource' });
  await userEvent.click(screen.getByText(/^Saved views/));
  expect(menuOf(link).open).toBe(true);

  await userEvent.click(link);
  expect(menuOf(link).open).toBe(false);
  expect(router.state.location.searchStr).toContain('by=resource');
});

test('deletes a view with an Undo that saves it again', async () => {
  render();
  await screen.findByRole('link', { name: 'Storage by resource' });
  await userEvent.click(screen.getByText(/^Saved views/));

  await userEvent.click(screen.getByRole('button', { name: /^Delete/ }));
  expect(await screen.findByText('Deleted the view Storage by resource.')).toBeDefined();
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Undo' }));

  await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
  expect(await screen.findByRole('link', { name: 'Storage by resource' })).toBeDefined();
  expect(requests.find((request) => request.method === 'POST')?.body).toEqual({
    name: 'Storage by resource',
    query: { by: 'resource', filter: 'service=Object Storage' },
  });
});

test('renames a view and keeps its query', async () => {
  render();
  await screen.findByRole('link', { name: 'Storage by resource' });
  await userEvent.click(screen.getByText(/^Saved views/));
  await userEvent.click(screen.getByRole('button', { name: /^Rename/ }));
  const field = screen.getByLabelText('Rename Storage by resource');
  await userEvent.clear(field);
  await userEvent.type(field, 'Buckets{Enter}');

  expect(await screen.findByRole('link', { name: 'Buckets' })).toBeDefined();
  expect(document.activeElement).toBe(screen.getByRole('button', { name: /^Rename/ }));
  expect(requests.find((request) => request.method === 'PUT')).toEqual({
    method: 'PUT',
    url: '/api/v1/views/v1',
    body: {
      name: 'Buckets',
      query: { by: 'resource', filter: 'service=Object Storage' },
    },
  });
});

test('Escape closes the rename form and gives focus back to the "Rename" button of the view', async () => {
  render();
  await screen.findByRole('link', { name: 'Storage by resource' });
  await userEvent.click(screen.getByText(/^Saved views/));
  await userEvent.click(screen.getByRole('button', { name: /^Rename/ }));
  await userEvent.keyboard('{Escape}');
  expect(screen.queryByLabelText('Rename Storage by resource')).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole('button', { name: /^Rename/ }));
});

test('saves the current question, counts the characters of the name, and Escape closes the form', async () => {
  render();
  await userEvent.click(await screen.findByRole('button', { name: 'Save view' }));
  expect(document.activeElement).toBe(screen.getByLabelText('Name of the view'));
  await userEvent.keyboard('Mine');
  expect(screen.getByText('4 of 100 characters')).toBeDefined();
  await userEvent.keyboard('{Escape}');
  expect(screen.queryByLabelText('Name of the view')).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Save view' }));

  await userEvent.click(screen.getByRole('button', { name: 'Save view' }));
  await userEvent.keyboard('Mine{Enter}');
  expect(await screen.findByText('Saved the view Mine.')).toBeDefined();
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Save view' }));
});

test('the save form opens over the page, and an error stays inside it', async () => {
  vi.mocked(globalThis.fetch).mockImplementation((_input, init) =>
    Promise.resolve(
      init?.method === 'POST'
        ? json({ type: 'about:blank', title: 'Conflict', status: 409, detail: 'A view with this name exists. Choose another name.' }, 409)
        : json({ views }),
    ),
  );
  render();
  const button = await screen.findByRole('button', { name: 'Save view' });
  await userEvent.click(button);
  expect(button.getAttribute('aria-expanded')).toBe('true');
  await userEvent.keyboard('Storage by resource{Enter}');
  const error = await screen.findByText(/A view with this name exists/);
  expect(screen.getByLabelText('Name of the view').closest('form')?.contains(error)).toBe(true);
});
