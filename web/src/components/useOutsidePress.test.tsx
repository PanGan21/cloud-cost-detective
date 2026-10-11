import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { renderWithApp } from '../test/render.tsx';
import { Dialog } from './Dialog.tsx';
import { Drawer } from './Drawer.tsx';

afterEach(cleanup);

test('a drawer closes when the user presses outside it', async () => {
  const onClose = vi.fn();
  renderWithApp(
    <div>
      <p>Page</p>
      <Drawer title="Records" onClose={onClose}>
        <p>Inside</p>
      </Drawer>
    </div>,
  );
  fireEvent.pointerDown(await screen.findByText('Inside'));
  expect(onClose).not.toHaveBeenCalled();
  fireEvent.pointerDown(screen.getByText('Page'));
  expect(onClose).toHaveBeenCalledTimes(1);
});

test('a dialog closes when the user presses its backdrop', async () => {
  const onClose = vi.fn();
  renderWithApp(
    <Dialog title="Delete import?" onClose={onClose} actions={<button type="button">Delete import</button>}>
      <p>Inside</p>
    </Dialog>,
  );
  fireEvent.pointerDown(await screen.findByText('Inside'));
  expect(onClose).not.toHaveBeenCalled();
  const backdrop = screen.getByRole('dialog').parentElement as HTMLElement;
  fireEvent.pointerDown(backdrop);
  expect(onClose).toHaveBeenCalledTimes(1);
});
