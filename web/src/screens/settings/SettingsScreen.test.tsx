import { cleanup, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { Job } from '../../api/types.ts';
import { spikeRule } from '../../test/findings.ts';
import { JobLine } from '../../components/JobProgress.tsx';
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
  vi.spyOn(api, 'workspace').mockResolvedValue({ name: 'demo', path: '/tmp/demo', version: '0.2.0', empty: false, local_path_imports: false });
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule] });
  vi.spyOn(api, 'suppressions').mockResolvedValue({ suppressions: [] });
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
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
  // The error takes the place of the help text.
  expect(settle.getAttribute('aria-describedby')).toBe(error.id);
  expect(settle.parentElement?.contains(error)).toBe(true);
});

test('an invalid save moves focus to the first invalid field and says why', async () => {
  const update = vi.spyOn(api, 'updateSettings');
  renderWithApp(<SettingsScreen />);
  const lookback = await screen.findByLabelText('Lookback window (days)');
  await userEvent.clear(lookback);
  await userEvent.type(lookback, '3');
  await userEvent.click(screen.getByRole('button', { name: 'Save data settings' }));
  expect(update).not.toHaveBeenCalled();
  expect(document.activeElement).toBe(lookback);
  expect(await screen.findByText('Not saved. The lookback window must be a whole number from 7 to 365 days.')).toBeDefined();
});

test('shows a loading line until all sections can show, so that no section moves the others', async () => {
  vi.spyOn(api, 'workspace').mockReturnValue(new Promise(() => undefined));
  renderWithApp(<SettingsScreen />);
  expect(await screen.findByText('Loading…')).toBeDefined();
  expect(screen.queryByRole('heading', { name: 'Rules' })).toBeNull();
});

test('shows terminal text in code', async () => {
  renderWithApp(<SettingsScreen />);
  const option = await screen.findByText('--workspace');
  expect(option.tagName).toBe('CODE');
  expect(option.parentElement?.textContent).toBe('To use another workspace, start ccd with the --workspace option.');
});

test('follows the analysis that a new lookback window starts and fetches the results when it ends', async () => {
  const job: Job = { id: 'job-7', kind: 'analysis_run', status: 'running', progress: 10, message: '', created_at: '2026-10-10T09:13:00Z' };
  const rules = vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule] });
  const jobs = vi.spyOn(api, 'jobs').mockResolvedValueOnce({ jobs: [] }).mockResolvedValue({ jobs: [job] });
  let status: Job['status'] = 'running';
  vi.spyOn(api, 'job').mockImplementation(() => Promise.resolve({ ...job, status }));
  const update = vi.spyOn(api, 'updateSettings').mockImplementation((settings) => Promise.resolve({ ...settings, job }));
  renderWithApp(
    <>
      <JobLine />
      <SettingsScreen />
    </>,
  );

  const lookback = await screen.findByLabelText('Lookback window (days)');
  expect(screen.getByText(/When you change it, the analysis runs again\./)).toBeDefined();
  await userEvent.clear(lookback);
  await userEvent.type(lookback, '120');
  const jobsBefore = jobs.mock.calls.length;
  await userEvent.click(screen.getByRole('button', { name: 'Save data settings' }));
  expect(update).toHaveBeenCalledWith(expect.objectContaining({ lookback_window_days: 120 }));
  expect(await screen.findByText('Saved the data settings.')).toBeDefined();
  expect(jobs.mock.calls.length).toBeGreaterThan(jobsBefore);
  expect(await screen.findByRole('progressbar')).toBeDefined();

  const rulesBefore = rules.mock.calls.length;
  status = 'succeeded';
  await waitFor(
    () => {
      expect(rules.mock.calls.length).toBeGreaterThan(rulesBefore);
    },
    { timeout: 3000 },
  );
});

test('follows the analysis that a rule change starts and fetches the results when it ends', async () => {
  const job: Job = { id: 'job-8', kind: 'analysis_run', status: 'running', progress: 10, message: '', created_at: '2026-10-10T09:13:00Z' };
  const rules = vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule] });
  // The run ends before the list of active jobs can show it.
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
  vi.spyOn(api, 'job').mockResolvedValue({ ...job, status: 'succeeded', progress: 100 });
  const update = vi.spyOn(api, 'updateRule').mockResolvedValue({
    rule: { ...spikeRule, params: spikeRule.params.map((param) => (param.name === 'min_increase_percent' ? { ...param, value: '25' } : param)) },
    job,
  });
  renderWithApp(<SettingsScreen />);

  // A saved limit gives the rule row a new key, so the row that started the run goes away.
  const limit = await screen.findByLabelText('Minimum rise');
  await userEvent.clear(limit);
  await userEvent.type(limit, '25');
  const rulesBefore = rules.mock.calls.length;
  await userEvent.click(screen.getByRole('button', { name: 'Save limits' }));
  expect(update).toHaveBeenCalledWith('anomaly.spike', { enabled: true, params: { min_increase_percent: '25', min_history_days: '21' } });
  expect(api.job).toHaveBeenCalledWith('job-8');
  await waitFor(() => {
    expect(rules.mock.calls.length).toBeGreaterThan(rulesBefore);
  });
});

test('a link to a rule scrolls to it and focuses its switch', async () => {
  const scroll = vi.fn();
  Element.prototype.scrollIntoView = scroll;
  renderWithApp(<SettingsScreen />, { path: '/settings#rule-anomaly-spike' });
  const toggle = await screen.findByRole('checkbox', { name: /^Spikes (On|Off)$/ });
  await waitFor(() => {
    expect(document.activeElement).toBe(toggle);
  });
  expect(scroll).toHaveBeenCalled();
});

test('one settings section saves at a time, so a save never sends old values of the other section', async () => {
  const update = vi.spyOn(api, 'updateSettings').mockReturnValue(new Promise(() => undefined));
  renderWithApp(<SettingsScreen />);
  await userEvent.click(await screen.findByRole('button', { name: 'Save data settings' }));
  const appearance = screen.getByRole('button', { name: 'Save appearance settings' });
  expect(appearance.getAttribute('aria-disabled')).toBe('true');
  await userEvent.click(appearance);
  expect(update).toHaveBeenCalledTimes(1);
});
