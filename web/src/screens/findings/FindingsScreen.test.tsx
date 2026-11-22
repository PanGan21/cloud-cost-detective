import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { AnalysisRun, FindingSummary, Job } from '../../api/types.ts';
import { findingsCoverage, findingList, newCostSummary, retentionSummary, spikeRule, spikeSummary, usd } from '../../test/findings.ts';
import { renderWithApp } from '../../test/render.tsx';
import { FindingsScreen } from './FindingsScreen.tsx';

const run: AnalysisRun = {
  id: 14,
  started_at: '2026-10-10T09:11:00Z',
  finished_at: '2026-10-10T09:12:00Z',
  reference_date: '2026-10-08',
  lookback: { from: '2026-07-11', to: '2026-10-08' },
  engine_version: '0.2.0',
  coverage: { first_date: '2026-06-03', data_end_date: '2026-10-10', data_days: 120 },
  rules: [],
};
const job: Job = { id: 'job-1', kind: 'analysis_run', status: 'queued', progress: 0, message: '', created_at: '2026-10-10T09:13:00Z' };

beforeEach(() => {
  vi.spyOn(api, 'workspace').mockResolvedValue({ name: 'demo', path: '/tmp/demo', version: '0.2.0', empty: false, local_path_imports: false });
  vi.spyOn(api, 'coverage').mockResolvedValue(findingsCoverage);
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [spikeRule] });
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
  vi.spyOn(api, 'analysisRuns').mockResolvedValue({ runs: [run] });
  vi.spyOn(api, 'suppressions').mockResolvedValue({ suppressions: [] });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test('ranks open findings with impact, confidence, and risk as words', async () => {
  const findings = vi.spyOn(api, 'findings').mockResolvedValue(findingList([newCostSummary, spikeSummary]));
  renderWithApp(<FindingsScreen />, { path: '/findings' });

  expect(await screen.findByText('2 open findings.')).toBeDefined();
  expect(findings).toHaveBeenCalledWith({ status: 'open', limit: 100 });
  // The "ended" label waits for the last day with data.
  expect(await screen.findByText('one-time, ended Aug 28')).toBeDefined();
  const rows = within(screen.getByRole('table')).getAllByRole('row').slice(1);
  expect(rows.map((row) => Array.from(row.children, (cell) => cell.textContent))).toEqual([
    ['1', 'New service: Vector DB, 190 USDSep 4, 2026', '+190.00 USDa month if it continues', 'Medium', 'Medium'],
    // A no-break space keeps the date of the label on one line.
    ['2', 'Object Storage cost increased 42 % on Aug 26Aug 26 to Aug 28, 2026', '+64.00 USDone-time, ended Aug\u00a028', 'High', 'Low'],
  ]);
  expect(
    within(screen.getByRole('table'))
      .getAllByRole('columnheader')
      .map((cell) => cell.textContent),
  ).toEqual(['Rank', 'Finding', 'Impact', 'Confidence', 'Change risk']);
  expect(
    screen
      .getByRole('link', {
        name: 'Object Storage cost increased 42 % on Aug 26',
      })
      .getAttribute('href'),
  ).toBe('/findings/anomaly.spike.0123456789abcdef');
});

test('shows each list with its count and keeps the filters in the URL', async () => {
  const findings = vi.spyOn(api, 'findings').mockResolvedValue(findingList([spikeSummary]));
  const { router } = renderWithApp(<FindingsScreen />, { path: '/findings?status=ended&currency=USD' });

  const lists = await screen.findByRole('navigation', { name: 'Finding lists' });
  const ended = await within(lists).findByRole('link', { name: 'Ended 3' });
  expect(ended.getAttribute('aria-current')).toBe('page');
  expect(within(lists).getByRole('link', { name: 'Open 1' }).getAttribute('href')).toBe('/findings?currency=USD');
  expect(findings).toHaveBeenCalledWith({ status: 'ended', currency: 'USD', limit: 100 });

  await userEvent.selectOptions(screen.getByLabelText('Confidence'), 'Medium or higher');
  expect(router.state.location.search).toEqual({ status: 'ended', confidence: 'medium', currency: 'USD' });
});

test('explains the rank formula in plain words', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([spikeSummary]));
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  const label = await screen.findByText('How we rank these');
  await userEvent.click(label);
  expect(
    screen.getByText(
      /^Costs that continue, and events that ended in the last 30 days, come first\. Events that ended more than 30 days ago come after them\. In each group, the tool sorts by the impact/,
    ),
  ).toBeDefined();
  const popover = label.closest('details');
  expect(popover?.open).toBe(true);
  await userEvent.keyboard('{Escape}');
  expect(popover?.open).toBe(false);
  await userEvent.click(label);
  await userEvent.click(screen.getByRole('heading', { level: 1, name: 'Findings' }));
  expect(popover?.open).toBe(false);
});

test('only the Open list shows the rank', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([{ ...spikeSummary, status: 'acknowledged' }], 0));
  renderWithApp(<FindingsScreen />, { path: '/findings?status=acknowledged' });
  await screen.findByRole('link', { name: spikeSummary.title });
  expect(screen.queryByRole('columnheader', { name: 'Rank' })).toBeNull();
});

test('a dismissed finding shows its reason, and the expiry of the suppression that it made', async () => {
  const review = { id: 'rev-1', at: '2026-10-12T08:00:00Z', action: 'dismiss' as const, reason: 'expected' as const, suppression_id: 'sup-1' };
  const other = { ...newCostSummary, status: 'dismissed' as const, review: { id: 'rev-2', at: '2026-10-12T08:00:00Z', action: 'dismiss' as const, reason: 'other' as const, note: 'Load test' } };
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([{ ...spikeSummary, status: 'dismissed', review }, other], 0));
  vi.spyOn(api, 'suppressions').mockResolvedValue({
    suppressions: [
      {
        id: 'sup-1',
        rule_id: 'anomaly.spike',
        rule_name: 'Spikes',
        scope: spikeSummary.scope,
        reason: 'expected',
        created_at: '2026-10-02T10:00:00Z',
        expires_at: '2027-01-15T10:00:00Z',
        source_finding_key: spikeSummary.key,
        source_finding_title: spikeSummary.title,
        hidden_count: 2,
      },
    ],
  });
  renderWithApp(<FindingsScreen />, { path: '/findings?status=dismissed' });
  expect(await screen.findByText(/^Dismissed: expected cost\. The suppression hides future findings for this scope until Jan 15, 2027\./)).toBeDefined();
  expect(screen.getByRole('link', { name: 'Manage the suppression in Settings' }).getAttribute('href')).toBe('/settings#suppressions');
  expect(screen.getByText('Dismissed: Load test.')).toBeDefined();
});

test('an empty Dismissed list says what appears there and links to the open findings', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([], 3));
  renderWithApp(<FindingsScreen />, { path: '/findings?status=dismissed' });
  expect(await screen.findByText('No dismissed findings. Findings that you dismiss appear here.')).toBeDefined();
  expect(screen.getByRole('link', { name: 'See open findings' }).getAttribute('href')).toBe('/findings');
});

test('shows a suppressed finding with its expiry, deletes the suppression, and undo restores it', async () => {
  const suppression = {
    id: 'sup-1',
    rule_id: 'anomaly.spike',
    rule_name: 'Spikes',
    scope: spikeSummary.scope,
    reason: 'expected' as const,
    created_at: '2026-10-02T10:00:00Z',
    expires_at: '2026-12-31T10:00:00Z',
    source_finding_key: spikeSummary.key,
    source_finding_title: spikeSummary.title,
    hidden_count: 1,
  };
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([{ ...spikeSummary, status: 'dismissed', suppression }], 0));
  const remove = vi.spyOn(api, 'deleteSuppression').mockResolvedValue();
  const restore = vi.spyOn(api, 'restoreSuppression').mockResolvedValue(suppression);
  renderWithApp(<FindingsScreen />, { path: '/findings?status=dismissed' });

  expect(await screen.findByText(`Hidden until Dec 31, 2026 by the suppression from “${spikeSummary.title}”.`, { exact: false })).toBeDefined();
  // The delete is an action in the link color, not muted text.
  expect(screen.getByRole('button', { name: 'Delete suppression' }).className).toMatch(/action/);
  await userEvent.click(screen.getByRole('button', { name: 'Delete suppression' }));
  expect(remove).toHaveBeenCalledWith('sup-1');
  const message = (await screen.findByText('Deleted the suppression. 1 finding is open again.')).parentElement ?? document.body;
  await userEvent.click(within(message).getByRole('button', { name: 'Undo' }));
  expect(restore).toHaveBeenCalledWith('sup-1');
  expect(await screen.findByText('Restored the suppression. It hides 1 finding again.')).toBeDefined();
  await waitFor(() => {
    expect(document.activeElement).toBe(screen.getByRole('heading', { level: 1, name: 'Findings' }));
  });
});

test('focus goes to undo when a deleted suppression takes its finding out of the list', async () => {
  const suppression = {
    id: 'sup-1',
    rule_id: 'anomaly.spike',
    rule_name: 'Spikes',
    scope: spikeSummary.scope,
    reason: 'expected' as const,
    created_at: '2026-10-02T10:00:00Z',
    source_finding_key: spikeSummary.key,
    source_finding_title: spikeSummary.title,
    hidden_count: 1,
  };
  vi.spyOn(api, 'findings')
    .mockResolvedValueOnce(findingList([{ ...spikeSummary, status: 'dismissed', suppression }], 0))
    .mockResolvedValue(findingList([], 1));
  vi.spyOn(api, 'deleteSuppression').mockResolvedValue();
  renderWithApp(<FindingsScreen />, { path: '/findings?status=dismissed' });

  await userEvent.click(await screen.findByRole('button', { name: 'Delete suppression' }));
  await waitFor(() => {
    expect(screen.queryByRole('link', { name: spikeSummary.title })).toBeNull();
  });
  await waitFor(() => {
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Undo' }));
  });
});

test('focus goes to the first new row when the last "Show more" shows all findings', async () => {
  const second = { ...newCostSummary, key: 'anomaly.new_cost.0000000000000002', title: 'New service: Queue, 90 USD' };
  vi.spyOn(api, 'findings').mockImplementation((query) =>
    Promise.resolve(
      query.limit === 100
        ? { ...findingList([newCostSummary]), total: 2 }
        : { ...findingList([newCostSummary, second]), total: 2 },
    ),
  );
  renderWithApp(<FindingsScreen />, { path: '/findings' });

  await userEvent.click(await screen.findByRole('button', { name: 'Show more findings' }));
  const row = await screen.findByRole('link', { name: second.title });
  expect(screen.queryByRole('button', { name: 'Show more findings' })).toBeNull();
  await waitFor(() => {
    expect(document.activeElement).toBe(row);
  });
});

test('focus goes to the first finding when an analysis run finds some', async () => {
  const findings = vi.spyOn(api, 'findings').mockResolvedValue(findingList([], 0));
  vi.spyOn(api, 'startAnalysisRun').mockResolvedValue({ job });
  vi.spyOn(api, 'job').mockResolvedValue({ ...job, status: 'succeeded', progress: 100 });
  renderWithApp(<FindingsScreen />, { path: '/findings' });

  const run = await screen.findByRole('button', { name: 'Run analysis again' });
  findings.mockResolvedValue(findingList([spikeSummary]));
  await userEvent.click(run);
  const row = await screen.findByRole('link', { name: spikeSummary.title });
  await waitFor(() => {
    expect(document.activeElement).toBe(row);
  });
});

test('the empty open list says when the analysis ran and runs it again', async () => {
  const findings = vi.spyOn(api, 'findings').mockResolvedValue(findingList([], 0));
  const start = vi.spyOn(api, 'startAnalysisRun').mockResolvedValue({ job });
  // The run ends before the list of active jobs can show it.
  vi.spyOn(api, 'job').mockResolvedValue({ ...job, status: 'succeeded', progress: 100 });
  renderWithApp(<FindingsScreen />, { path: '/findings' });

  expect(await screen.findByText('No open findings. The last analysis ran on Oct 10, 9:12 AM on 120 days of data.')).toBeDefined();
  const before = findings.mock.calls.length;
  await userEvent.click(screen.getByRole('button', { name: 'Run analysis again' }));
  expect(start).toHaveBeenCalledTimes(1);
  expect(await screen.findByText('Started the analysis.')).toBeDefined();
  expect(api.job).toHaveBeenCalledWith('job-1');
  await waitFor(() => {
    expect(findings.mock.calls.length).toBeGreaterThan(before);
  });
});

test('lists the rules that did not run with what data would let them run', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([spikeSummary]));
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [
      spikeRule,
      {
        ...spikeRule,
        id: 'anomaly.usage_change',
        name: 'Usage changes',
        last_run: { run_id: 14, rule_id: 'anomaly.usage_change', version: '1.0', status: 'missing_data', needs: ['consumed_quantity'], params: {}, finding_count: 0 },
      },
      {
        ...spikeRule,
        id: 'anomaly.sustained_growth',
        name: 'Sustained growth',
        last_run: {
          run_id: 14,
          rule_id: 'anomaly.sustained_growth',
          version: '1.0',
          status: 'not_enough_history',
          reason: 'Needs 42 days of history. You have 9.',
          needs: [],
          params: {},
          finding_count: 0,
          history_days: 9,
          required_history_days: 42,
        },
      },
    ],
  });
  renderWithApp(<FindingsScreen />, { path: '/findings' });

  await userEvent.click(await screen.findByText('2 rules did not run. Add data to run them.'));
  expect(screen.getByText(/^Usage changes: needs a usage quantity column\./)).toBeDefined();
  expect(screen.getByRole('link', { name: 'Import a file' }).getAttribute('href')).toBe('/import');
  expect(screen.getByText('Sustained growth: needs 42 days of history. You have 9.')).toBeDefined();
});

test('lists a turned-off rule with a link to the rule settings', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([spikeSummary]));
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [
      {
        ...spikeRule,
        enabled: false,
        last_run: { run_id: 14, rule_id: 'anomaly.spike', version: '1.0', status: 'turned_off', reason: 'Off in Settings.', needs: [], params: {}, finding_count: 0 },
      },
    ],
  });
  renderWithApp(<FindingsScreen />, { path: '/findings' });

  await userEvent.click(await screen.findByText('1 rule did not run.'));
  expect(screen.getByText(/^Spikes: off in Settings\./)).toBeDefined();
  expect(screen.getByRole('link', { name: 'Open rule settings' }).getAttribute('href')).toBe('/settings#rule-anomaly-spike');
  // The row of a finding of the rule says that the rule does not check it again.
  expect(screen.getByText(/^The Spikes rule is off in Settings, so the analysis does not check this finding again\./)).toBeDefined();
  expect(screen.getByRole('link', { name: 'Open the Spikes rule' }).getAttribute('href')).toBe('/settings#rule-anomaly-spike');
});

test('a workspace with no cost data offers to import a file or try the sample, with no tabs or filters', async () => {
  vi.spyOn(api, 'workspace').mockResolvedValue({ name: 'demo', path: '/tmp/demo', version: '0.2.0', empty: true, local_path_imports: false });
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([], 0));
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  expect(await screen.findByText('No cost data yet. Import a billing file or try the sample data.')).toBeDefined();
  expect(screen.getByRole('link', { name: 'Import a billing file' }).getAttribute('href')).toBe('/import');
  expect(screen.getByRole('link', { name: 'Try the sample data' }).getAttribute('href')).toBe('/');
  expect(screen.queryByRole('navigation', { name: 'Finding lists' })).toBeNull();
  expect(screen.queryByRole('group', { name: 'Filters' })).toBeNull();
  expect(screen.queryByRole('button', { name: /Run analysis/ })).toBeNull();
});

test('an ended finding says why it ended', async () => {
  const ended = { ...spikeSummary, detection_state: 'no_longer_detected' as const, no_longer_detected_at: '2026-10-12T08:00:00Z' };
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([ended, { ...newCostSummary, ...ended, key: newCostSummary.key, ended_by_limits: true }], 0));
  renderWithApp(<FindingsScreen />, { path: '/findings?status=ended' });
  expect(await screen.findByText('Not detected since Oct 12, 2026')).toBeDefined();
  expect(screen.getByText('Ended: no longer passes the limits you set')).toBeDefined();
});

test('lists the data that an evaluated rule omitted', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([spikeSummary]));
  const note = 'Omitted 1 SKU with more than one unit: Requests in acct-1.';
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [
      {
        ...spikeRule,
        id: 'anomaly.usage_change',
        name: 'Usage changes',
        last_run: { run_id: 14, rule_id: 'anomaly.usage_change', version: '1.0', status: 'evaluated', needs: [], notes: [note], params: {}, finding_count: 0 },
      },
    ],
  });
  renderWithApp(<FindingsScreen />, { path: '/findings' });

  await userEvent.click(await screen.findByText('1 rule did not run or omitted some data.'));
  expect(screen.getByText('Usage changes: omitted 1 SKU with more than one unit: Requests in acct-1.')).toBeDefined();
});

test('keeps focus and the shown rows while a new list or filter loads', async () => {
  let resolveFiltered: (list: ReturnType<typeof findingList>) => void = () => undefined;
  const findings = vi.spyOn(api, 'findings').mockImplementation((query) =>
    query.min_confidence === undefined && query.status === 'open'
      ? Promise.resolve(findingList([spikeSummary]))
      : new Promise((resolve) => {
          resolveFiltered = resolve;
        }),
  );
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  await screen.findByRole('link', { name: spikeSummary.title });

  const confidence = screen.getByLabelText('Confidence');
  await userEvent.selectOptions(confidence, 'Medium or higher');
  expect(findings).toHaveBeenLastCalledWith({ status: 'open', min_confidence: 'medium', limit: 100 });
  expect(document.activeElement).toBe(confidence);
  expect(screen.getByRole('link', { name: spikeSummary.title })).toBeDefined();
  expect(screen.queryByText('Loading…')).toBeNull();
  // The old rows stay busy until the new list comes.
  expect(screen.getByRole('table').closest('[aria-busy]')?.getAttribute('aria-busy')).toBe('true');

  resolveFiltered(findingList([newCostSummary]));
  expect(await screen.findByRole('link', { name: newCostSummary.title })).toBeDefined();
  expect(document.activeElement).toBe(confidence);
  expect(screen.getByRole('table').closest('[aria-busy]')?.getAttribute('aria-busy')).toBe('false');

  const ended = within(screen.getByRole('navigation', { name: 'Finding lists' })).getByRole('link', { name: /^Ended/ });
  await userEvent.click(ended);
  expect(findings).toHaveBeenLastCalledWith({ status: 'ended', min_confidence: 'medium', limit: 100 });
  expect(document.activeElement).toBe(ended);
  expect(ended.getAttribute('aria-current')).toBe('page');
  expect(screen.getByRole('link', { name: newCostSummary.title })).toBeDefined();
});

test('a finding of a continuous rule has a date line too', async () => {
  const growth = { ...spikeSummary, key: 'anomaly.sustained_growth.0123456789abcdef', rule_id: 'anomaly.sustained_growth' };
  delete growth.event_start;
  delete growth.event_end;
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([growth]));
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  expect(await screen.findByText('First found Oct 2, 2026')).toBeDefined();
});

test('a dismissal note that ends with its own punctuation gets no second period', async () => {
  const review = {
    id: 'rev-1',
    at: '2026-10-12T08:00:00Z',
    action: 'dismiss' as const,
    reason: 'other' as const,
    note: 'Approved by finance.',
  };
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([{ ...spikeSummary, status: 'dismissed', review }], 0));
  renderWithApp(<FindingsScreen />, { path: '/findings?status=dismissed' });
  expect(await screen.findByText('Dismissed: Approved by finance.')).toBeDefined();
});

test('"How we rank these" shows only when the counts are in, so it never moves', async () => {
  vi.spyOn(api, 'findings').mockReturnValue(new Promise(() => undefined));
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  const rank = await screen.findByText('How we rank these');
  expect(rank.closest('span')?.className).toMatch(/rankPending/);
});

test('a run that another tab or the CLI started fetches the list again, with no focus or reload', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    const runs = vi.spyOn(api, 'analysisRuns').mockResolvedValue({ runs: [run] });
    const findings = vi.spyOn(api, 'findings').mockResolvedValue(findingList([spikeSummary]));
    renderWithApp(<FindingsScreen />, { path: '/findings' });
    expect(await screen.findByText('1 open finding.')).toBeDefined();
    await vi.advanceTimersByTimeAsync(15_000);
    expect(screen.getByText('1 open finding.')).toBeDefined();

    runs.mockResolvedValue({ runs: [{ ...run, id: 15 }] });
    findings.mockResolvedValue(findingList([newCostSummary, spikeSummary]));
    await vi.advanceTimersByTimeAsync(15_000);
    expect(await screen.findByText('2 open findings.')).toBeDefined();
  } finally {
    vi.useRealTimers();
  }
});

test('the rules that did not run show only after the list, so they never show first and then move', async () => {
  let answer: (list: ReturnType<typeof findingList>) => void = () => undefined;
  vi.spyOn(api, 'findings').mockReturnValue(
    new Promise((resolve) => {
      answer = resolve;
    }),
  );
  vi.spyOn(api, 'rules').mockResolvedValue({ rules: [{ ...spikeRule, last_run: { run_id: 14, rule_id: spikeRule.id, version: '1.1', status: 'turned_off', needs: [], finding_count: 0, params: {} } }] });
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  await screen.findByRole('navigation', { name: 'Finding lists' });
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(screen.queryByText(/did not run/)).toBeNull();
  answer(findingList([spikeSummary]));
  expect(await screen.findByText(/1 rule did not run/)).toBeDefined();
});

test('potential savings show as a range with their label, never mixed with cost increases', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue({
    ...findingList([retentionSummary, newCostSummary]),
    savings_totals: [{ currency: 'USD', low: usd('430'), high: usd('780'), findings_counted: 2, not_estimated: 3, overlap: false }],
  });
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  expect(await screen.findByText('2 open findings. Potential savings: 430.00–780.00 USD a month. 3 findings are not estimated.')).toBeDefined();
  const rows = within(screen.getByRole('table')).getAllByRole('row').slice(1);
  expect(rows[0]?.children[2]?.textContent).toBe('95.75–395.96 USDpotential savings');
  expect(rows[1]?.children[2]?.textContent).toBe('+190.00 USDa month if it continues');
});

test('a savings finding with no price data says that it is not estimated', async () => {
  const summary: FindingSummary = { ...retentionSummary };
  delete summary.savings_range;
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([summary]));
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  expect(await screen.findByText('Savings not estimated: no price data')).toBeDefined();
});

test('the type filter offers cost increases and potential savings, and keeps them in the URL', async () => {
  const findings = vi.spyOn(api, 'findings').mockResolvedValue(findingList([retentionSummary]));
  const { router } = renderWithApp(<FindingsScreen />, { path: '/findings' });
  const type = await screen.findByLabelText('Type');
  expect(Array.from((type as HTMLSelectElement).options, (option) => option.textContent)).toEqual(['All', 'Cost increases', 'Potential savings']);
  await userEvent.selectOptions(type, 'Potential savings');
  expect(router.state.location.search).toEqual({ type: 'savings' });
  await waitFor(() => {
    expect(findings).toHaveBeenLastCalledWith({ status: 'open', type: 'savings', limit: 100 });
  });
});

test('with more than one currency, each table of the Open list has its own savings line', async () => {
  const eur = { ...retentionSummary, key: 'optimize.log_retention.eur', impact: { amount: '20', currency: 'EUR' }, savings_range: { low: { amount: '10', currency: 'EUR' }, high: { amount: '30', currency: 'EUR' }, price_source: 'observed_unit_rate' as const } };
  vi.spyOn(api, 'findings').mockResolvedValue({
    ...findingList([retentionSummary, eur]),
    currencies: ['USD', 'EUR'],
    savings_totals: [
      { currency: 'USD', low: usd('95.75'), high: usd('395.96'), findings_counted: 1, not_estimated: 0, overlap: false },
      { currency: 'EUR', low: { amount: '10', currency: 'EUR' }, high: { amount: '30', currency: 'EUR' }, findings_counted: 1, not_estimated: 0, overlap: false },
    ],
  });
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  expect(await screen.findByText('Potential savings: 95.75–395.96 USD a month.')).toBeDefined();
  expect(screen.getByText('Potential savings: 10.00–30.00 EUR a month.')).toBeDefined();
  expect(screen.getByText('2 open findings.')).toBeDefined();
});

test('an optimization rule that did not run says what data it needs, with the action that adds it', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([spikeSummary]));
  const missing = (id: string, name: string, need: 'metric_cpu' | 'identity_links' | 'inventory' | 'kubernetes', reason: string) => ({
    ...spikeRule,
    id,
    name,
    last_run: { run_id: 14, rule_id: id, version: '1.0', status: 'missing_data' as const, reason, needs: [need], params: {}, finding_count: 0 },
  });
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [
      missing('optimize.idle_compute', 'Idle compute', 'metric_cpu', 'Needs CPU metrics.'),
      missing('optimize.log_retention', 'Log retention', 'identity_links', 'Needs metrics or inventory with a link to the bill.'),
      missing('optimize.unattached_storage', 'Unattached storage', 'inventory', 'Needs an inventory file.'),
      missing('optimize.k8s_requests', 'Kubernetes requests', 'kubernetes', ''),
    ],
  });
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  await userEvent.click(await screen.findByText('4 rules did not run. Add data to run them.'));
  const lines = screen.getAllByRole('listitem').map((item) => item.textContent);
  expect(lines).toContain('Idle compute: needs CPU metrics. Import a metrics file');
  expect(lines).toContain('Log retention: needs metrics or inventory with a link to the bill. Match resources');
  expect(lines).toContain('Unattached storage: needs an inventory file. Import an inventory file');
  expect(lines).toContain('Kubernetes requests: needs Kubernetes requests, usage, and allocated cost. Add an OpenCost connection');
  expect(screen.getByRole('link', { name: 'Match resources' }).getAttribute('href')).toBe('/data/resources');
  // The panel of a new connection opens with OpenCost chosen (section 13.5.5).
  expect(screen.getByRole('link', { name: 'Add an OpenCost connection' }).getAttribute('href')).toBe('/settings?add=opencost#connections');
});

test('a total with node and workload findings says that their savings can overlap', async () => {
  const totals = [{ currency: 'USD', low: usd('430'), high: usd('780'), findings_counted: 2, not_estimated: 0, overlap: true }];
  vi.spyOn(api, 'findings').mockResolvedValue({ ...findingList([newCostSummary]), savings_totals: totals, has_savings: true });
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  expect(await screen.findByText(/Potential savings: 430\.00–780\.00 USD a month\. Node and workload savings can overlap\./)).toBeDefined();
});

test('a list of cost increases only shows no potential savings total', async () => {
  const totals = [{ currency: 'USD', low: usd('430'), high: usd('780'), findings_counted: 2, not_estimated: 0, overlap: false }];
  vi.spyOn(api, 'findings').mockResolvedValue({ ...findingList([newCostSummary]), savings_totals: totals, has_savings: true });
  renderWithApp(<FindingsScreen />, { path: '/findings?type=increase' });
  expect(await screen.findByText('1 open finding.')).toBeDefined();
  expect(screen.queryByText(/Potential savings:/)).toBeNull();
  // With no optimization findings in the workspace, the line shows only the open count.
  cleanup();
  vi.spyOn(api, 'findings').mockResolvedValue({ ...findingList([newCostSummary]), savings_totals: totals, has_savings: false });
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  expect(await screen.findByText('1 open finding.')).toBeDefined();
  expect(screen.queryByText(/Potential savings:/)).toBeNull();
});

test('with more than one currency, a table with no savings keeps its savings line, so the tables do not move', async () => {
  const eur = { ...newCostSummary, key: 'anomaly.new_cost.eur', impact: { amount: '20', currency: 'EUR' } };
  const usdTotal = { currency: 'USD', low: usd('430'), high: usd('780'), findings_counted: 2, not_estimated: 0, overlap: false };
  vi.spyOn(api, 'findings').mockResolvedValue({ ...findingList([retentionSummary, eur]), currencies: ['USD', 'EUR'], savings_totals: [usdTotal] });
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  expect(await screen.findByRole('table', { name: /Findings in EUR\s*No potential savings in this list\./ })).toBeDefined();
  expect(screen.getByRole('table', { name: /Findings in USD\s*Potential savings: 430\.00–780\.00 USD a month\./ })).toBeDefined();
});

test('a workspace with no optimization findings shows no savings line, also with more than one currency', async () => {
  const eur = { ...newCostSummary, key: 'anomaly.new_cost.eur', impact: { amount: '20', currency: 'EUR' } };
  vi.spyOn(api, 'findings').mockResolvedValue({ ...findingList([newCostSummary, eur]), currencies: ['USD', 'EUR'] });
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  expect(await screen.findByText('2 open findings.')).toBeDefined();
  expect(screen.queryByText(/potential savings:|no potential savings/i)).toBeNull();
});

test('a list of cost increases in a workspace with more than one currency shows no savings line', async () => {
  const eur = { ...newCostSummary, key: 'anomaly.new_cost.eur', impact: { amount: '20', currency: 'EUR' } };
  vi.spyOn(api, 'findings').mockResolvedValue({ ...findingList([newCostSummary, eur]), currencies: ['USD', 'EUR'], has_savings: true });
  renderWithApp(<FindingsScreen />, { path: '/findings?type=increase' });
  expect(await screen.findByText('2 open findings.')).toBeDefined();
  expect(screen.queryByText(/potential savings:|no potential savings/i)).toBeNull();
});

test('a rule note about resources with no link offers "Match resources"', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([spikeSummary]));
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [{ ...spikeRule, last_run: { run_id: 14, rule_id: 'anomaly.spike', version: '1.0', status: 'evaluated', needs: [], params: {}, finding_count: 1, notes: ['1 alias with CPU samples has no link to the bill, so the rule could not use them.'] } }],
  });
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  await userEvent.click(await screen.findByText(/omitted some data/));
  expect(screen.getByRole('link', { name: 'Match resources' }).getAttribute('href')).toBe('/data/resources');
});

test('a failed plugin rule shows its reason, and a rule whose plugin is off links to the plugin settings', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([spikeSummary]));
  const run = { run_id: 14, version: '1.0.0+3fa2c1d09e4b', needs: [], params: {}, finding_count: 0 };
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [
      {
        ...spikeRule,
        id: 'custom.nat_gateway_cost',
        name: 'NAT gateway cost',
        plugin: 'nat_gateway_cost',
        plugin_state: 'on',
        last_run: { ...run, rule_id: 'custom.nat_gateway_cost', status: 'failed', reason: 'The query took more than 10 seconds. Make the query simpler or the window shorter.' },
      },
      {
        ...spikeRule,
        id: 'custom.weekend_cost',
        name: 'Weekend cost',
        plugin: 'weekend_cost',
        plugin_state: 'off',
        last_run: { ...run, rule_id: 'custom.weekend_cost', status: 'turned_off', reason: 'The plugin is off. Enable it in Settings > Plugins.' },
      },
    ],
  });
  renderWithApp(<FindingsScreen />, { path: '/findings' });

  await userEvent.click(await screen.findByText('2 rules did not run.'));
  // A failed plugin rule says who can fix it, and where to disable it.
  const failed = screen.getByText(/^NAT gateway cost: the query took more than 10 seconds\./).closest('li');
  expect(failed?.textContent).toBe(
    'NAT gateway cost: the query took more than 10 seconds. Make the query simpler or the window shorter. Ask the author of the plugin, or disable it in Settings > Plugins.',
  );
  expect(within(failed as HTMLElement).getByRole('link', { name: 'Settings > Plugins' }).getAttribute('href')).toBe('/settings#plugins');
  expect(screen.getByText(/^Weekend cost: the plugin is off\./)).toBeDefined();
  expect(screen.getByRole('link', { name: 'Open plugin settings' }).getAttribute('href')).toBe('/settings#plugins');
});

test('a finding of a rule whose plugin is off says that the rule does not check it again', async () => {
  vi.spyOn(api, 'findings').mockResolvedValue(findingList([{ ...spikeSummary, rule_id: 'custom.weekend_cost' }]));
  vi.spyOn(api, 'rules').mockResolvedValue({
    rules: [{ ...spikeRule, id: 'custom.weekend_cost', name: 'Weekend cost', plugin: 'weekend_cost', plugin_state: 'changed' }],
  });
  renderWithApp(<FindingsScreen />, { path: '/findings' });
  expect(await screen.findByText(/^The Weekend cost rule is off in Settings/)).toBeDefined();
});
