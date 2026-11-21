import { cleanup, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { Job, Rule, RuleUpdate } from '../../api/types.ts';
import { spikeRule } from '../../test/findings.ts';
import { renderWithApp } from '../../test/render.tsx';
import { RulesSection } from './RulesSection.tsx';
import { SuppressionsSection } from './SuppressionsSection.tsx';

function withValues(rule: Rule, values: Record<string, string>): Rule {
  return { ...rule, params: rule.params.map((param) => ({ ...param, value: values[param.name] ?? param.value })) };
}

beforeEach(() => {
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule] });
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test('shows each limit with its default, unit, and explanation', async () => {
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const increase = await screen.findByLabelText<HTMLInputElement>('Minimum rise');
  expect(increase.value).toBe('20');
  expect(screen.getByText(/^Default: 20.%$/)).toBeDefined();
  expect(screen.getByText('Smaller changes are normal noise.')).toBeDefined();
  expect(screen.getByLabelText<HTMLInputElement>('Minimum history').value).toBe('21');
  expect(screen.getByText(/^Default: 14.days$/)).toBeDefined();
  expect(screen.getByRole('button', { name: 'Save limits' }).getAttribute('aria-disabled')).toBe('true');
});

test('a limit in money says that it is in the currency of the finding', async () => {
  const minAmount = {
    name: 'min_amount',
    label: 'Minimum amount',
    explanation: 'Smaller costs are noise.',
    unit: 'currency_units' as const,
    default: '5',
    value: '5',
    min: '0',
    max: '1000',
  };
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [{ ...spikeRule, params: [minAmount] }],
  });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  expect(await screen.findByText(/^Default: 5.in the currency of the finding$/)).toBeDefined();
});

test('saves only the limits that differ from their default', async () => {
  const update = vi.spyOn(api, 'updateRule').mockResolvedValue({
    rule: withValues(spikeRule, { min_increase_percent: '35' }),
  });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const increase = await screen.findByLabelText('Minimum rise');
  await userEvent.clear(increase);
  await userEvent.type(increase, '35');
  await userEvent.click(screen.getByRole('button', { name: 'Save limits' }));
  expect(update).toHaveBeenCalledWith('anomaly.spike', { enabled: true, params: { min_increase_percent: '35', min_history_days: '21' } });
  expect(await screen.findByText('Saved the rule Spikes.')).toBeDefined();
  expect((await screen.findByLabelText<HTMLInputElement>('Minimum rise')).value).toBe('35');
});

test('focus stays on Save after a save, and in the field after Enter', async () => {
  vi.spyOn(api, 'updateRule')
    .mockResolvedValueOnce({
      rule: withValues(spikeRule, { min_increase_percent: '35' }),
    })
    .mockResolvedValueOnce({
      rule: withValues(spikeRule, { min_increase_percent: '40' }),
    });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const increase = await screen.findByLabelText('Minimum rise');
  await userEvent.clear(increase);
  await userEvent.type(increase, '35');
  const save = screen.getByRole('button', { name: 'Save limits' });
  await userEvent.click(save);
  expect(await screen.findByText('Saved the rule Spikes.')).toBeDefined();
  expect(save.isConnected).toBe(true);
  expect(document.activeElement).toBe(save);

  await userEvent.clear(increase);
  await userEvent.type(increase, '40{Enter}');
  await waitFor(() => {
    expect(screen.getByRole('button', { name: 'Save limits' }).getAttribute('aria-disabled')).toBe('true');
  });
  expect(increase.isConnected).toBe(true);
  expect(document.activeElement).toBe(increase);
});

test('focus stays on Reset to default after a reset, and the field shows the default', async () => {
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [withValues(spikeRule, { min_increase_percent: '35' })] });
  vi.spyOn(api, 'updateRule').mockResolvedValue({ rule: spikeRule });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const increase = await screen.findByLabelText<HTMLInputElement>('Minimum rise');
  expect(increase.value).toBe('35');
  const reset = screen.getByRole('button', { name: 'Reset to default' });
  await userEvent.click(reset);
  await waitFor(() => {
    expect(increase.value).toBe('20');
  });
  expect(reset.isConnected).toBe(true);
  expect(document.activeElement).toBe(reset);
});

test('keeps what the user types while a save is in progress', async () => {
  let respond: (update: RuleUpdate) => void = () => undefined;
  vi.spyOn(api, 'updateRule').mockImplementation(
    () =>
      new Promise((resolve) => {
        respond = resolve;
      }),
  );
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const increase = await screen.findByLabelText<HTMLInputElement>('Minimum rise');
  const history = screen.getByLabelText<HTMLInputElement>('Minimum history');
  await userEvent.clear(increase);
  await userEvent.type(increase, '35');
  await userEvent.click(screen.getByRole('button', { name: 'Save limits' }));
  await userEvent.clear(history);
  await userEvent.type(history, '30');
  respond({ rule: withValues(spikeRule, { min_increase_percent: '35' }) });
  expect(await screen.findByText('Saved the rule Spikes.')).toBeDefined();
  expect(increase.value).toBe('35');
  expect(history.value).toBe('30');
});

test('keeps an unsaved draft in one rule when another rule is saved and the rules are fetched again', async () => {
  const dropRule: Rule = {
    ...spikeRule,
    id: 'anomaly.drop',
    name: 'Drops',
    params: spikeRule.params.map((param) => ({ ...param, label: `Drops: ${param.label}` })),
  };
  const job: Job = { id: 'job-1', kind: 'analysis_run', status: 'succeeded', progress: 100, message: '', created_at: '2026-10-10T09:13:00Z' };
  // The refetched list also changes a limit of Drops that the user did not edit.
  const rules = vi
    .spyOn(api, 'rules')
    .mockResolvedValueOnce({ rules: [spikeRule, dropRule] })
    .mockResolvedValue({ rules: [spikeRule, withValues(dropRule, { min_history_days: '30' })] });
  vi.spyOn(api, 'job').mockResolvedValue(job);
  vi.spyOn(api, 'updateRule').mockResolvedValue({ rule: spikeRule, job });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const dropIncrease = await screen.findByLabelText<HTMLInputElement>('Drops: Minimum rise');
  const dropHistory = screen.getByLabelText<HTMLInputElement>('Drops: Minimum history');
  await userEvent.clear(dropIncrease);
  await userEvent.type(dropIncrease, '50');
  await userEvent.click(screen.getByRole('checkbox', { name: /^Spikes (On|Off)$/ }));
  expect(await screen.findByText('Saved the rule Spikes.')).toBeDefined();
  await waitFor(() => {
    expect(rules).toHaveBeenCalledTimes(2);
  });
  await waitFor(() => {
    expect(dropHistory.value).toBe('30');
  });
  expect(dropIncrease.value).toBe('50');
});

test('keeps what the user types when Enter or Reset is pressed again during a save', async () => {
  let respond: (update: RuleUpdate) => void = () => undefined;
  const update = vi.spyOn(api, 'updateRule').mockImplementation(
    () =>
      new Promise((resolve) => {
        respond = resolve;
      }),
  );
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const increase = await screen.findByLabelText<HTMLInputElement>('Minimum rise');
  const history = screen.getByLabelText<HTMLInputElement>('Minimum history');
  await userEvent.clear(increase);
  await userEvent.type(increase, '35{Enter}');
  await userEvent.clear(history);
  await userEvent.type(history, '30{Enter}');
  await userEvent.click(screen.getByRole('button', { name: 'Reset to default' }));
  expect(update).toHaveBeenCalledTimes(1);
  respond({ rule: withValues(spikeRule, { min_increase_percent: '35' }) });
  expect(await screen.findByText('Saved the rule Spikes.')).toBeDefined();
  expect(increase.value).toBe('35');
  expect(history.value).toBe('30');
});

test('shows what the last run of a rule left out, and nothing when it examined all data', async () => {
  const note = 'Omitted 1 SKU with more than one unit: Requests in acct-1.';
  const usageRule: Rule = {
    ...spikeRule,
    id: 'anomaly.usage_change',
    name: 'Usage changes',
    params: [],
    last_run: { run_id: 14, rule_id: 'anomaly.usage_change', version: '1.0', status: 'evaluated', needs: [], notes: [note], params: {}, finding_count: 0 },
  };
  const allData: Rule = {
    ...spikeRule,
    last_run: { run_id: 14, rule_id: 'anomaly.spike', version: '1.0', status: 'evaluated', needs: [], notes: [], params: {}, finding_count: 1 },
  };
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [allData, usageRule] });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  expect(await screen.findByText(note)).toBeDefined();
  const spikeRow = screen.getByRole('heading', { name: 'Spikes' }).closest('li');
  expect(spikeRow?.textContent).not.toMatch(/Omitted/);
});

test('says what is wrong with a limit outside its range', async () => {
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const increase = await screen.findByLabelText('Minimum rise');
  await userEvent.clear(increase);
  await userEvent.type(increase, '0.5');
  expect(screen.getByText('Enter a number from 1 to 1,000.')).toBeDefined();
  expect(increase.getAttribute('aria-invalid')).toBe('true');
  await userEvent.clear(increase);
  await userEvent.type(increase, 'twenty');
  expect(screen.getByText('Enter a number, for example 20 or 3.5.')).toBeDefined();
  // A save with an invalid limit focuses the field and says why.
  const update = vi.spyOn(api, 'updateRule');
  await userEvent.click(screen.getByRole('button', { name: 'Save limits' }));
  expect(update).not.toHaveBeenCalled();
  expect(document.activeElement).toBe(increase);
  expect(await screen.findByText('Not saved. Enter a number, for example 20 or 3.5.')).toBeDefined();
  // The error takes the place of the help text, so a screen reader reads only the error.
  expect(increase.getAttribute('aria-describedby')).toBe(screen.getByText('Enter a number, for example 20 or 3.5.').id);
});

test('with the number format de-DE, a limit takes a decimal comma and refuses a decimal point and thousands separators', async () => {
  const update = vi.spyOn(api, 'updateRule').mockResolvedValue({ rule: withValues(spikeRule, { min_increase_percent: '12.5' }) });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />, { locale: 'de-DE' });
  const increase = await screen.findByLabelText<HTMLInputElement>('Minimum rise');
  await userEvent.clear(increase);
  await userEvent.type(increase, '12.5');
  expect(screen.getByText('Use "," before the decimals, for example 3,5.')).toBeDefined();
  await userEvent.clear(increase);
  await userEvent.type(increase, '1.000');
  expect(screen.getByText('Enter the number without thousands separators, for example 1000 or 3,5.')).toBeDefined();
  await userEvent.clear(increase);
  await userEvent.type(increase, 'zwanzig');
  expect(screen.getByText('Enter a number, for example 20 or 3,5.')).toBeDefined();
  await userEvent.clear(increase);
  await userEvent.type(increase, '12,5');
  expect(increase.getAttribute('aria-invalid')).toBe('false');
  await userEvent.click(screen.getByRole('button', { name: 'Save limits' }));
  // The API gets a decimal with a point, and the field shows the saved value in the number format.
  expect(update).toHaveBeenCalledWith('anomaly.spike', { enabled: true, params: { min_increase_percent: '12.5', min_history_days: '21' } });
  await waitFor(() => {
    expect(increase.value).toBe('12,5');
  });
});

test('with the number format de-DE, Save limits is off while a limit has a format error, and a press saves nothing', async () => {
  const update = vi.spyOn(api, 'updateRule');
  renderWithApp(<RulesSection onUnsaved={() => undefined} />, { locale: 'de-DE' });
  const increase = await screen.findByLabelText('Minimum rise');
  const save = screen.getByRole('button', { name: 'Save limits' });
  await userEvent.clear(increase);
  await userEvent.type(increase, '12.5');
  expect(save.getAttribute('aria-disabled')).toBe('true');
  await userEvent.click(save);
  expect(update).not.toHaveBeenCalled();
  expect(document.activeElement).toBe(increase);
  expect(await screen.findByText('Not saved. Use "," before the decimals, for example 3,5.')).toBeDefined();
  await userEvent.clear(increase);
  await userEvent.type(increase, '12,5');
  expect(save.getAttribute('aria-disabled')).toBe('false');
});

test('with the number format en-US, a limit refuses a decimal comma and thousands separators', async () => {
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const increase = await screen.findByLabelText('Minimum rise');
  await userEvent.clear(increase);
  await userEvent.type(increase, '12,5');
  expect(screen.getByText('Use "." before the decimals, for example 3.5.')).toBeDefined();
  await userEvent.clear(increase);
  await userEvent.type(increase, '1,000');
  expect(screen.getByText('Enter the number without thousands separators, for example 1000 or 3.5.')).toBeDefined();
});

test('the switch shows the state of the rule, and a turned-off rule says that its findings stay', async () => {
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [{ ...spikeRule, enabled: false }],
  });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const toggle = await screen.findByRole('checkbox', { name: 'Spikes Off' });
  expect(toggle.parentElement?.textContent).toBe('Off');
  expect(screen.getByText('Off. Its findings stay in the list.')).toBeDefined();
});

test('reset sends no limits, and the switch turns the rule off', async () => {
  const update = vi.spyOn(api, 'updateRule').mockResolvedValue({ rule: spikeRule });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  await userEvent.click(await screen.findByRole('button', { name: 'Reset to default' }));
  expect(update).toHaveBeenLastCalledWith('anomaly.spike', { enabled: true, params: {} });

  await userEvent.click(screen.getByRole('checkbox', { name: /^Spikes (On|Off)$/ }));
  expect(update).toHaveBeenLastCalledWith('anomaly.spike', { enabled: false, params: { min_history_days: '21' } });
});

test('lists active suppressions and deletes one', async () => {
  const suppression = {
    id: 'sup-1',
    rule_id: 'anomaly.spike',
    rule_name: 'Spikes',
    scope: { filters: [{ dimension: 'service', values: ['Object Storage'] }] },
    reason: 'expected' as const,
    created_at: '2026-10-02T10:00:00Z',
    source_finding_key: 'anomaly.spike.0123456789abcdef',
    source_finding_title: 'Object Storage cost increased 42 % on Aug 26',
    hidden_count: 3,
  };
  vi.spyOn(api, 'suppressions').mockResolvedValueOnce({ suppressions: [suppression] }).mockResolvedValue({ suppressions: [] });
  const remove = vi.spyOn(api, 'deleteSuppression').mockResolvedValue();
  const restore = vi.spyOn(api, 'restoreSuppression').mockResolvedValue(suppression);
  renderWithApp(<SuppressionsSection />);
  expect(await screen.findByText('service is Object Storage')).toBeDefined();
  expect(screen.getByText('No expiry')).toBeDefined();
  expect(
    screen
      .getByRole('link', {
        name: 'Object Storage cost increased 42 % on Aug 26',
      })
      .getAttribute('href'),
  ).toBe('/findings/anomaly.spike.0123456789abcdef');
  await userEvent.click(
    screen.getByRole('button', {
      name: 'Delete the suppression for Spikes, service is Object Storage',
    }),
  );
  expect(remove).toHaveBeenCalledWith('sup-1');
  // The row disappears, so focus goes to "Undo". After the undo, focus goes to the heading of the section.
  expect(await screen.findByText(/^No active suppressions\./)).toBeDefined();
  const undo = await screen.findByRole('button', { name: 'Undo' });
  expect(screen.getByText('Deleted the suppression. 3 findings are open again.')).toBeDefined();
  expect(document.activeElement).toBe(undo);
  await userEvent.click(undo);
  expect(restore).toHaveBeenCalledWith('sup-1');
  await waitFor(() => {
    expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Suppressions' }));
  });
});

test('tells the screen when a rule has limits that are not saved', async () => {
  const onUnsaved = vi.fn();
  renderWithApp(<RulesSection onUnsaved={onUnsaved} />);
  const increase = await screen.findByLabelText('Minimum rise');
  await userEvent.type(increase, '5');
  expect(onUnsaved).toHaveBeenLastCalledWith('anomaly.spike', true);
  await userEvent.type(increase, '{Backspace}');
  expect(onUnsaved).toHaveBeenLastCalledWith('anomaly.spike', false);
});

test('the turned-off note shows on the line of the rule name, so the rows below do not move', async () => {
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [{ ...spikeRule, enabled: false }] });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  const name = await screen.findByRole('heading', { name: 'Spikes' });
  expect(name.parentElement?.textContent).toBe('SpikesOff. Its findings stay in the list.');
});

test('the Kubernetes rule has a switch and limits like the other rules', async () => {
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [
      {
        ...spikeRule,
        id: 'optimize.k8s_requests',
        kind: 'continuous',
        type: 'optimize',
        name: 'Kubernetes requests',
        description: 'Kubernetes workloads that request much more CPU or memory than they use.',
        requires: ['kubernetes'],
        last_run: { run_id: 14, rule_id: 'optimize.k8s_requests', version: '1.0', status: 'missing_data', reason: 'Needs Kubernetes requests, usage, and allocated cost.', needs: ['kubernetes'], params: {}, finding_count: 0 },
      },
    ],
  });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  expect(await screen.findByRole('checkbox', { name: 'Kubernetes requests On' })).toBeDefined();
  expect(screen.getByText(/Needs Kubernetes requests, usage, and allocated cost\./)).toBeDefined();
  expect(screen.getByRole('button', { name: /Save limits/ })).toBeDefined();
});

test('a plugin rule has the plugin label, and when its plugin is off, its switch is not available but its limits are', async () => {
  const update = vi.spyOn(api, 'updateRule');
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [{ ...spikeRule, id: 'custom.nat_gateway_cost', name: 'NAT gateway cost', plugin: 'nat_gateway_cost', plugin_state: 'off' }],
  });
  renderWithApp(<RulesSection onUnsaved={() => undefined} />);
  expect(await screen.findByText('Plugin nat_gateway_cost')).toBeDefined();
  const note = screen.getByText(/^Off\. Enable the plugin in/);
  expect(note.textContent).toBe('Off. Enable the plugin in Plugins.');
  expect(screen.getByRole('link', { name: 'Plugins' }).getAttribute('href')).toBe('#plugins');
  const toggle = screen.getByRole('checkbox', { name: 'NAT gateway cost Off' });
  expect(toggle.getAttribute('aria-disabled')).toBe('true');
  await userEvent.click(toggle);
  expect(update).not.toHaveBeenCalled();
  expect(screen.getByLabelText<HTMLInputElement>('Minimum rise').disabled).toBe(false);
});
