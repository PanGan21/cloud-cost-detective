import { cleanup, fireEvent, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, expect, test, vi } from 'vitest';
import { renderWithApp } from '../test/render.tsx';
import { Dialog } from './Dialog.tsx';
import { apiDownload } from '../api/client.ts';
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
  fireEvent.click(await screen.findByText('Inside'));
  expect(onClose).not.toHaveBeenCalled();
  // The drawer waits for the click, so the page does not move under the pointer before the click lands.
  fireEvent.pointerDown(screen.getByText('Page'));
  expect(onClose).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('Page'));
  expect(onClose).toHaveBeenCalledTimes(1);
});

test('a dialog closes when the user presses its backdrop', async () => {
  const onClose = vi.fn();
  renderWithApp(
    <Dialog title="Delete import?" onClose={onClose} actions={<button type="button">Delete import</button>}>
      <p>Inside</p>
    </Dialog>,
  );
  fireEvent.click(await screen.findByText('Inside'));
  expect(onClose).not.toHaveBeenCalled();
  const backdrop = screen.getByRole('dialog').parentElement as HTMLElement;
  fireEvent.click(backdrop);
  expect(onClose).toHaveBeenCalledTimes(1);
});

test('a press outside a drawer closes it and still reaches its target', async () => {
  const onClose = vi.fn();
  const onPress = vi.fn();
  renderWithApp(
    <div>
      <button type="button" onClick={onPress}>
        Page action
      </button>
      <Drawer title="Records" onClose={onClose}>
        <p>Inside</p>
      </Drawer>
    </div>,
  );
  await userEvent.click(await screen.findByRole('button', { name: 'Page action' }));
  expect(onClose).toHaveBeenCalledTimes(1);
  expect(onPress).toHaveBeenCalledTimes(1);
});

test('a press on an element that leaves the page does not count as outside', async () => {
  const onClose = vi.fn();
  function Vanishing() {
    const [shown, setShown] = useState(true);
    return shown ? (
      <button
        type="button"
        onClick={() => {
          setShown(false);
        }}
      >
        Vanish
      </button>
    ) : null;
  }
  renderWithApp(
    <Drawer title="Records" onClose={onClose}>
      <Vanishing />
    </Drawer>,
  );
  await userEvent.click(await screen.findByRole('button', { name: 'Vanish' }));
  expect(onClose).not.toHaveBeenCalled();
});

test('a download from inside a drawer does not close it', async () => {
  const onClose = vi.fn();
  vi.stubGlobal(
    'fetch',
    vi.fn(() => Promise.resolve(new Response('a,b\n', { status: 200, headers: { 'Content-Disposition': 'attachment; filename="records.csv"' } }))),
  );
  URL.createObjectURL = vi.fn(() => 'blob:records');
  URL.revokeObjectURL = vi.fn();
  const clicked = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined);
  renderWithApp(
    <Drawer title="Records" onClose={onClose}>
      <button type="button" onClick={() => void apiDownload('POST', '/records.csv', 'records.csv')}>
        Download CSV
      </button>
    </Drawer>,
  );
  await userEvent.click(await screen.findByRole('button', { name: 'Download CSV' }));
  await vi.waitFor(() => {
    expect(clicked).toHaveBeenCalledTimes(1);
  });
  const link = clicked.mock.contexts[0] as HTMLAnchorElement;
  expect(link.isConnected).toBe(false);
  // The click of a real link would reach the page only if the link were in it.
  link.addEventListener('click', (event) => {
    event.preventDefault();
  });
  link.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  expect(onClose).not.toHaveBeenCalled();
  clicked.mockRestore();
  vi.unstubAllGlobals();
});
