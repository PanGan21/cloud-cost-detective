import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { ImportDetail, Job } from '../../api/types.ts';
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

    expect(await screen.findByText('You started to import this file on Oct 2, 2026. It is waiting for its column match.')).toBeDefined();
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

    expect(await screen.findByText('This import was cancelled. Nothing was written.')).toBeDefined();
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
    expect(await screen.findByText('The import finished before it could be cancelled.', { selector: 'p' })).toBeDefined();
    expect(screen.queryByText(/Nothing was written/)).toBeNull();
  });
});
