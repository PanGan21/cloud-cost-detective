import { cleanup, fireEvent, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, expect, test, vi } from 'vitest';
import { renderWithApp } from '../test/render.tsx';
import { Dialog } from './Dialog.tsx';
import { Drawer } from './Drawer.tsx';

afterEach(cleanup);

function SelfDisablingButton() {
  const [busy, setBusy] = useState(false);
  return (
    <button
      type="button"
      disabled={busy}
      onClick={(event) => {
        setBusy(true);
        // A browser moves focus to the body when the focused button becomes disabled. jsdom does not.
        event.currentTarget.blur();
      }}
    >
      Start
    </button>
  );
}

test('Escape closes a drawer after focus leaves it', async () => {
  const onClose = vi.fn();
  renderWithApp(
    <Drawer title="Records" onClose={onClose}>
      <SelfDisablingButton />
    </Drawer>,
  );
  await userEvent.click(await screen.findByRole('button', { name: 'Start' }));
  expect(document.activeElement).toBe(document.body);
  fireEvent.keyDown(document.body, { key: 'Escape' });
  expect(onClose).toHaveBeenCalledTimes(1);
});

test('Tab brings focus back into a drawer after focus leaves it', async () => {
  renderWithApp(
    <Drawer title="Records" onClose={vi.fn()}>
      <SelfDisablingButton />
    </Drawer>,
  );
  await userEvent.click(await screen.findByRole('button', { name: 'Start' }));
  await userEvent.tab();
  expect(screen.getByRole('dialog').contains(document.activeElement)).toBe(true);
});

test('Escape closes only the newest panel', async () => {
  const closeDrawer = vi.fn();
  const closeDialog = vi.fn();
  renderWithApp(
    <>
      <Drawer title="Records" onClose={closeDrawer}>
        <p>Inside</p>
      </Drawer>
      <Dialog title="Shortcuts" onClose={closeDialog} actions={<button type="button">Done</button>}>
        <p>Keys</p>
      </Dialog>
    </>,
  );
  await screen.findByText('Keys');
  await userEvent.keyboard('{Escape}');
  expect(closeDialog).toHaveBeenCalledTimes(1);
  expect(closeDrawer).not.toHaveBeenCalled();
});
