import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { FindingDetail, ReviewEvent, TrendResponse } from '../../api/types.ts';
import { firstValue, parseSearch } from '../../state/url.ts';
import { decodeRecordsTarget } from '../../state/records.ts';
import { findingsCoverage, spikeDetail, spikeRule, usd } from '../../test/findings.ts';
import { ScreenTitleContext } from '../../components/AppShellPage.ts';
import { renderWithApp } from '../../test/render.tsx';
import { FindingDetailScreen } from './FindingDetailScreen.tsx';

const PATH = `/findings/${spikeDetail.key}`;
const suppression = {
  id: 'sup-1',
  rule_id: 'anomaly.spike',
  rule_name: 'Spikes',
  scope: spikeDetail.scope,
  reason: 'expected' as const,
  created_at: '2026-10-02T10:00:00Z',
  source_finding_key: spikeDetail.key,
  source_finding_title: spikeDetail.title,
  hidden_count: 1,
};
const day = (date: string, amount: string) => ({ start: date, end: date, day_count: 1, provisional: false, amount: usd(amount) });
const trend: TrendResponse = {
  query_ref: { function: 'trend', params: {} },
  measure: 'effective',
  grain: 'day',
  period: { period: { from: '2026-08-25', to: '2026-08-29' }, day_count: 5, days_with_data: 5, provisional_days: 0, partial: false },
  reads_records: false,
  groups: [
    {
      currency: 'USD',
      cost_kind: 'actual',
      series: [{ points: [day('2026-08-25', '45'), day('2026-08-26', '66'), day('2026-08-27', '67'), day('2026-08-28', '66'), day('2026-08-29', '44')] }],
    },
  ],
};

function reviewEvent(patch: Partial<ReviewEvent>): ReviewEvent {
  return { id: 'rev-1', at: '2026-10-12T08:00:00Z', action: 'acknowledge', ...patch };
}

function reviewed(status: FindingDetail['status'], event: ReviewEvent): FindingDetail {
  return { ...spikeDetail, status, history: [...spikeDetail.history, { at: event.at, review: event }] };
}

beforeEach(() => {
  vi.spyOn(api, 'coverage').mockResolvedValue(findingsCoverage);
  vi.spyOn(api, 'finding').mockResolvedValue(spikeDetail);
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule] });
  vi.spyOn(api, 'trend').mockResolvedValue(trend);
  vi.spyOn(api, 'suppressions').mockResolvedValue({ suppressions: [] });
  vi.spyOn(api, 'plugins').mockResolvedValue({ folder: '/home/ana/.cloud-cost-detective/plugins', plugins: [], problems: [] });
});

// The text of an element with the tag, also when the text has more than one element.
function byText(tag: string, text: string) {
  return (_: string, element: Element | null) => element?.tagName === tag && element.textContent === text;
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

test('explains the finding with evidence, impact, confidence, risk, next steps, and history', async () => {
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  expect(await screen.findByRole('heading', { level: 1, name: spikeDetail.title })).toBeDefined();
  expect(api.finding).toHaveBeenCalledWith(spikeDetail.key);
  expect(screen.getByText('Open.')).toBeDefined();
  expect(screen.getByText(byText('P', 'Scope: cloud provider is aws, account is prod-main, service is Object Storage, currency is USD'))).toBeDefined();
  expect(screen.getByText('A spike that repeats adds about 64 USD each time.')).toBeDefined();
  expect(
    await screen.findByText((_, element) => element?.tagName === 'P' && element.textContent === '+64.00 USD, one-time, ended Aug\u00a028'),
  ).toBeDefined();
  expect(screen.getByRole('heading', { name: 'Confidence: High' })).toBeDefined();
  expect(screen.getByRole('heading', { name: 'Change risk: Low' })).toBeDefined();
  expect(screen.getByText('The retention setting of logs-archive-eu.')).toBeDefined();
  expect(screen.getByText('No steps exist for this cloud provider, so these steps are generic.')).toBeDefined();
  expect(screen.getByText('This tool does not change your infrastructure.')).toBeDefined();
  expect(screen.getByText('Found by analysis run 14')).toBeDefined();
  // The limit shows with the label and the unit of the rule settings.
  const limits = await screen.findByRole('heading', { name: 'Limits used' });
  expect(limits.parentElement?.textContent).toBe('Limits usedMinimum rise20\u00a0%');
  // The chart marks the period of the finding with the number of the evidence item for that period.
  expect(await screen.findByText('The mark E1 shows the period of the finding, Aug 26 to Aug 28, 2026.')).toBeDefined();
  expect(screen.getByText('Daily cost')).toBeDefined();
});

test('an evidence item opens the records behind it', async () => {
  const { router } = renderWithApp(<FindingDetailScreen />, { path: PATH });
  const evidence = await screen.findByRole('heading', { name: 'Evidence' });
  const list = within(evidence.parentElement ?? document.body);
  expect(list.getByText('Largest resource')).toBeDefined();
  expect(list.getByText('logs-archive-eu')).toBeDefined();

  await userEvent.click(list.getByRole('link', { name: 'E1: See records' }));
  const encoded = firstValue(parseSearch(router.state.location.searchStr), 'records');
  const target = encoded === undefined ? undefined : decodeRecordsTarget(encoded);
  expect(target?.amount).toEqual(usd('199'));
  expect(target?.periods).toEqual([{ from: '2026-08-26', to: '2026-08-28' }]);
  expect(target?.scope).toEqual({ filters: [{ dimension: 'service', values: ['Object Storage'] }], currencies: ['USD'] });
});

test('acknowledge shows an undo message for 10 seconds, and undo restores the finding', async () => {
  const event = reviewEvent({});
  const review = vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('acknowledged', event) });
  const undo = vi.spyOn(api, 'undoReview').mockResolvedValue(spikeDetail);
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Acknowledge' }));
  expect(review).toHaveBeenCalledWith(spikeDetail.key, { action: 'acknowledge' });
  expect(await screen.findByText('Acknowledged on Oct 12, 2026.', { selector: 'header p' })).toBeDefined();
  const message = screen.getByText('Acknowledged.').parentElement;
  expect(message?.getAttribute('role')).toBe('status');

  await userEvent.click(within(message ?? document.body).getByRole('button', { name: 'Undo' }));
  expect(undo).toHaveBeenCalledWith(spikeDetail.key, 'rev-1');
  expect(await screen.findByText('Open.')).toBeDefined();
  expect(screen.queryByText('Acknowledged.')).toBeNull();
});

test('focus moves to undo after a review and back to the review actions after the undo', async () => {
  const event = reviewEvent({});
  vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('acknowledged', event) });
  vi.spyOn(api, 'undoReview').mockResolvedValue(spikeDetail);
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Acknowledge' }));
  const message = (await screen.findByText('Acknowledged.')).parentElement ?? document.body;
  const undo = within(message).getByRole('button', { name: 'Undo' });
  expect(document.activeElement).toBe(undo);

  await userEvent.click(undo);
  const acknowledge = await screen.findByRole('button', { name: 'Acknowledge' });
  await waitFor(() => {
    expect(document.activeElement).toBe(acknowledge);
  });
});

test('the undo button reads the result of the action', async () => {
  const event = reviewEvent({});
  vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('acknowledged', event) });
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Acknowledge' }));
  const message = await screen.findByText('Acknowledged.');
  const undo = within(message.parentElement ?? document.body).getByRole('button', { name: 'Undo' });
  expect(undo.getAttribute('aria-describedby')).toBe(message.id);
});

test('a failed undo keeps the undo message and its focus, and says what went wrong', async () => {
  const event = reviewEvent({});
  vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('acknowledged', event) });
  const undo = vi.spyOn(api, 'undoReview').mockRejectedValueOnce(new Error('The server stopped.')).mockResolvedValue(spikeDetail);
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Acknowledge' }));
  const message = (await screen.findByText('Acknowledged.')).parentElement ?? document.body;
  const button = within(message).getByRole('button', { name: 'Undo' });
  await userEvent.click(button);
  expect(await screen.findByText('The server stopped.')).toBeDefined();
  expect(document.activeElement).toBe(button);

  await userEvent.click(button);
  expect(undo).toHaveBeenCalledTimes(2);
  const acknowledge = await screen.findByRole('button', { name: 'Acknowledge' });
  await waitFor(() => {
    expect(document.activeElement).toBe(acknowledge);
  });
});

test('focus goes to the first review action when the undo message goes away', async () => {
  const event = reviewEvent({});
  vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('acknowledged', event) });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const acknowledge = await screen.findByRole('button', { name: 'Acknowledge' });
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'], shouldAdvanceTime: true });
  await userEvent.click(acknowledge);
  const message = (await screen.findByText('Acknowledged.')).parentElement ?? document.body;
  expect(document.activeElement).toBe(within(message).getByRole('button', { name: 'Undo' }));

  // act runs the effects of the timer, so the focus has moved before the test checks it.
  await act(() => vi.advanceTimersByTimeAsync(10_000));
  await waitFor(() => {
    expect(screen.queryByText('Acknowledged.')).toBeNull();
  });
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Reopen' }));
});

test('focus goes to "Reopen" when the undo message of a resolved finding goes away', async () => {
  const event = reviewEvent({ action: 'resolve' });
  vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('resolved', event) });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const resolve = await screen.findByRole('button', { name: 'Mark resolved' });
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'], shouldAdvanceTime: true });
  await userEvent.click(resolve);
  expect(await screen.findByText('Marked resolved.')).toBeDefined();

  await act(() => vi.advanceTimersByTimeAsync(10_000));
  await waitFor(() => {
    expect(screen.queryByText('Marked resolved.')).toBeNull();
  });
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Reopen' }));
});

test('a finding that a suppression hides shows the suppression and can delete it', async () => {
  const suppression = {
    id: 'sup-1',
    rule_id: 'anomaly.spike',
    rule_name: 'Spikes',
    scope: spikeDetail.scope,
    reason: 'expected' as const,
    created_at: '2026-10-02T10:00:00Z',
    source_finding_key: spikeDetail.key,
    source_finding_title: spikeDetail.title,
    hidden_count: 1,
  };
  const event = reviewEvent({ action: 'dismiss', reason: 'expected', suppression_id: 'sup-1' });
  const finding = vi.spyOn(api, 'finding').mockResolvedValue({ ...reviewed('dismissed', event), suppression });
  const remove = vi.spyOn(api, 'deleteSuppression').mockResolvedValue();
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  const actions = await screen.findByRole('complementary', { name: 'Review' });
  expect(within(actions).getByText(`Hidden by the suppression from “${spikeDetail.title}”, with no expiry.`, { exact: false })).toBeDefined();
  expect(within(actions).queryByRole('button', { name: 'Acknowledge' })).toBeNull();
  const calls = finding.mock.calls.length;
  await userEvent.click(within(actions).getByRole('button', { name: 'Delete suppression' }));
  expect(remove).toHaveBeenCalledWith('sup-1');
  // The detail comes again, because the suppression no longer hides it.
  await waitFor(() => {
    expect(finding.mock.calls.length).toBeGreaterThan(calls);
  });
});

test('deleting a suppression shows an undo message, and undo restores the suppression', async () => {
  vi.spyOn(api, 'finding').mockResolvedValueOnce({ ...spikeDetail, suppression }).mockResolvedValue(spikeDetail);
  vi.spyOn(api, 'deleteSuppression').mockResolvedValue();
  const restore = vi.spyOn(api, 'restoreSuppression').mockResolvedValue(suppression);
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Delete suppression' }));
  const message = (await screen.findByText('Deleted the suppression. 1 finding is open again.')).parentElement ?? document.body;
  const undo = within(message).getByRole('button', { name: 'Undo' });
  await waitFor(() => {
    expect(document.activeElement).toBe(undo);
  });

  await userEvent.click(undo);
  expect(restore).toHaveBeenCalledWith('sup-1');
  expect(await screen.findByText('Restored the suppression. It hides 1 finding again.')).toBeDefined();
  // The undo button disappears, so focus returns to the first review action.
  await waitFor(() => {
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Acknowledge' }));
  });
});

test('a failed delete of a suppression says what went wrong next to the button', async () => {
  const suppression = {
    id: 'sup-1',
    rule_id: 'anomaly.spike',
    rule_name: 'Spikes',
    scope: spikeDetail.scope,
    reason: 'expected' as const,
    created_at: '2026-10-02T10:00:00Z',
    source_finding_key: spikeDetail.key,
    source_finding_title: spikeDetail.title,
    hidden_count: 1,
  };
  vi.spyOn(api, 'finding').mockResolvedValue({ ...spikeDetail, suppression });
  vi.spyOn(api, 'deleteSuppression').mockRejectedValue(new Error('The server stopped.'));
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  const button = await screen.findByRole('button', { name: 'Delete suppression' });
  await userEvent.click(button);
  const problem = await screen.findByRole('alert');
  expect(problem.textContent).toContain('The server stopped.');
  expect(document.activeElement).toBe(button);
});

test('a resolved finding shows its review in the margin, and "Reopen" reverses it', async () => {
  const event = reviewEvent({ action: 'resolve' });
  vi.spyOn(api, 'finding').mockResolvedValue(reviewed('resolved', event));
  const undo = vi.spyOn(api, 'undoReview').mockResolvedValue(spikeDetail);
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  const actions = await screen.findByRole('complementary', { name: 'Review' });
  // The line under the title says the status and its date, so the margin does not say it again.
  expect(screen.getByText('Resolved on Oct 12, 2026.', { selector: 'header p' })).toBeDefined();
  expect(within(actions).queryByText('Resolved on Oct 12, 2026.')).toBeNull();
  expect(within(actions).queryByRole('button', { name: 'Mark resolved' })).toBeNull();
  await userEvent.click(within(actions).getByRole('button', { name: 'Reopen' }));
  expect(undo).toHaveBeenCalledWith(spikeDetail.key, 'rev-1');
  expect(await screen.findByText('Reopened.')).toBeDefined();
});

test('"Reopen" says the status when the finding goes back to acknowledged', async () => {
  const acknowledge = reviewEvent({ id: 'rev-1' });
  const resolve = reviewEvent({ id: 'rev-2', action: 'resolve', at: '2026-10-13T08:00:00Z' });
  vi.spyOn(api, 'finding').mockResolvedValue({ ...reviewed('resolved', resolve), history: [...spikeDetail.history, { at: acknowledge.at, review: acknowledge }, { at: resolve.at, review: resolve }] });
  vi.spyOn(api, 'undoReview').mockResolvedValue(reviewed('acknowledged', acknowledge));
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Reopen' }));
  expect(await screen.findByText('Undone. The finding is acknowledged.')).toBeDefined();
});

test('a failed restore of a suppression keeps the undo message, and says what went wrong', async () => {
  vi.spyOn(api, 'finding').mockResolvedValueOnce({ ...spikeDetail, suppression }).mockResolvedValue(spikeDetail);
  vi.spyOn(api, 'deleteSuppression').mockResolvedValue();
  vi.spyOn(api, 'restoreSuppression').mockRejectedValue(new Error('The server stopped.'));
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Delete suppression' }));
  const undo = await screen.findByRole('button', { name: 'Undo' });
  await userEvent.click(undo);
  expect(await screen.findByText(/The server stopped\./)).toBeDefined();
  expect(screen.getByRole('button', { name: 'Undo' })).toBe(undo);
});

test('a review after a suppression delete shows only its own undo message', async () => {
  const event = reviewEvent({});
  vi.spyOn(api, 'finding').mockResolvedValueOnce({ ...spikeDetail, suppression }).mockResolvedValue(spikeDetail);
  vi.spyOn(api, 'deleteSuppression').mockResolvedValue();
  vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('acknowledged', event) });
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Delete suppression' }));
  expect(await screen.findByText('Deleted the suppression. 1 finding is open again.')).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Acknowledge' }));
  expect(await screen.findByText('Acknowledged.')).toBeDefined();
  expect(screen.queryByText('Deleted the suppression. 1 finding is open again.')).toBeNull();
  expect(screen.getAllByRole('button', { name: 'Undo' })).toHaveLength(2);
});

test('a limit in money shows the currency of the finding', async () => {
  const minAmount = { name: 'min_amount', label: 'Minimum amount', explanation: 'Smaller costs are noise.', unit: 'currency_units' as const, default: '5', value: '5', min: '0', max: '1000' };
  vi.spyOn(api, 'finding').mockResolvedValue({ ...spikeDetail, params: { min_amount: '5' } });
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [{ ...spikeRule, params: [minAmount] }],
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const limits = await screen.findByRole('heading', { name: 'Limits used' });
  await waitFor(() => {
    expect(limits.parentElement?.textContent).toBe('Limits usedMinimum amount5\u00a0USD');
  });
});

test('a limit of another rule names that rule', async () => {
  const idle = {
    ...spikeRule,
    id: 'optimize.idle_compute',
    name: 'Idle compute',
    params: [{ name: 'cpu_p95', label: 'CPU p95 limit', explanation: 'Below it, the server is idle.', unit: 'percent' as const, default: '5', value: '5' }],
  };
  vi.spyOn(api, 'finding').mockResolvedValue({ ...spikeDetail, params: { 'optimize.idle_compute.cpu_p95': '5' } });
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule, idle] });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const limits = await screen.findByRole('heading', { name: 'Limits used' });
  await waitFor(() => {
    expect(limits.parentElement?.textContent).toBe('Limits usedIdle compute: CPU p95 limit5\u00a0%');
  });
});

test('a dismissed finding shows the reason and until when future findings are hidden', async () => {
  const event = reviewEvent({ action: 'dismiss', reason: 'expected', suppression_id: 'sup-1' });
  vi.spyOn(api, 'finding').mockResolvedValue(reviewed('dismissed', event));
  vi.spyOn(api, 'suppressions').mockResolvedValue({ suppressions: [{ ...suppression, expires_at: '2027-01-15T10:00:00Z' }] });
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  const actions = await screen.findByRole('complementary', { name: 'Review' });
  expect(screen.getByText('Dismissed on Oct 12, 2026.', { selector: 'header p' })).toBeDefined();
  expect(within(actions).getByText('Reason: expected cost.')).toBeDefined();
  expect(await within(actions).findByText('The suppression hides future findings for this scope until Jan 15, 2027.')).toBeDefined();
  expect(within(actions).getByRole('button', { name: 'Reopen' })).toBeDefined();
  expect(screen.getByText('Dismissed: expected cost. The suppression hides future findings for this scope until Jan 15, 2027.')).toBeDefined();
});

test('the review actions keep their order after acknowledge', async () => {
  const event = reviewEvent({});
  vi.spyOn(api, 'finding').mockResolvedValue(reviewed('acknowledged', event));
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  const actions = await screen.findByRole('complementary', { name: 'Review' });
  const labels = within(actions)
    .getAllByText(/^(Reopen|Dismiss…|Mark resolved)$/)
    .map((element) => element.textContent);
  expect(labels).toEqual(['Reopen', 'Dismiss…', 'Mark resolved']);
  expect(within(actions).getByRole('button', { name: 'Mark resolved' }).className).not.toContain('button-primary');
});

test('a value that is not a total opens its records under its label', async () => {
  const item = {
    id: 'E3',
    label: 'Weeks with growth, last 6 weeks',
    value: { number: '6', unit: 'weeks' },
    query_ref: { function: 'records' as const, params: { period: { from: '2026-08-28', to: '2026-10-08' }, scope: {} } },
  };
  vi.spyOn(api, 'finding').mockResolvedValue({ ...spikeDetail, evidence: [item] });
  const { router } = renderWithApp(<FindingDetailScreen />, { path: PATH });
  await userEvent.click(await screen.findByRole('link', { name: 'E3: See records' }));
  const encoded = firstValue(parseSearch(router.state.location.searchStr), 'records');
  const target = encoded === undefined ? undefined : decodeRecordsTarget(encoded);
  expect(target?.amount).toBeNull();
  expect(target?.title).toBe('Weeks with growth, last 6 weeks');
  expect(target?.context).toEqual([spikeDetail.title, 'Records used for this value']);
});

test('a cost for each unit shows 4 decimals in every place, and money can have a unit', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({
    ...spikeDetail,
    observation: {
      ...spikeDetail.observation,
      observed: { number: '0.23', unit: 'USD per hour' },
      baseline: { number: '0.2', unit: 'USD per hour' },
      difference: { number: '0.03', unit: 'USD per hour' },
    },
    evidence: [{ id: 'E2', label: 'Growth each week', value: { money: usd('1.29'), unit: 'a week' } }],
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const saw = (await screen.findByRole('heading', { name: 'What we saw' })).parentElement?.textContent ?? '';
  expect(saw).toContain('0.2300\u00a0USD per hour');
  expect(saw).toContain('0.2000\u00a0USD per hour');
  expect(saw).toContain('0.0300\u00a0USD per hour');
  expect(screen.getByRole('heading', { name: 'Evidence' }).parentElement?.textContent).toContain('1.29 USD\u00a0a week');
});

test('the tags of a resource show as pairs, with no escape characters', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({
    ...spikeDetail,
    evidence: [{ id: 'E5', label: 'Tags', value: { tags: [{ key: 'env', value: 'prod' }, { key: 'owner', value: 'x, team=evil' }] } }],
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await screen.findByRole('heading', { name: 'Evidence' });
  const evidence = screen.getByRole('heading', { name: 'Evidence' }).parentElement?.textContent ?? '';
  expect(evidence).toContain('env=prod, owner=x, team=evil');
  expect(evidence).not.toContain('\\');
});

test('the undo message goes away after 10 seconds', async () => {
  const event = reviewEvent({ action: 'resolve' });
  vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('resolved', event) });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const resolve = await screen.findByRole('button', { name: 'Mark resolved' });
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'], shouldAdvanceTime: true });
  await userEvent.click(resolve);
  expect(await screen.findByText('Marked resolved.')).toBeDefined();
  // The history also offers the undo, as long as the action is the latest one.
  expect(screen.getByText('Marked resolved', { selector: 'span' })).toBeDefined();
  await act(() => vi.advanceTimersByTimeAsync(9_000));
  expect(screen.getByText('Marked resolved.')).toBeDefined();
  await act(() => vi.advanceTimersByTimeAsync(1_500));
  await waitFor(() => {
    expect(screen.queryByText('Marked resolved.')).toBeNull();
  });
  expect(screen.getAllByRole('button', { name: 'Undo' })).toHaveLength(1);
});

test('dismissing as expected cost asks for the suppression duration', async () => {
  const event = reviewEvent({ action: 'dismiss', reason: 'expected', suppression_id: 'sup-1' });
  const review = vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('dismissed', event) });
  vi.spyOn(api, 'suppressions').mockResolvedValueOnce({ suppressions: [] }).mockResolvedValue({ suppressions: [suppression] });
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByText('Dismiss…'));
  const submit = screen.getByRole('button', { name: 'Dismiss finding' });
  expect(submit.getAttribute('aria-disabled')).toBe('true');
  await userEvent.click(screen.getByLabelText('Expected cost'));
  expect(screen.getByLabelText<HTMLInputElement>('90 days').checked).toBe(true);
  expect(screen.getByText(/stay hidden for 90 days/)).toBeDefined();
  await userEvent.click(screen.getByLabelText('No expiry'));
  expect(screen.getByText(/stay hidden until you delete the suppression/)).toBeDefined();
  await userEvent.click(submit);

  expect(review).toHaveBeenCalledWith(spikeDetail.key, { action: 'dismiss', reason: 'expected', suppress: 'no_expiry' });
  expect(await screen.findByText('Dismissed: expected cost. The suppression hides future findings for this scope. It does not expire.')).toBeDefined();
  // A dismissed finding has no review actions but "Reopen".
  expect(screen.queryByRole('button', { name: 'Acknowledge' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Reopen' })).toBeDefined();
});

test('dismissing for another reason needs the reason in words', async () => {
  const event = reviewEvent({ action: 'dismiss', reason: 'other', note: 'Load test' });
  const review = vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('dismissed', event) });
  vi.spyOn(api, 'suppressions').mockResolvedValueOnce({ suppressions: [] }).mockResolvedValue({ suppressions: [suppression] });
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByText('Dismiss…'));
  await userEvent.click(screen.getByLabelText('Other…'));
  const submit = screen.getByRole('button', { name: 'Dismiss finding' });
  await userEvent.click(submit);
  expect(review).not.toHaveBeenCalled();
  expect(screen.getByText('Write a reason to dismiss with Other.')).toBeDefined();
  expect(document.activeElement).toBe(screen.getByLabelText('Reason'));
  await userEvent.type(screen.getByLabelText('Reason'), ' Load test ');
  await userEvent.click(submit);
  expect(review).toHaveBeenCalledWith(spikeDetail.key, { action: 'dismiss', reason: 'other', note: 'Load test' });
});

test('Escape closes the dismiss menu', async () => {
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const label = await screen.findByText('Dismiss…');
  await userEvent.click(label);
  const menu = label.closest('details');
  expect(menu?.open).toBe(true);
  await userEvent.keyboard('{Escape}');
  expect(menu?.open).toBe(false);
  expect(document.activeElement).toBe(label);
});

test('an undone dismissal does not say that future findings are hidden', async () => {
  const event = reviewEvent({ action: 'dismiss', reason: 'expected', suppression_id: 'sup-1', undone_at: '2026-10-13T08:00:00Z' });
  vi.spyOn(api, 'finding').mockResolvedValue({ ...spikeDetail, history: [...spikeDetail.history, { at: event.at, review: event }] });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText('Dismissed: expected cost (undone on Oct 13, 2026)')).toBeDefined();
  expect(screen.queryByText(/The suppression hides future findings for this scope/)).toBeNull();
});

test('the history of a hidden finding does not repeat itself', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({
    ...spikeDetail,
    history: [{ at: '2026-10-02T09:12:00Z', run: { run_id: 10, kind: 'suppressed', note: 'Hidden by suppression' } }],
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText('Hidden by a suppression in analysis run 10')).toBeDefined();
});

test('a key that names no finding shows a page that says so, with a link to Findings', async () => {
  vi.spyOn(api, 'finding').mockRejectedValue(
    new ApiError('problem', 404, { type: 'about:blank', title: 'Not Found', status: 404, detail: 'This finding does not exist.', fix: 'Open the list.' }),
  );
  renderWithApp(<FindingDetailScreen />, { path: '/findings/nope' });
  expect(await screen.findByRole('heading', { level: 1, name: 'This finding does not exist' })).toBeDefined();
  expect(screen.getByRole('link', { name: 'Open the findings list' }).getAttribute('href')).toBe('/findings');
});

test('a finding of a turned-off rule says that it is not checked again, with a link to the rule', async () => {
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [{ ...spikeRule, enabled: false }] });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText(/The Spikes rule is off in Settings, so the analysis does not check this finding again\./)).toBeDefined();
  expect(screen.getByRole('link', { name: 'Open the Spikes rule' }).getAttribute('href')).toBe('/settings#rule-anomaly-spike');
});

test('a finding that ended after new limits says so', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({ ...spikeDetail, detection_state: 'no_longer_detected', no_longer_detected_at: '2026-10-12T08:00:00Z', ended_by_limits: true });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText(/Ended: no longer passes the limits you set\./)).toBeDefined();
  expect(screen.queryByText(/Not detected since/)).toBeNull();
});

test('the note of a review comes after the first action, so the actions do not move', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(reviewed('dismissed', reviewEvent({ action: 'dismiss', reason: 'expected' })));
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  const actions = await screen.findByRole('complementary', { name: 'Review' });
  const reopen = within(actions).getByRole('button', { name: 'Reopen' });
  const note = within(actions).getByText('Reason: expected cost.');
  expect(reopen.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

test('the status and its date show once, under the title', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(reviewed('acknowledged', reviewEvent({})));
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await screen.findByRole('complementary', { name: 'Review' });
  expect(screen.getAllByText(/Acknowledged on Oct 12, 2026/)).toHaveLength(1);
});

test('a note that ends with its own punctuation gets no second period', async () => {
  const event = reviewEvent({
    action: 'dismiss',
    reason: 'other',
    note: 'Approved by finance.',
  });
  vi.spyOn(api, 'finding').mockResolvedValue(reviewed('dismissed', event));
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  const actions = await screen.findByRole('complementary', { name: 'Review' });
  expect(within(actions).getByText('Reason: Approved by finance.')).toBeDefined();
});

test('"Reopen" offers an undo that dismisses again with the same reason, note, and suppression', async () => {
  const event = reviewEvent({
    action: 'dismiss',
    reason: 'expected',
    suppression_id: 'sup-1',
  });
  vi.spyOn(api, 'finding').mockResolvedValue(reviewed('dismissed', event));
  vi.spyOn(api, 'suppressions').mockResolvedValue({
    suppressions: [{ ...suppression, expires_at: '2026-12-31T10:00:00Z' }],
  });
  const undo = vi.spyOn(api, 'undoReview').mockResolvedValue(spikeDetail);
  const again = reviewEvent({
    id: 'rev-2',
    action: 'dismiss',
    reason: 'expected',
    suppression_id: 'sup-2',
  });
  const review = vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event: again, finding: reviewed('dismissed', again) });
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  const actions = await screen.findByRole('complementary', { name: 'Review' });
  await within(actions).findByText('The suppression hides future findings for this scope until Dec 31, 2026.');
  await userEvent.click(within(actions).getByRole('button', { name: 'Reopen' }));
  expect(undo).toHaveBeenCalledWith(spikeDetail.key, 'rev-1');
  const message = await screen.findByText('Reopened. Future findings for this scope show again.');
  await userEvent.click(
    within(message.parentElement ?? document.body).getByRole('button', {
      name: 'Undo',
    }),
  );
  expect(review).toHaveBeenCalledWith(spikeDetail.key, {
    action: 'dismiss',
    reason: 'expected',
    suppress: '90_days',
  });
  expect(await screen.findByText('Dismissed.')).toBeDefined();
});

test('"Reopen" of a dismissal with a note offers an undo with the same note', async () => {
  const event = reviewEvent({
    action: 'dismiss',
    reason: 'other',
    note: 'Approved by finance',
  });
  vi.spyOn(api, 'finding').mockResolvedValue(reviewed('dismissed', event));
  vi.spyOn(api, 'undoReview').mockResolvedValue(spikeDetail);
  const review = vi.spyOn(api, 'reviewFinding').mockResolvedValue({ event, finding: reviewed('dismissed', event) });
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Reopen' }));
  const message = await screen.findByText('Reopened.');
  await userEvent.click(
    within(message.parentElement ?? document.body).getByRole('button', {
      name: 'Undo',
    }),
  );
  expect(review).toHaveBeenCalledWith(spikeDetail.key, {
    action: 'dismiss',
    reason: 'other',
    note: 'Approved by finance',
  });
});

test('a review that another window made first shows the finding as it is now and says so', async () => {
  const event = reviewEvent({ action: 'resolve' });
  const finding = vi.spyOn(api, 'finding').mockResolvedValueOnce(spikeDetail).mockResolvedValue(reviewed('resolved', event));
  vi.spyOn(api, 'reviewFinding').mockRejectedValue(
    new ApiError('problem', 409, {
      type: 'about:blank',
      title: 'Conflict',
      status: 409,
      detail: 'The finding is already acknowledged.',
    }),
  );
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Acknowledge' }));
  // The note shows in the margin, and the live region says it.
  expect(await screen.findAllByText('This finding changed in another window. It is now resolved.')).toHaveLength(2);
  expect(finding).toHaveBeenCalledTimes(2);
  expect(screen.getByText('Resolved on Oct 12, 2026.', { selector: 'header p' })).toBeDefined();
  expect(screen.queryByText('The finding is already acknowledged.')).toBeNull();
});

test('an undo that another window made first closes the undo message and shows the finding as it is now', async () => {
  const event = reviewEvent({});
  vi.spyOn(api, 'reviewFinding').mockResolvedValue({
    event,
    finding: reviewed('acknowledged', event),
  });
  vi.spyOn(api, 'undoReview').mockRejectedValue(
    new ApiError('problem', 409, {
      type: 'about:blank',
      title: 'Conflict',
      status: 409,
      detail: 'The review action rev-1 is already undone.',
    }),
  );
  const finding = vi.spyOn(api, 'finding');
  renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('button', { name: 'Acknowledge' }));
  const message = await screen.findByText('Acknowledged.');
  finding.mockResolvedValue(spikeDetail);
  await userEvent.click(
    within(message.parentElement ?? document.body).getByRole('button', {
      name: 'Undo',
    }),
  );
  // The note shows in the margin, and the live region says it.
  expect(await screen.findAllByText('This finding changed in another window. It is now open.')).toHaveLength(2);
  expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Acknowledge' })).toBeDefined();
});

test('the browser tab names the finding while it shows', async () => {
  const setPage = vi.fn();
  const { router } = renderWithApp(
    <ScreenTitleContext value={setPage}>
      <FindingDetailScreen />
    </ScreenTitleContext>,
    { path: PATH },
  );
  await waitFor(() => {
    expect(setPage).toHaveBeenLastCalledWith(spikeDetail.title);
  });
  await router.navigate({ to: '/findings' });
  await waitFor(() => {
    expect(setPage).toHaveBeenLastCalledWith(undefined);
  });
});

test('the dismiss menu explains the reasons before the user chooses one', async () => {
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await userEvent.click(await screen.findByText('Dismiss…'));
  expect(
    screen.getByText('Choose a reason. With "Expected cost", you can also hide future findings from this rule for this scope.'),
  ).toBeDefined();
  await userEvent.click(screen.getByRole('radio', { name: 'Not relevant' }));
  expect(screen.getByText('The finding moves to the Dismissed list. Future findings from this rule still show.')).toBeDefined();
});

test('the days before a new cost open a drawer that says why it has no records', async () => {
  const before = { from: '2026-06-13', to: '2026-09-14' };
  const newCost: FindingDetail = {
    ...spikeDetail,
    rule_id: 'anomaly.new_cost',
    evidence: [
      {
        id: 'E3',
        label: 'Days of data with no cost before the first day',
        value: { number: '94', unit: 'days' },
        query_ref: {
          function: 'records',
          params: { period: before, scope: { currencies: ['USD'] } },
        },
        no_records_expected: true,
      },
    ],
  };
  vi.spyOn(api, 'finding').mockResolvedValue(newCost);
  const { router } = renderWithApp(<FindingDetailScreen />, { path: PATH });

  await userEvent.click(await screen.findByRole('link', { name: 'E3: See records' }));
  const encoded = firstValue(parseSearch(router.state.location.searchStr), 'records');
  const target = encoded === undefined ? undefined : decodeRecordsTarget(encoded);
  expect(target?.emptyText).toBe('No cost in these 94 days. This is why the cost is new.');
});

test('a one-time event that reaches the last day with data does not say that it ended', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({ ...spikeDetail, event_end: '2026-10-08' });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await screen.findByRole('heading', { level: 1, name: spikeDetail.title });
  await waitFor(() => {
    expect(api.coverage).toHaveBeenCalled();
  });
  expect(await screen.findByText((_, element) => element?.tagName === 'P' && element.textContent === '+64.00 USD, one-time')).toBeDefined();
});

test('the subtitle gives the date of the analysis run that found the finding', async () => {
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText('Spikes rule. First found Oct 2, 2026.')).toBeDefined();
});

test('a finding that ended because of the limits says which run ended it', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({
    ...spikeDetail,
    detection_state: 'no_longer_detected',
    no_longer_detected_at: '2026-10-12T09:12:00Z',
    ended_by_limits: true,
    history: [
      ...spikeDetail.history,
      {
        at: '2026-10-12T09:12:00Z',
        run: { run_id: 17, kind: 'no_longer_detected', note: 'It no longer passes the limits you set.' },
      },
    ],
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText('Ended by analysis run 17: It no longer passes the limits you set.')).toBeDefined();
});

test('undone review actions in a row become one line in the history', async () => {
  const undone = (id: string, at: string) => ({ at, review: reviewEvent({ id, at, undone_at: at }) });
  vi.spyOn(api, 'finding').mockResolvedValue({
    ...spikeDetail,
    history: [...spikeDetail.history, undone('rev-1', '2026-10-12T08:00:00Z'), undone('rev-2', '2026-10-12T08:01:00Z'), undone('rev-3', '2026-10-12T08:02:00Z')],
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText('Acknowledged (3 times, each undone, last on Oct 12, 2026)')).toBeDefined();
  expect(screen.queryByText(/^Acknowledged \(undone on/)).toBeNull();
});

test('the chart keeps its place while it loads, so the facts below do not move', async () => {
  vi.spyOn(api, 'trend').mockReturnValue(new Promise(() => undefined));
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await screen.findByRole('heading', { name: 'What we saw' });
  const loading = screen.getByText('Loading…');
  expect(loading.parentElement?.className).toMatch(/chartLoading/);
});

const natFinding: FindingDetail = {
  ...spikeDetail,
  rule_id: 'custom.nat_gateway_cost',
  rule_name: 'custom.nat_gateway_cost',
  rule_version: '1.0.0+3fa2c1d09e4b',
  observation: { ...spikeDetail.observation, method: 'Custom rule from the plugin nat_gateway_cost' },
};
const REMOVED = 'The plugin nat_gateway_cost is removed. The analysis does not check this finding again.';

test('a finding of a plugin rule names the plugin and its version under the method', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({ ...natFinding, observation: { ...spikeDetail.observation, method: 'Costs of each NAT gateway by day' } });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText(byText('SPAN', 'Rule from the plugin nat_gateway_cost, version 1.0.0'))).toBeDefined();
  expect(screen.getByText('Costs of each NAT gateway by day')).toBeDefined();
});

test('the method of a YAML rule shows only once, as the line with the version', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(natFinding);
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText(byText('DD', 'Rule from the plugin nat_gateway_cost, version 1.0.0'))).toBeDefined();
});

test('a finding of a removed plugin says that the analysis does not check it again', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(natFinding);
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  expect(await screen.findByText(REMOVED)).toBeDefined();
  expect(screen.getByText(/^custom\.nat_gateway_cost rule\./)).toBeDefined();
});

test('a finding of a plugin that is off or not valid does not say that the plugin is removed', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(natFinding);
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule] });
  const plugins = vi.spyOn(api, 'plugins').mockResolvedValue({
    folder: '/home/ana/.cloud-cost-detective/plugins',
    plugins: [
      {
        name: 'nat_gateway_cost',
        type: 'yaml_rule',
        version: '1.0.0',
        description: 'Finds NAT gateways that cost more than their traffic.',
        state: 'invalid',
        sha256: '',
        reason: 'plugin.yaml has the unknown key rule.querry.',
        problems: [],
        rule_id: 'custom.nat_gateway_cost',
        trust_text: '',
      },
    ],
    problems: [],
  });
  renderWithApp(<FindingDetailScreen />, { path: PATH });
  await screen.findByText(byText('DD', 'Rule from the plugin nat_gateway_cost, version 1.0.0'));
  await waitFor(() => {
    expect(plugins).toHaveBeenCalled();
  });
  expect(screen.queryByText(REMOVED)).toBeNull();
});
