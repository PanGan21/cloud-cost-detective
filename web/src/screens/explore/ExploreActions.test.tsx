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
  renderWithApp(<ExploreActions query={DEFAULT_EXPLORE_QUERY} period={PERIOD} hasRecords currencies={['USD']} />, { path: '/explore' });
  await userEvent.click(await screen.findByRole('button', { name: /^Download records for Sep/ }));
  expect(await screen.findByText('Downloaded cost-records.csv.')).toBeDefined();
});

test('keeps "Download records" in place but off when no records match', async () => {
  const fetch = vi.mocked(globalThis.fetch);
  renderWithApp(<ExploreActions query={DEFAULT_EXPLORE_QUERY} period={PERIOD} hasRecords={false} currencies={[]} />, { path: '/explore' });
  const button = await screen.findByRole('button', { name: /^Download records for Sep/ });
  expect(button.getAttribute('aria-disabled')).toBe('true');
  await userEvent.click(button);
  expect(fetch).not.toHaveBeenCalled();
});

test('names the period in the button, and says that the file does not add up rows of different currencies', async () => {
  renderWithApp(<ExploreActions query={DEFAULT_EXPLORE_QUERY} period={PERIOD} hasRecords currencies={['USD', 'EUR']} />, { path: '/explore' });
  expect(await screen.findByRole('button', { name: 'Download records for September 2026' })).toBeDefined();
  expect(screen.getByText('The file has USD and EUR rows in its currency column. The tool does not add them together.')).toBeDefined();
});
