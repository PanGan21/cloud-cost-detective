import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test } from 'vitest';
import { renderWithApp } from '../test/render.tsx';
import { scrollKey, useOverlayParam } from './url.ts';

afterEach(() => {
  cleanup();
});

function Overlay() {
  const overlay = useOverlayParam('records');
  return (
    <>
      <button
        type="button"
        onClick={() => {
          overlay.open('x');
        }}
      >
        Open
      </button>
      <button type="button" onClick={overlay.close}>
        Close
      </button>
    </>
  );
}

test('the scroll key is the key of the history entry, or the key that an overlay keeps of the page under it', () => {
  expect(scrollKey({ href: '/findings', state: { __TSR_key: 'a' } })).toBe('a');
  expect(scrollKey({ href: '/findings?records=x', state: { __TSR_key: 'b', scrollKey: 'a' } })).toBe('a');
  expect(scrollKey({ href: '/findings', state: {} })).toBe('/findings');
});

test('opening and closing an overlay keeps the scroll key of the page, so the page does not scroll', async () => {
  const { router } = renderWithApp(<Overlay />, { path: '/findings/key' });
  const page = scrollKey(router.history.location);
  await userEvent.click(await screen.findByRole('button', { name: 'Open' }));
  expect(router.history.location.search).toBe('?records=x');
  expect(scrollKey(router.history.location)).toBe(page);
  await userEvent.click(screen.getByRole('button', { name: 'Close' }));
  expect(router.history.location.search).toBe('');
  expect(scrollKey(router.history.location)).toBe(page);
});

test('closing an overlay that the address opened keeps the scroll key of that entry', async () => {
  const { router } = renderWithApp(<Overlay />, { path: '/findings/key?records=x' });
  const page = scrollKey(router.history.location);
  await userEvent.click(await screen.findByRole('button', { name: 'Close' }));
  expect(router.history.location.search).toBe('');
  expect(scrollKey(router.history.location)).toBe(page);
});
