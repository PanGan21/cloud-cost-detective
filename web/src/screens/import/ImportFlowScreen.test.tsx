import { focusManager } from '@tanstack/react-query';
import { act, cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { ImportDetail, Job, Mapping } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ImportFlowScreen } from './ImportFlowScreen.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function earlierImport(state: ImportDetail['state'], records: number): ImportDetail {
  return {
    id: 'imp-1',
    source_name: 'big.csv',
    input_method: 'upload',
    kind: 'billing',
    state,
    created_at: '2026-10-02T10:00:00Z',
    fingerprint: 'abc123',
    currencies: [],
    rows_new: 0,
    rows_duplicate: 0,
    rows_conflict: 0,
    rows_rejected: 0,
    record_count: records,
    superseded_records: 0,
    replaced: false,
    files: [],
    columns: [],
    preview_rows: [],
    partitions: [],
    totals: [],
    events: [],
  };
}

describe('ImportFlowScreen, same file again', () => {
  test('sends the user back to an unfinished import of the file', async () => {
    vi.spyOn(api, 'import').mockResolvedValue(earlierImport('mapped', 0));
    renderWithApp(<ImportFlowScreen />, { path: '/import?duplicate=imp-1' });

    expect(await screen.findByText('You started to import this file on Oct 2, 2026. It waits for its column match.')).toBeDefined();
    expect(screen.queryByText(/already imported/)).toBeNull();
    expect(screen.getByRole('link', { name: 'Continue import' }).getAttribute('href')).toBe('/import?id=imp-1');
  });

  test('says that a committed file is already imported, with the rows of the file', async () => {
    // A later import replaced some records, so the active records are fewer than the rows of the file.
    vi.spyOn(api, 'import').mockResolvedValue({ ...earlierImport('committed', 9000), rows_new: 12000, rows_duplicate: 400, rows_rejected: 2 });
    renderWithApp(<ImportFlowScreen />, { path: '/import?duplicate=imp-1' });

    expect(await screen.findByText('This file is already imported (Oct 2, 2026, 12,402 rows). Nothing new to add.')).toBeDefined();
    expect(screen.getByRole('link', { name: 'Open that import' })).toBeDefined();
  });
});

// The window loses the focus to another tab and gets it again.
function regainFocus() {
  act(() => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
  });
  focusManager.setFocused(undefined);
}

function job(kind: Job['kind']): Job {
  return { id: 'job-1', kind, status: 'running', message: 'Importing big.csv', progress: 40, import_id: 'imp-1', created_at: '2026-10-02T10:00:00Z' };
}

const validated: ImportDetail = {
  ...earlierImport('validated', 0),
  rows_new: 3,
  validation: { rows_ready: 3, problems: [], currencies: ['USD'] },
};

describe('ImportFlowScreen, import steps', () => {
  test('shows the import step as soon as the commit starts', async () => {
    vi.spyOn(api, 'import').mockResolvedValue(validated);
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'job').mockResolvedValue(job('import_commit'));
    const commit = vi.spyOn(api, 'commitImport').mockResolvedValue({ job: job('import_commit') });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    await userEvent.click(await screen.findByRole('button', { name: 'Import 3 rows' }));

    expect(await screen.findByText('Importing big.csv, 40 %')).toBeDefined();
    expect(screen.getByRole('listitem', { current: 'step' }).textContent).toContain('Import');
    expect(screen.queryByRole('button', { name: 'Import 3 rows' })).toBeNull();
    expect(commit).toHaveBeenCalledTimes(1);
  });

  test('cancels the import, not only its job, during the row check', async () => {
    let cancelled = false;
    vi.spyOn(api, 'import').mockImplementation(() => Promise.resolve(earlierImport(cancelled ? 'cancelled' : 'mapped', 0)));
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [job('import_validate')] });
    vi.spyOn(api, 'job').mockResolvedValue({ ...job('import_validate'), message: 'Checking rows of big.csv' });
    const cancelJob = vi.spyOn(api, 'cancelJob');
    const cancelImport = vi.spyOn(api, 'cancelImport').mockImplementation(() => {
      cancelled = true;
      return Promise.resolve(earlierImport('cancelled', 0));
    });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    await screen.findByText('Checking rows of big.csv, 40 %');
    await userEvent.click(screen.getByRole('button', { name: 'Cancel import' }));

    expect(await screen.findByText('Cancelled the import. The tool wrote nothing.')).toBeDefined();
    expect(await screen.findByRole('heading', { name: 'Choose file' })).toBeDefined();
    expect(cancelImport).toHaveBeenCalledWith('imp-1');
    expect(cancelJob).not.toHaveBeenCalled();
  });

  test('gives the new findings of the analysis that the import started', async () => {
    let committed = false;
    vi.spyOn(api, 'import').mockImplementation(() =>
      Promise.resolve(committed ? { ...validated, state: 'committed', record_count: 3 } : validated),
    );
    const commitJob: Job = { ...job('import_commit'), id: 'c1', status: 'succeeded', message: 'Done', progress: 100, next_job_id: 'a1' };
    // An analysis job of another import ran at the same time. Only the next job of the commit counts.
    const analysisJob: Job = { ...job('analysis_run'), id: 'a1', status: 'succeeded' };
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'job').mockImplementation((id) => Promise.resolve(id === 'a1' ? analysisJob : commitJob));
    vi.spyOn(api, 'commitImport').mockImplementation(() => {
      committed = true;
      return Promise.resolve({ job: commitJob });
    });
    vi.spyOn(api, 'analysisRuns').mockResolvedValue({
      runs: [
        { id: 3, job_id: 'other', started_at: '2026-10-02T10:00:07Z', engine_version: 'dev', coverage: { data_days: 30 }, rules: [], new_findings: 9 },
        { id: 2, job_id: 'a1', started_at: '2026-10-02T10:00:06Z', engine_version: 'dev', coverage: { data_days: 30 }, rules: [], new_findings: 3 },
      ],
    });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    await userEvent.click(await screen.findByRole('button', { name: 'Import 3 rows' }));

    expect(await screen.findByText('Imported 3 rows. 3 new findings.')).toBeDefined();
    expect(screen.getByRole('link', { name: 'See findings' }).getAttribute('href')).toBe('/findings');
  });

  test('cancels the import during the commit, and says when the commit finished first', async () => {
    let state: ImportDetail['state'] = 'validated';
    vi.spyOn(api, 'import').mockImplementation(() => Promise.resolve({ ...validated, state, record_count: state === 'committed' ? 3 : 0 }));
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'job').mockResolvedValue(job('import_commit'));
    vi.spyOn(api, 'commitImport').mockResolvedValue({ job: job('import_commit') });
    const cancelImport = vi.spyOn(api, 'cancelImport').mockImplementation(() => {
      state = 'committed';
      return Promise.resolve({ ...validated, state: 'committed', record_count: 3 });
    });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    await userEvent.click(await screen.findByRole('button', { name: 'Import 3 rows' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Cancel import' }));

    expect(cancelImport).toHaveBeenCalledWith('imp-1');
    expect(await screen.findByText('The import finished before the tool could cancel it.', { selector: 'p' })).toBeDefined();
    expect(screen.queryByText(/The tool wrote nothing/)).toBeNull();
  });
});

describe('ImportFlowScreen, usability', () => {
  test('shows no "Cancel import" before anything has started', async () => {
    vi.spyOn(api, 'workspace').mockResolvedValue({
      empty: true,
      local_path_imports: false,
    } as Awaited<ReturnType<typeof api.workspace>>);
    renderWithApp(<ImportFlowScreen />, { path: '/import' });

    expect(await screen.findByRole('heading', { name: 'Choose file' })).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Cancel import' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Cancel import' })).toBeNull();
  });

  test('says that another tab imported the file when this window gets the focus back', async () => {
    let state: ImportDetail['state'] = 'validated';
    vi.spyOn(api, 'import').mockImplementation(() =>
      Promise.resolve({
        ...validated,
        state,
        record_count: state === 'committed' ? 3 : 0,
      }),
    );
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });
    await screen.findByRole('button', { name: 'Import 3 rows' });

    state = 'committed';
    regainFocus();

    expect(await screen.findByText('This file is already imported (Oct 2, 2026, 3 rows). Nothing new to add.')).toBeDefined();
    expect(screen.getByRole('link', { name: 'Open that import' }).getAttribute('href')).toBe('/data/imports/imp-1');
    expect(screen.queryByRole('button', { name: 'Import 3 rows' })).toBeNull();
  });

  test('says that another tab imported the file also after this tab checked the rows', async () => {
    const mapped: ImportDetail = {
      ...earlierImport('mapped', 0),
      columns: [
        { name: 'date', samples: ['2026-09-01'] },
        { name: 'cost', samples: ['1.00'] },
        { name: 'service', samples: ['Compute'] },
      ],
      mapping: {
        source_time_zone: 'UTC',
        fields: [
          { field: 'ChargePeriodStart', columns: ['date'] },
          { field: 'BilledCost', columns: ['cost'] },
          { field: 'BillingCurrency', constant: 'USD' },
          { field: 'ServiceName', columns: ['service'] },
        ],
      },
    };
    let state: ImportDetail['state'] = 'mapped';
    vi.spyOn(api, 'import').mockImplementation(() =>
      Promise.resolve(state === 'mapped' ? mapped : { ...validated, state, record_count: state === 'committed' ? 3 : 0 }),
    );
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'setMapping').mockResolvedValue(mapped);
    vi.spyOn(api, 'validateImport').mockImplementation(() => {
      state = 'validated';
      return Promise.resolve({ job: job('import_validate') });
    });
    vi.spyOn(api, 'job').mockResolvedValue({
      ...job('import_validate'),
      status: 'succeeded',
      progress: 100,
    });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    await userEvent.click(await screen.findByRole('button', { name: 'Continue' }));
    await screen.findByRole('button', { name: 'Import 3 rows' });
    state = 'committed';
    regainFocus();

    expect(await screen.findByText('This file is already imported (Oct 2, 2026, 3 rows). Nothing new to add.')).toBeDefined();
    expect(screen.queryByText(/^Imported 3 rows/)).toBeNull();
  });

  test('gives the new findings also after a reload of the done step', async () => {
    vi.spyOn(api, 'import').mockResolvedValue({
      ...validated,
      state: 'committed',
      record_count: 3,
      events: [
        {
          at: '2026-10-02T10:00:05Z',
          from_state: 'committing',
          to_state: 'committed',
        },
      ],
    });
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'analysisRuns').mockResolvedValue({
      runs: [
        {
          id: 3,
          started_at: '2026-10-02T11:00:00Z',
          finished_at: '2026-10-02T11:00:01Z',
          engine_version: 'dev',
          coverage: { data_days: 30 },
          rules: [],
          new_findings: 9,
        },
        {
          id: 2,
          started_at: '2026-10-02T10:00:06Z',
          finished_at: '2026-10-02T10:00:07Z',
          engine_version: 'dev',
          coverage: { data_days: 30 },
          rules: [],
          new_findings: 0,
        },
        {
          id: 1,
          started_at: '2026-10-01T10:00:06Z',
          finished_at: '2026-10-01T10:00:07Z',
          engine_version: 'dev',
          coverage: { data_days: 30 },
          rules: [],
          new_findings: 4,
        },
      ],
    });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    expect(await screen.findByText('Imported 3 rows. No new findings.')).toBeDefined();
  });

  test('the result names the connection and the month that the choice kept', async () => {
    const held = {
      provider: 'AWS',
      billing_account_id: '111122223333',
      billing_period_start: '2026-09-01',
      rows_new: 0,
      rows_duplicate: 3,
      rows_conflict: 1,
      active_records: 4,
      replaced: false,
      connection_name: 'AWS billing export',
      connection_kind: 'billing_connection' as const,
    };
    vi.spyOn(api, 'import').mockResolvedValue({ ...validated, state: 'committed', record_count: 0, conflict_choice: 'skip', partitions: [held] });
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'analysisRuns').mockResolvedValue({ runs: [] });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });
    expect(await screen.findByText(/^Imported 0 rows\. Kept the data of the connection AWS billing export for September 2026\./)).toBeDefined();
  });

  test('a metrics import counts samples and offers to match the resources with no link', async () => {
    vi.spyOn(api, 'import').mockResolvedValue({
      ...validated,
      kind: 'metrics',
      state: 'committed',
      record_count: 84000,
      unlinked_aliases: 6,
      events: [{ at: '2026-10-02T10:00:05Z', from_state: 'committing', to_state: 'committed' }],
    });
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'analysisRuns').mockResolvedValue({
      runs: [{ id: 2, started_at: '2026-10-02T10:00:06Z', finished_at: '2026-10-02T10:00:07Z', engine_version: 'dev', coverage: { data_days: 30 }, rules: [], new_findings: 2 }],
    });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    expect(await screen.findByText('Imported 84,000 samples. 2 new findings.')).toBeDefined();
    expect(screen.getByRole('link', { name: 'Match resources' }).getAttribute('href')).toBe('/data/resources');
  });
});

describe('ImportFlowScreen, file type', () => {
  test('a new file type gives a new form, and the focus stays on the file type', async () => {
    const received = earlierImport('received', 0);
    vi.spyOn(api, 'import').mockResolvedValue(received);
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue({ ...received, kind: 'metrics', mapping: { kind: 'metrics', fields: [], source_time_zone: 'UTC' } });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    await userEvent.selectOptions(await screen.findByLabelText('File type:'), 'Metrics');
    expect(setMapping).toHaveBeenCalledWith('imp-1', { kind: 'metrics', mapping: { fields: [], source_time_zone: 'UTC' } });
    expect(await screen.findByLabelText('Metric name')).toBeDefined();
    expect(document.activeElement).toBe(screen.getByLabelText('File type:'));
  });

  test('a new file type with no detected profile selects the built-in profile of that type and keeps the note line', async () => {
    const received = { ...earlierImport('received', 0), columns: [{ name: 'ResourceId', samples: ['vol-1'] }] };
    vi.spyOn(api, 'import').mockResolvedValue(received);
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'mappings').mockResolvedValue({
      profiles: [{ id: 'p-inv', name: 'Generic inventory', version: 1, built_in: true, mapping: { kind: 'inventory', fields: [], source_time_zone: 'UTC' } }],
    });
    vi.spyOn(api, 'setMapping').mockResolvedValue({
      ...received,
      kind: 'inventory',
      mapping: { kind: 'inventory', fields: [{ field: 'ResourceId', columns: ['ResourceId'] }], source_time_zone: 'UTC' },
    });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });
    await screen.findByRole('option', { name: 'Generic inventory (built-in)', hidden: true }).catch(() => undefined);
    await userEvent.selectOptions(await screen.findByLabelText('File type:'), 'Inventory');
    await screen.findByLabelText('Resource type');
    expect(screen.getByLabelText<HTMLSelectElement>('Saved profile:').value).toBe('p-inv');
    expect(screen.getByText('Picked because the column names match: ResourceId.')).toBeDefined();
  });
});

describe('ImportFlowScreen, slow network and history', () => {
  test('stays at the import step after the commit job ends, until the committed import arrives', async () => {
    let calls = 0;
    let arrive: (detail: ImportDetail) => void = () => undefined;
    vi.spyOn(api, 'import').mockImplementation(() => {
      calls += 1;
      if (calls === 1) return Promise.resolve(validated);
      return new Promise((resolve) => {
        arrive = resolve;
      });
    });
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    const done: Job = { ...job('import_commit'), status: 'succeeded', progress: 100 };
    vi.spyOn(api, 'job').mockResolvedValue(done);
    vi.spyOn(api, 'analysisRuns').mockResolvedValue({ runs: [] });
    vi.spyOn(api, 'commitImport').mockResolvedValue({ job: done });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    await userEvent.click(await screen.findByRole('button', { name: 'Import 3 rows' }));
    await vi.waitFor(() => {
      expect(calls).toBeGreaterThan(1);
    });

    expect(screen.queryByRole('button', { name: 'Import 3 rows' })).toBeNull();
    expect(screen.getByRole('listitem', { current: 'step' }).textContent).toContain('Import');
    act(() => {
      arrive({ ...validated, state: 'committed', record_count: 3 });
    });
    expect(await screen.findByText(/^Imported 3 rows\./)).toBeDefined();
  });

  test('says how many findings are back, once, in the page', async () => {
    const commitJob: Job = { ...job('import_commit'), id: 'c1', status: 'succeeded', message: 'Done', progress: 100, next_job_id: 'a1' };
    let committed = false;
    vi.spyOn(api, 'import').mockImplementation(() =>
      Promise.resolve(committed ? { ...validated, state: 'committed', record_count: 3 } : validated),
    );
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'job').mockImplementation((id) =>
      Promise.resolve(id === 'a1' ? { ...job('analysis_run'), id: 'a1', status: 'succeeded' } : commitJob),
    );
    vi.spyOn(api, 'commitImport').mockImplementation(() => {
      committed = true;
      return Promise.resolve({ job: commitJob });
    });
    vi.spyOn(api, 'analysisRuns').mockResolvedValue({
      runs: [
        {
          id: 2,
          job_id: 'a1',
          started_at: '2026-10-02T10:00:06Z',
          engine_version: 'dev',
          coverage: { data_days: 30 },
          rules: [],
          new_findings: 0,
          findings_back: 5,
        },
      ],
    });
    renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    await userEvent.click(await screen.findByRole('button', { name: 'Import 3 rows' }));

    expect(await screen.findByText('Imported 3 rows. No new findings. 5 findings are back.')).toBeDefined();
    expect(screen.getAllByText(/Imported 3 rows/)).toHaveLength(1);
  });

  test('goes back from the review step to the match step with the browser Back button', async () => {
    let state: ImportDetail['state'] = 'received';
    const proposal: Mapping = {
      source_time_zone: 'UTC',
      fields: [
        { field: 'ChargePeriodStart', columns: ['ChargePeriodStart'] },
        { field: 'BilledCost', columns: ['BilledCost'] },
        { field: 'BillingCurrency', columns: ['BillingCurrency'] },
        { field: 'ServiceName', columns: ['ServiceName'] },
      ],
    };
    const received: ImportDetail = {
      ...earlierImport('received', 0),
      columns: [
        { name: 'ChargePeriodStart', samples: ['2026-09-01'] },
        { name: 'BilledCost', samples: ['1'] },
        { name: 'BillingCurrency', samples: ['USD'] },
        { name: 'ServiceName', samples: ['Compute'] },
      ],
      mapping: proposal,
    };
    vi.spyOn(api, 'import').mockImplementation(() => Promise.resolve(state === 'validated' ? { ...validated, mapping: proposal } : received));
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'setMapping').mockResolvedValue({ ...received, state: 'mapped' });
    const check: Job = { ...job('import_validate'), status: 'succeeded', progress: 100 };
    vi.spyOn(api, 'validateImport').mockImplementation(() => {
      state = 'validated';
      return Promise.resolve({ job: check });
    });
    vi.spyOn(api, 'job').mockResolvedValue(check);
    const { router } = renderWithApp(<ImportFlowScreen />, { path: '/import?id=imp-1' });

    await userEvent.click(await screen.findByRole('button', { name: 'Continue' }));
    expect(await screen.findByRole('button', { name: 'Import 3 rows' })).toBeDefined();

    act(() => {
      router.history.back();
    });

    expect(await screen.findByRole('heading', { name: 'Match columns' })).toBeDefined();
    expect(router.state.location.searchStr).toContain('step=match');
  });
});

describe('ImportFlowScreen, choose file', () => {
  test('gives a path example in the home folder of the server', async () => {
    vi.spyOn(api, 'workspace').mockResolvedValue({
      name: 'default',
      path: '/Users/ann/.ccd',
      version: 'dev',
      empty: false,
      local_path_imports: true,
      path_example: '/Users/ann/billing/2026-09.csv',
    });
    renderWithApp(<ImportFlowScreen />, { path: '/import' });

    const field = await screen.findByRole('textbox', { name: 'Or enter the path of a file or a folder on this computer' });
    expect(field.getAttribute('placeholder')).toBe('/Users/ann/billing/2026-09.csv');
  });
});
