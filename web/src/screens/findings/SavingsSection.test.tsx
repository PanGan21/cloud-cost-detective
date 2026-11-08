import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { FindingDetail, SavingsEstimate } from '../../api/types.ts';
import { decodeSamplesTarget } from '../../state/records.ts';
import { firstValue, parseSearch } from '../../state/url.ts';
import { findingsCoverage, retentionDetail, retentionSavings, spikeRule, usd } from '../../test/findings.ts';
import { renderWithApp } from '../../test/render.tsx';
import { FindingDetailScreen } from './FindingDetailScreen.tsx';

const PATH = `/findings/${retentionDetail.key}`;
const windows = { resolved_on: '2026-10-31', before: { from: '2026-10-01', to: '2026-10-30' }, after: { from: '2026-11-07', to: '2026-12-06' }, needs_data_to: '2026-12-06', caveats: [] };
const yourSetting = { id: 'keep_days', text: 'Keep logs for', value: '30', unit: 'days', min: '7', max: '3650', default: '90', source: 'user_setting' } as const;

function withSavings(patch: Partial<SavingsEstimate>, finding: Partial<FindingDetail> = {}): FindingDetail {
  return { ...retentionDetail, ...finding, savings: { ...retentionSavings, ...patch } };
}

beforeEach(() => {
  vi.spyOn(api, 'coverage').mockResolvedValue(findingsCoverage);
  vi.spyOn(api, 'finding').mockResolvedValue(retentionDetail);
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule] });
  vi.spyOn(api, 'suppressions').mockResolvedValue({ suppressions: [] });
  vi.spyOn(api, 'analysisRuns').mockResolvedValue({ runs: [] });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function section(): HTMLElement {
  return screen.getByRole('region', { name: 'How we estimated this' });
}

test('shows the formula, the assumptions with their sources, the price, and the range', async () => {
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const estimate = await screen.findByRole('region', { name: 'How we estimated this' });
  expect(within(estimate).getByText(/avoidable_expected = 413\.20/)).toBeDefined();
  const rows = within(estimate).getAllByRole('listitem').map((row) => row.textContent);
  expect(rows[0]).toBe('Keep logs for90 daysDefaultChange');
  // An observed value has no "Change".
  expect(rows[1]).toBe('New logs each day31Observed');
  expect(within(estimate).getByText('Price: from your bill.')).toBeDefined();
  // "95.75 ──●── 395.96 USD a month": the ends of the range sit at the ends of the bar.
  expect(within(estimate).getByText('95.75')).toBeDefined();
  expect(within(estimate).getByText('395.96')).toBeDefined();
  expect(within(estimate).getByText(/USD a month$/)).toBeDefined();
  expect(within(estimate).getByText('191.50 USD')).toBeDefined();
  // The range shows once: an open optimization finding has no Impact section.
  expect(screen.queryByRole('region', { name: 'Impact' })).toBeNull();
});

test('"Change" opens a field in the row, and a value outside the range shows its error in the place of the range', async () => {
  const save = vi.spyOn(api, 'setAssumption');
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await userEvent.click(await screen.findByRole('button', { name: 'Change “Keep logs for”' }));
  const field = within(section()).getByRole('textbox', { name: 'Keep logs for' });
  expect(document.activeElement).toBe(field);
  expect(within(section()).getByText('Allowed: 7 to 3,650 whole days')).toBeDefined();

  await userEvent.clear(field);
  await userEvent.type(field, '4000');
  await userEvent.click(within(section()).getByRole('button', { name: 'Save' }));
  expect(within(section()).getByText('Use a value from 7 to 3,650.')).toBeDefined();
  expect(within(section()).queryByText('Allowed: 7 to 3,650 whole days')).toBeNull();
  expect(field.getAttribute('aria-invalid')).toBe('true');
  expect(document.activeElement).toBe(field);
  expect(save).not.toHaveBeenCalled();
});

test('a number of days must be whole, and the field says so before a request', async () => {
  const save = vi.spyOn(api, 'setAssumption').mockResolvedValue({ savings: retentionSavings, impact: usd('191.5'), priority: '103' });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await userEvent.click(await screen.findByRole('button', { name: 'Change “Keep logs for”' }));
  const field = within(section()).getByRole('textbox', { name: 'Keep logs for' });
  await userEvent.clear(field);
  await userEvent.type(field, '30.5{Enter}');
  expect(within(section()).getByText('Enter a whole number of days, for example 30.')).toBeDefined();
  expect(save).not.toHaveBeenCalled();
  // 30.0 is a whole number, so the page sends it, the same as the server accepts it.
  await userEvent.clear(field);
  await userEvent.type(field, '30.0{Enter}');
  expect(save).toHaveBeenCalledWith(retentionDetail.key, 'keep_days', '30.0');
});

test('with the number format de-DE, the field shows and takes a decimal comma', async () => {
  const headroom = { id: 'headroom', text: 'Headroom above peak use', value: '30', unit: 'percent', min: '0', max: '100', default: '30', source: 'default' } as const;
  vi.spyOn(api, 'finding').mockResolvedValue(withSavings({ assumptions: [headroom] }));
  const save = vi.spyOn(api, 'setAssumption').mockResolvedValue({ savings: retentionSavings, impact: usd('191.5'), priority: '103' });
  renderWithApp(<FindingDetailScreen />, { path: PATH, locale: 'de-DE' });
  await userEvent.click(await screen.findByRole('button', { name: 'Change “Headroom above peak use”' }));
  const field = within(section()).getByRole('textbox', { name: 'Headroom above peak use' });
  await userEvent.clear(field);
  await userEvent.type(field, '12.5{Enter}');
  expect(within(section()).getByText('Use "," before the decimals, for example 3,5.')).toBeDefined();
  expect(save).not.toHaveBeenCalled();
  await userEvent.clear(field);
  await userEvent.type(field, '12,5{Enter}');
  expect(save).toHaveBeenCalledWith(retentionDetail.key, 'headroom', '12.5');
});

test('a saved value updates the range at once, and focus returns to "Change"', async () => {
  const savings: SavingsEstimate = { ...retentionSavings, low: usd('150'), expected: usd('300'), high: usd('395.96'), assumptions: [yourSetting] };
  const changed = { ...retentionDetail, savings };
  const save = vi.spyOn(api, 'setAssumption').mockResolvedValue({ savings, impact: usd('300'), priority: '162' });
  const finding = vi.spyOn(api, 'finding').mockResolvedValueOnce(retentionDetail).mockResolvedValue(changed);
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await userEvent.click(await screen.findByRole('button', { name: 'Change “Keep logs for”' }));
  const field = within(section()).getByRole('textbox', { name: 'Keep logs for' });
  await userEvent.clear(field);
  await userEvent.type(field, '30{Enter}');

  expect(save).toHaveBeenCalledWith(retentionDetail.key, 'keep_days', '30');
  expect(await within(section()).findByText('150.00')).toBeDefined();
  expect(within(section()).getByText('Your setting')).toBeDefined();
  expect(document.activeElement).toBe(within(section()).getByRole('button', { name: 'Change “Keep logs for”' }));
  // The finding loads again for the new line of its history.
  await waitFor(() => {
    expect(finding).toHaveBeenCalledTimes(2);
  });
});

test('"Reset" shows only for your setting and deletes the change', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(
    withSavings({ assumptions: [yourSetting] }),
  );
  const reset = vi.spyOn(api, 'resetAssumption').mockResolvedValue({ savings: retentionSavings, impact: usd('191.5'), priority: '103' });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await userEvent.click(await screen.findByRole('button', { name: 'Reset “Keep logs for” to the default' }));
  expect(reset).toHaveBeenCalledWith(retentionDetail.key, 'keep_days');
});

test('a value that the server refuses shows the fix at the field', async () => {
  vi.spyOn(api, 'setAssumption').mockRejectedValue(
    new ApiError('problem', 422, { type: 'about:blank', title: 'Invalid', status: 422, detail: 'keep_days must be 7 or more.', fix: 'Use a value from 7 to 3,650.' }),
  );
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await userEvent.click(await screen.findByRole('button', { name: 'Change “Keep logs for”' }));
  const field = within(section()).getByRole('textbox', { name: 'Keep logs for' });
  await userEvent.clear(field);
  await userEvent.type(field, '10{Enter}');
  expect(await within(section()).findByText('Use a value from 7 to 3,650.')).toBeDefined();
  expect(field.getAttribute('aria-invalid')).toBe('true');
});

test('Escape closes the field and returns focus to "Change"', async () => {
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const change = await screen.findByRole('button', { name: 'Change “Keep logs for”' });
  await userEvent.click(change);
  await userEvent.keyboard('{Escape}');
  expect(within(section()).queryByRole('textbox')).toBeNull();
  expect(document.activeElement).toBe(within(section()).getByRole('button', { name: 'Change “Keep logs for”' }));
});

test('with no price data, the section says so and links to the prices in Settings', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({
    ...retentionDetail,
    savings_range: { price_source: 'none' },
    savings: { baseline_cost: usd('413.2'), formula: '', assumptions: [], price_source: 'none', status: 'potential' },
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const estimate = await screen.findByRole('region', { name: 'How we estimated this' });
  expect(within(estimate).getByText(/^Savings not estimated\. The tool has no price data for this resource\./)).toBeDefined();
  expect(within(estimate).getByRole('link', { name: 'Add a price in Settings to get an estimate.' }).getAttribute('href')).toBe('/settings#prices');
});

test('a user price names the type, and the list price has its own words', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(withSavings({ price_source: 'user_price', price_source_detail: 'vm-standard-2' }));
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText('Price: your price for vm-standard-2.')).toBeDefined();
});

test('allocated cost names the parts of the workload cost', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(
    withSavings({ price_source: 'allocated_cost', price_source_detail: 'Allocated cost of checkout: CPU 304.40 USD and memory 152.20 USD a month' }),
  );
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText('Allocated cost of checkout: CPU 304.40 USD and memory 152.20 USD a month.')).toBeDefined();
});

test('after "Mark resolved", the page says until when measured savings need data', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(
    withSavings({ measured: { ...windows, status: 'waiting' } }, { status: 'resolved' }),
  );
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText('Measured savings need complete data up to Dec 6, 2026.')).toBeDefined();
});

test('a measured result shows the value, the value for each unit, and the caveats', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(
    withSavings(
      {
        measured: {
          ...windows,
          status: 'measured',
          value: usd('214'),
          value_per_unit: usd('180'),
          unit: 'GB-month',
          confidence: 'medium',
          caveats: ['Usage grew 12 % in the same period'],
        },
      },
      { status: 'resolved' },
    ),
  );
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const impact = await screen.findByRole('region', { name: 'Impact' });
  await within(impact).findByText('Usage grew 12 % in the same period');
  expect(impact.textContent).toContain('214.00 USD a month, measured');
  expect(impact.textContent).toContain('From the cost for each GB-month: 180.00 USD a month. This value ignores the change in usage.');
  expect(impact.textContent).toContain('Confidence of the measurement: Medium');
});

test('a result that the tool cannot measure says why', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(
    withSavings({ measured: { ...windows, status: 'not_measurable', reason: 'prod-main has no data on 3 days of the after window.' } }, { status: 'resolved' }),
  );
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText('Not measurable: prod-main has no data on 3 days of the after window.')).toBeDefined();
});

test('a metric evidence item opens its samples, and an inventory item its record', async () => {
  const { router } = renderWithApp(<FindingDetailScreen />, { path: PATH });
  await userEvent.click(await screen.findByRole('link', { name: 'See samples' }));
  const target = decodeSamplesTarget(firstValue(parseSearch(router.state.location.searchStr), 'records') ?? '');
  expect(target).toEqual({
    kind: 'metric_samples',
    title: 'Stored size, last 6 weeks',
    context: [retentionDetail.title],
    request: { resource: 'logs-archive-eu', metric: 'storage_used_bytes', period: { from: '2026-08-28', to: '2026-10-08' }, limit: 100 },
  });
  expect(screen.getByRole('link', { name: 'See record' })).toBeDefined();
});

test('an evidence value in bytes shows with a decimal unit', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({
    ...retentionDetail,
    evidence: [{ id: 'E1', label: 'Stored size', value: { number: '5114145696122.4', unit: 'bytes' } }],
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText(/^5\.1\sTB$/)).toBeDefined();
});

test('a changed assumption has its own line in the history', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({
    ...retentionDetail,
    history: [...retentionDetail.history, { at: '2026-10-12T08:00:00Z', assumption: { note: 'Changed "Keep logs for" from 90 to 30 days.' } }],
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const history = await screen.findByRole('region', { name: 'History' });
  expect(within(history).getByText('Changed "Keep logs for" from 90 to 30 days.')).toBeDefined();
});

test('with the number format de-DE, the history line of a changed assumption shows a decimal comma', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({
    ...retentionDetail,
    history: [...retentionDetail.history, { at: '2026-10-12T08:00:00Z', assumption: { note: 'Changed "Headroom above peak use" from 30 to 12.5 %.' } }],
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH, locale: 'de-DE' });
  const history = await screen.findByRole('region', { name: 'History' });
  expect(within(history).getByText('Changed "Headroom above peak use" from 30 to 12,5 %.')).toBeDefined();
});

test('the difference of an optimization finding is no cost increase, so it has no "+" and no red', async () => {
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const saw = await screen.findByRole('region', { name: 'What we saw' });
  const difference = within(saw).getByText('64.00 USD');
  expect(difference.className).not.toContain('up');
});

test('a utilization finding compares with the limit of the rule, and its difference is in points', async () => {
  const observation = { ...retentionDetail.observation, observed: { number: '18', unit: '%' }, difference: { text: '22 points below the limit' }, chart_limit: { number: '40', unit: '%' } };
  delete observation.baseline;
  delete observation.change_ratio;
  vi.spyOn(api, 'finding').mockResolvedValue({ ...retentionDetail, observation });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const saw = await screen.findByRole('region', { name: 'What we saw' });
  const facts = Array.from(saw.querySelectorAll('dt'), (term) => `${term.textContent}: ${term.nextElementSibling?.textContent ?? ''}`);
  expect(facts).toContain('Limit of the rule: 40\u00a0%');
  expect(facts).toContain('Difference: 22 points below the limit');
  expect(facts.some((fact) => fact.startsWith('Baseline'))).toBe(false);
});

test('a limit in another unit than the chart line shows in the unit of the observed value', async () => {
  const observation = {
    ...retentionDetail.observation,
    observed: { number: '25', unit: '%' },
    difference: { text: '25 points below the limit' },
    limit: { number: '50', unit: '%' },
    chart_limit: { number: '2', unit: 'cores' },
  };
  delete observation.baseline;
  delete observation.change_ratio;
  vi.spyOn(api, 'finding').mockResolvedValue({ ...retentionDetail, observation });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const saw = await screen.findByRole('region', { name: 'What we saw' });
  const facts = Array.from(saw.querySelectorAll('dt'), (term) => `${term.textContent}: ${term.nextElementSibling?.textContent ?? ''}`);
  expect(facts).toContain('Limit of the rule: 50\u00a0%');
  expect(facts).toContain('Difference: 25 points below the limit');
});

test('a total shows the decimals of its currency', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(
    withSavings({
      assumptions: [{ id: 'cpu_cost', text: 'Allocated CPU cost each month', value: '116.8896', unit: 'amount', currency: 'USD', default: '', source: 'observed' }],
    }),
  );
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const estimate = await screen.findByRole('region', { name: 'How we estimated this' });
  expect(within(estimate).getAllByRole('listitem')[0]?.textContent).toBe('Allocated CPU cost each month116.89 USDObserved');
});

test('a money assumption shows two more decimals than its currency, a number one decimal, and the type field its suggestions', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(
    withSavings({
      assumptions: [
        { id: 'price', text: 'Price for each hour', value: '0.23', unit: 'money', currency: 'USD', min: '0', max: '1000', default: '0.23', source: 'default' },
        { id: 'volume', text: 'Volume each month', value: '233.7792', unit: 'number', default: '', source: 'observed' },
        { id: 'smaller_type', text: 'Smaller type', value: '', unit: 'text', default: '', source: 'default' },
      ],
      type_suggestions: ['vm-standard-2', 'vm-standard-1'],
    }),
  );
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const estimate = await screen.findByRole('region', { name: 'How we estimated this' });
  expect(within(estimate).getByText('0.2300 USD')).toBeDefined();
  expect(within(estimate).getByText('233.8')).toBeDefined();
  await userEvent.click(within(estimate).getByRole('button', { name: 'Change “Price for each hour”' }));
  expect(within(estimate).getByText('Allowed: 0 to 1,000 USD')).toBeDefined();
  await userEvent.keyboard('{Escape}');
  await userEvent.click(within(estimate).getByRole('button', { name: 'Change “Smaller type”' }));
  expect(Array.from(estimate.querySelectorAll('datalist option'), (option) => option.getAttribute('value'))).toEqual(['vm-standard-2', 'vm-standard-1']);
});

test('a finding with no baseline shows no baseline and no difference', async () => {
  const observation = { ...retentionDetail.observation };
  delete observation.baseline;
  delete observation.difference;
  vi.spyOn(api, 'finding').mockResolvedValue({ ...retentionDetail, observation });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const saw = await screen.findByRole('region', { name: 'What we saw' });
  expect(within(saw).queryByText('Baseline')).toBeNull();
  expect(within(saw).queryByText('Difference')).toBeNull();
});
