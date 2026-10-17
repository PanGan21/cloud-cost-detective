import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import { renderWithApp } from '../../test/render.tsx';
import { SettingsScreen } from './SettingsScreen.tsx';

beforeEach(() => {
  vi.spyOn(api, 'settings').mockResolvedValue({
    number_format: 'system',
    reporting_time_zone: 'UTC',
    settle_window_days: 2,
    theme: 'system',
    upload_limit_bytes: 2_147_483_648,
    lookback_window_days: 90,
  });
  vi.spyOn(api, 'workspace').mockReturnValue(new Promise(() => undefined));
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test('shows a field error under its field and links it to the field', async () => {
  renderWithApp(<SettingsScreen />);
  const settle = await screen.findByLabelText('Settle window (days)');
  expect(settle.getAttribute('aria-invalid')).toBe('false');
  await userEvent.clear(settle);
  await userEvent.type(settle, '30');

  const error = screen.getByText('The settle window must be a whole number from 0 to 14 days.');
  expect(settle.getAttribute('aria-invalid')).toBe('true');
  expect(settle.getAttribute('aria-describedby')?.split(' ')).toContain(error.id);
  expect(settle.parentElement?.contains(error)).toBe(true);
  expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Save settings' }).disabled).toBe(true);
});

test('shows terminal text in code', async () => {
  renderWithApp(<SettingsScreen />);
  const option = await screen.findByText('--workspace');
  expect(option.tagName).toBe('CODE');
  expect(option.parentElement?.textContent).toBe('To use another workspace, start ccd with the --workspace option.');
});
