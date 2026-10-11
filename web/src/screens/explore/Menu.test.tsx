import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test } from 'vitest';
import { Menu } from './Menu.tsx';

afterEach(cleanup);

function renderMenu() {
  render(
    <div>
      <p>Outside</p>
      <Menu label="Columns">
        <label>
          <input type="checkbox" /> Daily average
        </label>
      </Menu>
    </div>,
  );
  return screen.getByText('Columns').closest('details') as HTMLDetailsElement;
}

test('closes when the user presses outside the menu', async () => {
  const menu = renderMenu();
  await userEvent.click(screen.getByText('Columns'));
  expect(menu.open).toBe(true);

  fireEvent.pointerDown(screen.getByText('Daily average'));
  expect(menu.open).toBe(true);

  fireEvent.pointerDown(screen.getByText('Outside'));
  expect(menu.open).toBe(false);
});

test('closes with Escape and gives focus back to its link', async () => {
  const menu = renderMenu();
  await userEvent.click(screen.getByText('Columns'));
  await userEvent.click(screen.getByRole('checkbox'));
  await userEvent.keyboard('{Escape}');
  expect(menu.open).toBe(false);
  expect(document.activeElement).toBe(screen.getByText('Columns'));
});

test('closes with Escape when focus fell out of the menu to the page', async () => {
  const menu = renderMenu();
  await userEvent.click(screen.getByText('Columns'));
  (document.activeElement as HTMLElement).blur();
  expect(document.activeElement).toBe(document.body);
  await userEvent.keyboard('{Escape}');
  expect(menu.open).toBe(false);
  expect(document.activeElement).toBe(screen.getByText('Columns'));
});
