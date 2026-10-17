import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { DEFAULT_EXPLORE_QUERY } from '../../state/exploreQuery.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ExploreActions } from './ExploreActions.tsx';

beforeEach(() => {
  vi.stubGlobal(
    'fetch',
    vi.fn(() =>
      Promise.resolve(
        new Response(JSON.stringify({ id: 'v1', name: 'Mine', created_at: '2026-10-01T09:00:00Z', query: {} }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      ),
    ),
  );
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const PERIOD = { from: '2026-09-01', to: '2026-09-30' };

test('names the download after what it holds, and says the same verb when it is done', async () => {
  // jsdom has no object URLs.
  vi.stubGlobal(
    'URL',
    class extends URL {
      static override createObjectURL = () => 'blob:records';
      static override revokeObjectURL = () => undefined;
    },
  );
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined);
  renderWithApp(<ExploreActions query={DEFAULT_EXPLORE_QUERY} period={PERIOD} hasRecords />, { path: '/explore' });
  await userEvent.click(await screen.findByRole('button', { name: 'Download records' }));
  expect(await screen.findByText('Downloaded cost-records.csv.')).toBeDefined();
});

test('focuses the name field when the save form opens, and the "Save view" button after the save', async () => {
  renderWithApp(<ExploreActions query={DEFAULT_EXPLORE_QUERY} period={PERIOD} hasRecords />, { path: '/explore' });
  await userEvent.click(await screen.findByRole('button', { name: 'Save view' }));
  expect(document.activeElement).toBe(screen.getByLabelText('Name of the view'));

  await userEvent.keyboard('Mine{Enter}');
  expect(await screen.findByText('Saved the view Mine.')).toBeDefined();
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Save view' }));
});

test('keeps "Download records" in place but off when no records match', async () => {
  const fetch = vi.mocked(globalThis.fetch);
  renderWithApp(<ExploreActions query={DEFAULT_EXPLORE_QUERY} period={PERIOD} hasRecords={false} />, { path: '/explore' });
  const button = await screen.findByRole('button', { name: 'Download records' });
  expect(button.getAttribute('aria-disabled')).toBe('true');
  await userEvent.click(button);
  expect(fetch).not.toHaveBeenCalled();
});
