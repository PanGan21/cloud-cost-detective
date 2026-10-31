import { act, cleanup, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test, vi } from 'vitest';
import { api } from '../api/endpoints.ts';
import { findingList } from '../test/findings.ts';
import { renderWithApp } from '../test/render.tsx';
import { setAskRunning } from '../state/ask.ts';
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

test('Tab out of the open menu closes it', async () => {
  vi.spyOn(api, 'coverage').mockReturnValue(new Promise(() => undefined));
  renderWithApp(
    <>
      <TopBar minimal={false} />
      <button type="button">After the bar</button>
    </>,
  );
  const menu = await screen.findByRole('button', { name: 'Menu' });
  await userEvent.click(menu);
  act(() => {
    screen.getByRole('button', { name: 'After the bar' }).focus();
  });
  expect(menu.getAttribute('aria-expanded')).toBe('false');
});

test('with no data, the coverage line links to the import flow', async () => {
  vi.spyOn(api, 'coverage').mockResolvedValue({
    empty: true,
    settle_window_days: 2,
    provisional_days: 0,
    missing_days: [],
    accounts: [],
    currencies: [],
    time_zones: [],
    tag_keys: [],
    rollup_tag_keys: [],
    purchases_not_spread: false,
    effective_cost_missing: false,
    metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
  });
  renderWithApp(<TopBar minimal={false} />);
  expect((await screen.findByRole('link', { name: 'No data yet' })).getAttribute('href')).toBe('/import');
});

test('a count above 99 shows as 99+ and keeps the full count for screen readers', async () => {
  vi.spyOn(api, 'coverage').mockReturnValue(new Promise(() => undefined));
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([], 1234));
  renderWithApp(<TopBar minimal={false} />);
  const link = await screen.findByRole('link', { name: 'Findings 1,234 open findings' });
  expect(link.textContent).toContain('(99+)');
});

test('focus that moves from the menu button to the brand closes the menu', async () => {
  vi.spyOn(api, 'coverage').mockReturnValue(new Promise(() => undefined));
  renderWithApp(<TopBar minimal={false} />);
  const menu = await screen.findByRole('button', { name: 'Menu' });
  await userEvent.click(menu);
  await userEvent.tab({ shift: true });
  expect(document.activeElement?.textContent).toBe('Cloud Cost Detective');
  expect(menu.getAttribute('aria-expanded')).toBe('false');
});

test('no open findings shows no count', async () => {
  vi.spyOn(api, 'coverage').mockReturnValue(new Promise(() => undefined));
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([], 0));
  renderWithApp(<TopBar minimal={false} />);
  await waitFor(() => {
    expect(api.findings).toHaveBeenCalled();
  });
  await act(() => new Promise((resolve) => setTimeout(resolve, 0)));
  expect(screen.getByRole('link', { name: 'Findings' }).textContent).not.toContain('(');
});

test('an empty workspace keeps the room of the count, so the first import does not move the links', async () => {
  vi.spyOn(api, 'coverage').mockReturnValue(new Promise(() => undefined));
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([], 0));
  renderWithApp(<TopBar minimal={false} />);
  const findings = await screen.findByRole('link', { name: 'Findings' });
  await act(() => new Promise((resolve) => setTimeout(resolve, 0)));
  // The label and the empty place of the count.
  expect(findings.children).toHaveLength(2);
  expect(findings.textContent.trim()).toBe('Findings');
});

test('the short coverage line keeps the provisional days', async () => {
  vi.spyOn(api, 'coverage').mockResolvedValue({
    empty: false,
    first_date: '2026-06-13',
    data_end_date: '2026-10-10',
    reference_date: '2026-10-08',
    settle_window_days: 2,
    provisional_days: 2,
    missing_days: [],
    accounts: [],
    currencies: [],
    time_zones: [],
    tag_keys: [],
    rollup_tag_keys: [],
    purchases_not_spread: false,
    effective_cost_missing: false,
    metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
  });
  renderWithApp(<TopBar minimal={false} />);
  expect(await screen.findByText('Data to Oct 10 · 2 provisional')).toBeDefined();
});

test('the Ask button opens the Ask panel in the address, and the first-start bar has no Ask button', async () => {
  vi.spyOn(api, 'coverage').mockReturnValue(new Promise(() => undefined));
  const { router, unmount } = renderWithApp(<TopBar minimal={false} />);
  const ask = await screen.findByRole('button', { name: 'Ask' });
  expect(ask.getAttribute('aria-expanded')).toBe('false');
  await userEvent.click(ask);
  expect(router.state.location.search).toEqual({ ask: '1' });
  expect(ask.getAttribute('aria-expanded')).toBe('true');
  unmount();
  renderWithApp(<TopBar minimal />);
  expect(await screen.findByText('Cloud Cost Detective')).toBeDefined();
  expect(screen.queryByRole('button', { name: 'Ask' })).toBeNull();
});

test('the Ask button shows a dot while a question runs and the panel is closed', async () => {
  vi.spyOn(api, 'coverage').mockReturnValue(new Promise(() => undefined));
  renderWithApp(<TopBar minimal={false} />);
  const ask = await screen.findByRole('button', { name: 'Ask' });
  act(() => {
    setAskRunning(true);
  });
  expect(ask.textContent).toBe('AskA question is running');
  act(() => {
    setAskRunning(false);
  });
  expect(ask.textContent).toBe('Ask');
});
