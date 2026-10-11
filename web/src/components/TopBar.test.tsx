import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test, vi } from 'vitest';
import { api } from '../api/endpoints.ts';
import { renderWithApp } from '../test/render.tsx';
import { TopBar } from './TopBar.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test('Escape closes the menu and gives focus back to the menu button', async () => {
  vi.spyOn(api, 'coverage').mockReturnValue(new Promise(() => undefined));
  renderWithApp(<TopBar minimal={false} />);
  const menu = await screen.findByRole('button', { name: 'Menu' });
  await userEvent.click(menu);
  expect(menu.getAttribute('aria-expanded')).toBe('true');
  await userEvent.tab();
  await userEvent.keyboard('{Escape}');
  expect(menu.getAttribute('aria-expanded')).toBe('false');
  expect(document.activeElement).toBe(menu);
});

test('on narrow screens the coverage line shows only with the open menu', async () => {
  vi.spyOn(api, 'coverage').mockReturnValue(new Promise(() => undefined));
  renderWithApp(<TopBar minimal={false} />);
  const menu = await screen.findByRole('button', { name: 'Menu' });
  const status = screen.getByTestId('coverage-status');
  const nav = screen.getByRole('navigation', { name: 'Main' });
  expect(status.className.split(' ')).toHaveLength(1);
  await userEvent.click(menu);
  // The status takes the same open class as the navigation, which the narrow layout shows.
  const openClass = nav.className.split(' ')[1];
  expect(openClass).toMatch(/open/);
  expect(status.className.split(' ')).toContain(openClass);
});
