import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { Coverage, Report } from '../../api/types.ts';
import { AI_OFF, aiStatus } from '../../test/ai.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ReportsScreen } from './ReportsScreen.tsx';

const coverage: Coverage = {
  accounts: [],
  currencies: [],
  effective_cost_missing: false,
  metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
  empty: false,
  first_date: '2026-06-03',
  data_end_date: '2026-10-10',
  reference_date: '2026-10-10',
  missing_days: [],
  provisional_days: 0,
  purchases_not_spread: false,
  rollup_tag_keys: [],
  settle_window_days: 2,
  tag_keys: [],
  time_zones: [],
};

const september: Report = {
  id: 'r1',
  created_at: '2026-10-01T09:00:00Z',
  file_name: 'report-2026-09.html',
  finding_count: 4,
  format: 'html',
  period: { from: '2026-09-01', to: '2026-09-30' },
  compare_period: { from: '2026-08-01', to: '2026-08-31' },
  redacted: false,
  ai_text: false,
  statuses: ['open', 'acknowledged', 'resolved'],
  title: 'Cost report, September 2026',
};

beforeEach(() => {
  vi.spyOn(api, 'workspace').mockResolvedValue({ name: 'demo', path: '/tmp/demo', version: '0.3.0', empty: false, local_path_imports: false });
  vi.spyOn(api, 'coverage').mockResolvedValue(coverage);
  vi.spyOn(api, 'reports').mockResolvedValue({ reports: [] });
  vi.spyOn(api, 'aiStatus').mockResolvedValue(AI_OFF);
  vi.spyOn(api, 'previewReport').mockImplementation((request) =>
    Promise.resolve({ title: `Cost report, ${request.period?.from ?? ''}`, html: '<p>Preview</p>' }),
  );
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// Renders the screen and waits until coverage gave the form its months.
async function renderReady() {
  renderWithApp(<ReportsScreen />, { path: '/reports' });
  await screen.findByRole('option', { name: 'September 2026' });
}

test('starts with the last full month, the month before, and the default statuses and format', async () => {
  await renderReady();
  const period = await screen.findByLabelText<HTMLSelectElement>('Period');
  expect(period.value).toBe('2026-09');
  expect(screen.getByLabelText<HTMLSelectElement>('Compare').value).toBe('2026-08');
  const findings = within(screen.getByRole('group', { name: 'Findings' }));
  const checked = findings.getAllByRole<HTMLInputElement>('checkbox').map((box) => [box.parentElement?.textContent, box.checked]);
  expect(checked).toEqual([
    ['Open', true],
    ['Acknowledged', true],
    ['Dismissed', false],
    ['Resolved', true],
  ]);
  expect(screen.getByRole<HTMLInputElement>('radio', { name: 'HTML, prints to PDF' }).checked).toBe(true);
  expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'Hide account and resource IDs' }).checked).toBe(false);
  // The AI assistant is off, so the AI option does not show.
  expect(screen.queryByText(/AI explanations/)).toBeNull();
  expect(screen.getAllByRole('button', { name: 'Export report' })).toHaveLength(1);

  expect(await screen.findByTitle('Preview of Cost report, 2026-09-01')).toBeDefined();
  expect(api.previewReport).toHaveBeenCalledWith({
    period: { from: '2026-09-01', to: '2026-09-30' },
    compare_period: { from: '2026-08-01', to: '2026-08-31' },
    statuses: ['open', 'acknowledged', 'resolved'],
    format: 'html',
    redact: false,
  });
});

test('a new period compares with the month before it and updates the preview', async () => {
  await renderReady();
  await userEvent.selectOptions(await screen.findByLabelText('Period'), '2026-07');
  expect(screen.getByLabelText<HTMLSelectElement>('Compare').value).toBe('2026-06');
  expect(await screen.findByTitle('Preview of Cost report, 2026-07-01')).toBeDefined();
});

test('sends the chosen statuses, format, and option, downloads the file, and says so', async () => {
  const create = vi.spyOn(api, 'createReport').mockResolvedValue({ ...september, id: 'r2', file_name: 'report-2026-09.md', format: 'md' });
  const download = vi.spyOn(api, 'downloadReport').mockResolvedValue('report-2026-09.md');
  await renderReady();
  await userEvent.click(await screen.findByRole('checkbox', { name: 'Open' }));
  await userEvent.click(screen.getByRole('checkbox', { name: 'Dismissed' }));
  await userEvent.click(screen.getByRole('radio', { name: 'Markdown' }));
  await userEvent.click(screen.getByRole('checkbox', { name: 'Hide account and resource IDs' }));
  const exportButton = screen.getByRole('button', { name: 'Export report' });
  await userEvent.click(exportButton);

  expect(create).toHaveBeenCalledWith({
    period: { from: '2026-09-01', to: '2026-09-30' },
    compare_period: { from: '2026-08-01', to: '2026-08-31' },
    statuses: ['acknowledged', 'dismissed', 'resolved'],
    format: 'md',
    redact: true,
  });
  expect(download).toHaveBeenCalledWith(expect.objectContaining({ id: 'r2' }));
  // The status shows next to the button, not in a message at the bottom of the window that covers the list.
  const exported = await screen.findByText('Exported report-2026-09.md.');
  expect(exported.closest('form')).not.toBeNull();
  expect(document.activeElement).toBe(exportButton);
});

test('CSV disables Include AI explanations and says why, in the place of the help', async () => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus());
  const create = vi.spyOn(api, 'createReport').mockResolvedValue({ ...september, file_name: 'report-2026-09.csv', format: 'csv' });
  vi.spyOn(api, 'downloadReport').mockResolvedValue('report-2026-09.csv');
  await renderReady();
  const box = await screen.findByRole<HTMLInputElement>('checkbox', { name: 'Include AI explanations' });
  await userEvent.click(box);
  await userEvent.click(screen.getByRole('radio', { name: 'CSV, one row per finding' }));
  expect(box.disabled).toBe(true);
  expect(box.checked).toBe(false);
  const note = screen.getByText('A CSV report has no AI explanations. It has only one row for each finding.');
  const help = screen.getByText(/^The model writes one paragraph for each currency\./);
  // Both notes keep their place, and only one shows, so the form does not move.
  expect(note.parentElement).toBe(help.parentElement);
  expect(help.className).toMatch(/hiddenNote/);
  expect(note.className).not.toMatch(/hiddenNote/);
  await userEvent.click(screen.getByRole('button', { name: 'Export report' }));
  await waitFor(() => {
    expect(create).toHaveBeenCalledWith(expect.not.objectContaining({ ai: true }));
  });
  // Back to HTML, the choice of the user is there again.
  await userEvent.click(screen.getByRole('radio', { name: 'HTML, prints to PDF' }));
  expect(box.checked).toBe(true);
});

test('with no status, says what to choose and exports nothing', async () => {
  const create = vi.spyOn(api, 'createReport');
  await renderReady();
  for (const name of ['Open', 'Acknowledged', 'Resolved']) {
    await userEvent.click(await screen.findByRole('checkbox', { name }));
  }
  expect(screen.getByText('Choose at least one review status.')).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Export report' }));
  expect(create).not.toHaveBeenCalled();
  expect(document.activeElement).toBe(screen.getByRole('checkbox', { name: 'Open' }));
  expect(await screen.findByText('Not exported. Choose at least one review status.')).toBeDefined();
});

test('shows why an export failed and how to fix it', async () => {
  vi.spyOn(api, 'createReport').mockRejectedValue(
    new ApiError('problem', 409, { type: 'about:blank', status: 409, title: 'Conflict', detail: 'The workspace has no cost data.', fix: 'Import a billing file first.' }),
  );
  await renderReady();
  await userEvent.click(await screen.findByRole('button', { name: 'Export report' }));
  expect(await screen.findByText('Not exported.')).toBeDefined();
  expect(screen.getByText('The workspace has no cost data.')).toBeDefined();
  expect(screen.getByText('Import a billing file first.')).toBeDefined();
});

test('an export while the server is down says in the form that nothing was exported', async () => {
  vi.spyOn(api, 'createReport').mockRejectedValue(new ApiError('network', 0));
  await renderReady();
  await userEvent.click(await screen.findByRole('button', { name: 'Export report' }));
  expect(await screen.findByText('Not exported. The tool cannot reach its local server.')).toBeDefined();
});

test('lists earlier reports and downloads one again', async () => {
  vi.spyOn(api, 'reports').mockResolvedValue({ reports: [september] });
  const download = vi.spyOn(api, 'downloadReport').mockResolvedValue('report-2026-09.html');
  await renderReady();
  const row = within((await screen.findByText('Cost report, September 2026')).closest('tr') as HTMLElement);
  expect(row.getByText('Compared with August 2026.')).toBeDefined();
  // The time distinguishes two exports of the same day.
  expect(row.getByText(/Oct 1, 9:00/)).toBeDefined();
  await userEvent.click(row.getByRole('button', { name: 'Download report-2026-09.html' }));
  expect(download).toHaveBeenCalledWith(september);
  expect(await screen.findByText('Downloaded report-2026-09.html.')).toBeDefined();
});

test('says where reports appear when there are none', async () => {
  await renderReady();
  expect(await screen.findByText('Reports that you export appear here.')).toBeDefined();
});

test('deletes a report with an undo message, and the undo brings it back', async () => {
  const list = vi.spyOn(api, 'reports').mockResolvedValue({ reports: [september] });
  const remove = vi.spyOn(api, 'deleteReport').mockImplementation(() => {
    list.mockResolvedValue({ reports: [] });
    return Promise.resolve();
  });
  const restore = vi.spyOn(api, 'restoreReport').mockImplementation(() => {
    list.mockResolvedValue({ reports: [september] });
    return Promise.resolve(september);
  });
  await renderReady();
  await userEvent.click(await screen.findByRole('button', { name: 'Delete report-2026-09.html' }));

  expect(remove).toHaveBeenCalledWith('r1');
  expect(await screen.findByText('Deleted report-2026-09.html.')).toBeDefined();
  const undo = screen.getByRole('button', { name: 'Undo' });
  expect(document.activeElement).toBe(undo);
  expect(screen.queryByText('Cost report, September 2026')).toBeNull();

  await userEvent.click(undo);
  expect(restore).toHaveBeenCalledWith('r1');
  expect(await screen.findByText('Restored report-2026-09.html.')).toBeDefined();
  expect(await screen.findByText('Cost report, September 2026')).toBeDefined();
  await waitFor(() => {
    expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Earlier reports' }));
  });
});

test('with no cost data, offers an import and the sample data, and shows no form', async () => {
  vi.spyOn(api, 'workspace').mockResolvedValue({ name: 'demo', path: '/tmp/demo', version: '0.3.0', empty: true, local_path_imports: false });
  renderWithApp(<ReportsScreen />, { path: '/reports' });
  expect(await screen.findByText('No cost data yet. Import a billing file or try the sample data.')).toBeDefined();
  expect(screen.getByRole('link', { name: 'Import a billing file' }).getAttribute('href')).toBe('/import');
  expect(screen.getByRole('link', { name: 'Try the sample data' }).getAttribute('href')).toBe('/');
  expect(screen.queryByRole('button', { name: 'Export report' })).toBeNull();
});

test('a failed download after the export says that the report is stored', async () => {
  const create = vi.spyOn(api, 'createReport').mockResolvedValue(september);
  vi.spyOn(api, 'downloadReport').mockRejectedValue(
    new ApiError('problem', 500, { type: 'about:blank', status: 500, title: 'Internal Server Error', detail: 'The file could not be written.' }),
  );
  await renderReady();
  await userEvent.click(await screen.findByRole('button', { name: 'Export report' }));
  expect(await screen.findByText('Exported report-2026-09.html, but the download failed. Download it from Earlier reports.')).toBeDefined();
  expect(screen.getByText('The file could not be written.')).toBeDefined();
  expect(create).toHaveBeenCalledTimes(1);
});

test('with no status, the preview says what to choose, and the stale message ends after a choice', async () => {
  const preview = vi.mocked(api.previewReport);
  await renderReady();
  const frame = await screen.findByTitle('Preview of Cost report, 2026-09-01');
  expect(frame.className).not.toMatch(/stale/);
  for (const name of ['Open', 'Acknowledged', 'Resolved']) {
    await userEvent.click(screen.getByRole('checkbox', { name }));
  }
  expect(screen.getByText('Choose at least one review status to see the preview.')).toBeDefined();
  expect(screen.getByTitle('Preview of Cost report, 2026-09-01').className).toMatch(/stale/);
  expect(preview.mock.calls.every(([request]) => (request.statuses ?? []).length > 0)).toBe(true);

  await userEvent.click(screen.getByRole('button', { name: 'Export report' }));
  expect(await screen.findByText('Not exported. Choose at least one review status.')).toBeDefined();
  await userEvent.click(screen.getByRole('checkbox', { name: 'Open' }));
  expect(screen.queryByText('Not exported. Choose at least one review status.')).toBeNull();
  expect(screen.queryByText('Choose at least one review status to see the preview.')).toBeNull();
});

test('a preview that fails keeps the last one, dimmed, and can try again', async () => {
  const preview = vi.mocked(api.previewReport);
  await renderReady();
  await screen.findByTitle('Preview of Cost report, 2026-09-01');
  preview.mockRejectedValue(
    new ApiError('problem', 500, {
      type: 'about:blank',
      status: 500,
      title: 'Internal Server Error',
      detail: 'The preview broke.',
    }),
  );
  await userEvent.selectOptions(screen.getByLabelText('Period'), '2026-07');
  expect(await screen.findByText('The preview did not load. The preview shows earlier choices.')).toBeDefined();
  expect(screen.getByTitle('Preview of Cost report, 2026-09-01').className).toMatch(/stale/);

  preview.mockImplementation((request) =>
    Promise.resolve({
      title: `Cost report, ${request.period?.from ?? ''}`,
      html: '<p>Preview</p>',
    }),
  );
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
  expect(await screen.findByTitle('Preview of Cost report, 2026-07-01')).toBeDefined();
  expect(screen.queryByText(/The preview did not load/)).toBeNull();
});

test('a slow export says that it runs', async () => {
  let finish: (report: Report) => void = () => undefined;
  vi.spyOn(api, 'createReport').mockReturnValue(
    new Promise((resolve) => {
      finish = resolve;
    }),
  );
  vi.spyOn(api, 'downloadReport').mockResolvedValue('report-2026-09.html');
  await renderReady();
  await userEvent.click(await screen.findByRole('button', { name: 'Export report' }));
  expect(screen.queryByText('Exporting…')).toBeNull();
  expect(await screen.findByText('Exporting…')).toBeDefined();
  act(() => {
    finish(september);
  });
  expect(await screen.findByText('Exported report-2026-09.html.')).toBeDefined();
});

test('a report that another window deleted leaves the list, and the screen says why', async () => {
  const list = vi.spyOn(api, 'reports').mockResolvedValue({ reports: [september] });
  const gone = new ApiError('problem', 404, {
    type: 'about:blank',
    status: 404,
    title: 'Not Found',
    detail: 'This report does not exist.',
  });
  vi.spyOn(api, 'downloadReport').mockImplementation(() => {
    list.mockResolvedValue({ reports: [] });
    return Promise.reject(gone);
  });
  await renderReady();
  await userEvent.click(await screen.findByRole('button', { name: 'Download report-2026-09.html' }));
  expect(await screen.findByText('This report was deleted in another window.')).toBeDefined();
  expect(await screen.findByText('Reports that you export appear here.')).toBeDefined();
  expect(screen.queryByText('This report does not exist.')).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Earlier reports' }));
});

test('the delete of a report that another window deleted reloads the list', async () => {
  const list = vi.spyOn(api, 'reports').mockResolvedValue({ reports: [september] });
  vi.spyOn(api, 'deleteReport').mockImplementation(() => {
    list.mockResolvedValue({ reports: [] });
    return Promise.reject(
      new ApiError('problem', 404, {
        type: 'about:blank',
        status: 404,
        title: 'Not Found',
        detail: 'This report does not exist.',
      }),
    );
  });
  await renderReady();
  await userEvent.click(await screen.findByRole('button', { name: 'Delete report-2026-09.html' }));
  expect(await screen.findByText('This report was deleted in another window.')).toBeDefined();
  expect(await screen.findByText('Reports that you export appear here.')).toBeDefined();
  expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
});

test('when the undo message ends, focus goes to the list heading', async () => {
  const list = vi.spyOn(api, 'reports').mockResolvedValue({ reports: [september] });
  vi.spyOn(api, 'deleteReport').mockImplementation(() => {
    list.mockResolvedValue({ reports: [] });
    return Promise.resolve();
  });
  await renderReady();
  const remove = await screen.findByRole('button', { name: 'Delete report-2026-09.html' });
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'], shouldAdvanceTime: true });
  await userEvent.click(remove);
  expect(await screen.findByText('Deleted report-2026-09.html.')).toBeDefined();

  // act runs the effects of the timer, so the focus has moved before the test checks it.
  await act(() => vi.advanceTimersByTimeAsync(10_000));
  await waitFor(() => {
    expect(screen.queryByText('Deleted report-2026-09.html.')).toBeNull();
  });
  expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Earlier reports' }));
  vi.useRealTimers();
});

test('a failed undo gives the undo message its full time again', async () => {
  vi.spyOn(api, 'reports').mockResolvedValue({ reports: [september] });
  vi.spyOn(api, 'deleteReport').mockResolvedValue();
  vi.spyOn(api, 'restoreReport').mockRejectedValue(
    new ApiError('problem', 409, { type: 'about:blank', status: 409, title: 'Conflict', detail: 'The report cannot come back.', fix: 'Try again.' }),
  );
  await renderReady();
  const remove = await screen.findByRole('button', { name: 'Delete report-2026-09.html' });
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'], shouldAdvanceTime: true });
  await userEvent.click(remove);
  expect(await screen.findByText('Deleted report-2026-09.html.')).toBeDefined();
  await act(() => vi.advanceTimersByTimeAsync(8_000));
  await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
  expect(await screen.findByText('The report cannot come back.')).toBeDefined();

  await act(() => vi.advanceTimersByTimeAsync(6_000));
  expect(screen.getByText('Deleted report-2026-09.html.')).toBeDefined();
  vi.useRealTimers();
});

test('a report with hidden IDs says so in its row', async () => {
  vi.spyOn(api, 'reports').mockResolvedValue({ reports: [{ ...september, id: 'r2', redacted: true, file_name: 'report-2026-09-ids-hidden.html' }, september] });
  await renderReady();
  const hidden = within((await screen.findByRole('button', { name: 'Download report-2026-09-ids-hidden.html' })).closest('tr') as HTMLElement);
  expect(hidden.getByText('IDs hidden')).toBeDefined();
  const plain = within(screen.getByRole('button', { name: 'Download report-2026-09.html' }).closest('tr') as HTMLElement);
  expect(plain.queryByText('IDs hidden')).toBeNull();
});

test('Escape ends the undo message and focus goes to the list heading', async () => {
  vi.spyOn(api, 'reports').mockResolvedValue({ reports: [september] });
  vi.spyOn(api, 'deleteReport').mockResolvedValue();
  const restore = vi.spyOn(api, 'restoreReport');
  await renderReady();
  await userEvent.click(await screen.findByRole('button', { name: 'Delete report-2026-09.html' }));
  expect(await screen.findByText('Deleted report-2026-09.html.')).toBeDefined();
  await userEvent.keyboard('{Escape}');
  expect(screen.queryByText('Deleted report-2026-09.html.')).toBeNull();
  expect(restore).not.toHaveBeenCalled();
  await waitFor(() => {
    expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Earlier reports' }));
  });
});

test('a press outside the undo message keeps it', async () => {
  vi.spyOn(api, 'reports').mockResolvedValue({ reports: [september] });
  vi.spyOn(api, 'deleteReport').mockResolvedValue();
  await renderReady();
  await userEvent.click(await screen.findByRole('button', { name: 'Delete report-2026-09.html' }));
  expect(await screen.findByText('Deleted report-2026-09.html.')).toBeDefined();
  await userEvent.click(screen.getByRole('heading', { name: 'Export a report' }));
  expect(screen.getByText('Deleted report-2026-09.html.')).toBeDefined();
});

test('while coverage loads, the form shows with its final structure, so the list below does not move', async () => {
  vi.spyOn(api, 'coverage').mockReturnValue(new Promise(() => undefined));
  const create = vi.spyOn(api, 'createReport');
  renderWithApp(<ReportsScreen />, { path: '/reports' });
  expect(await screen.findByText('Reports that you export appear here.')).toBeDefined();
  expect(screen.getByLabelText<HTMLSelectElement>('Period').disabled).toBe(true);
  expect(screen.getByRole('group', { name: 'Format' })).toBeDefined();
  expect(screen.getByRole('heading', { name: 'Preview' })).toBeDefined();
  expect(api.previewReport).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole('button', { name: 'Export report' }));
  expect(create).not.toHaveBeenCalled();
});

test('Include AI explanations shows only when the assistant is ready, and sends ai at export only', async () => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus());
  const preview = vi.spyOn(api, 'previewReport');
  const create = vi.spyOn(api, 'createReport').mockResolvedValue({ ...september, ai_text: true });
  vi.spyOn(api, 'downloadReport').mockResolvedValue('report-2026-09.html');
  await renderReady();
  const box = await screen.findByRole<HTMLInputElement>('checkbox', { name: 'Include AI explanations' });
  expect(box.checked).toBe(false);
  expect(box.disabled).toBe(false);
  const calls = preview.mock.calls.length;
  await userEvent.click(box);
  expect(screen.getByText(/The model writes the AI explanations at export\./)).toBeDefined();
  // The preview never calls the model, so the choice does not load a new preview.
  expect(preview.mock.calls.length).toBe(calls);
  expect(preview.mock.calls.every(([request]) => !('ai' in request))).toBe(true);
  await userEvent.click(screen.getByRole('button', { name: 'Export report' }));
  await waitFor(() => {
    expect(create).toHaveBeenCalledWith(expect.objectContaining({ ai: true }));
  });
});

test('Include AI explanations is disabled until the hosted endpoint has consent, and says why', async () => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus({ local: false, endpoint_host: 'api.example.com', consent_needed: true }));
  const { router } = renderWithApp(<ReportsScreen />, { path: '/reports' });
  await screen.findByRole('option', { name: 'September 2026' });
  const box = await screen.findByRole<HTMLInputElement>('checkbox', { name: 'Include AI explanations' });
  expect(box.disabled).toBe(true);
  const reason = screen.getByText(/^Ask one question in the Ask panel first\. It shows what goes to api\.example\.com/);
  expect(box.getAttribute('aria-describedby')).toBe(reason.id);
  expect(box.parentElement?.className).toMatch(/choiceDisabled/);
  await userEvent.click(screen.getByRole('button', { name: 'Open Ask' }));
  expect(router.state.location.search).toEqual({ ask: '1' });
});

test('while the AI status loads, the form keeps its loading state, so the AI choice does not move the form', async () => {
  vi.spyOn(api, 'aiStatus').mockReturnValue(new Promise(() => undefined));
  const create = vi.spyOn(api, 'createReport');
  renderWithApp(<ReportsScreen />, { path: '/reports' });
  const exportButton = await screen.findByRole('button', { name: 'Export report' });
  await act(() => new Promise((resolve) => setTimeout(resolve, 0)));
  expect(screen.getByLabelText<HTMLSelectElement>('Period').disabled).toBe(true);
  expect(exportButton.getAttribute('aria-disabled')).toBe('true');
  expect(screen.queryByRole('checkbox', { name: 'Include AI explanations' })).toBeNull();
  await userEvent.click(exportButton);
  expect(create).not.toHaveBeenCalled();
});
