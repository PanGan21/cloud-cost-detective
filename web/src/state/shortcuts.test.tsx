import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test } from 'vitest';
import { renderWithApp } from '../test/render.tsx';
import { useAskOverlay } from './ask.ts';
import { useShortcuts } from './shortcuts.ts';

afterEach(cleanup);

function Shell({ minimal }: { minimal: boolean }) {
  const ask = useAskOverlay();
  useShortcuts(() => undefined, minimal ? undefined : ask.open);
  return <input aria-label="Search" />;
}

test('a opens the Ask panel, but not while the user types or on the first-start screen', async () => {
  const { router, unmount } = renderWithApp(<Shell minimal={false} />, { path: '/findings' });
  await userEvent.type(await screen.findByLabelText('Search'), 'a');
  expect(router.state.location.search).toEqual({});
  await userEvent.click(document.body);
  await userEvent.keyboard('a');
  expect(router.state.location.search).toEqual({ ask: '1' });
  expect(router.state.location.pathname).toBe('/findings');
  unmount();

  const first = renderWithApp(<Shell minimal />);
  await screen.findByLabelText('Search');
  await userEvent.keyboard('a');
  expect(first.router.state.location.search).toEqual({});
});

test('a does nothing while the records drawer or the job details are open', async () => {
  for (const path of ['/?records=abc', '/?job=job-1']) {
    const { router, unmount } = renderWithApp(<Shell minimal={false} />, { path });
    await screen.findByLabelText('Search');
    await userEvent.keyboard('a');
    expect(router.state.location.href).toBe(path);
    unmount();
  }
});
