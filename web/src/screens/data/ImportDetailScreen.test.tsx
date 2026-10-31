import { cleanup, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { ImportDetail } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ImportDetailScreen } from './ImportDetailScreen.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function anImport(changes: Partial<ImportDetail>): ImportDetail {
  return {
    id: 'imp-1',
    source_name: 'big.csv',
    input_method: 'upload',
    kind: 'billing',
    state: 'committed',
    created_at: '2026-10-02T10:00:00Z',
    fingerprint: 'abc123',
    currencies: [],
    rows_new: 0,
    rows_duplicate: 0,
    rows_conflict: 0,
    rows_rejected: 0,
    record_count: 0,
    superseded_records: 0,
    files: [],
    columns: [],
    preview_rows: [],
    partitions: [],
    totals: [],
    events: [],
    ...changes,
  };
}

function renderDetail(detail: ImportDetail) {
  vi.spyOn(api, 'import').mockResolvedValue(detail);
  vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
  return renderWithApp(<ImportDetailScreen />, { path: `/data/imports/${detail.id}` });
}

describe('ImportDetailScreen', () => {
  test('labels an unfinished import as started, not imported', async () => {
    renderDetail(anImport({ state: 'validated' }));

    expect(await screen.findByText('Not imported yet.')).toBeDefined();
    expect(screen.getByText('Started')).toBeDefined();
    expect(screen.queryByText('Imported')).toBeNull();
  });

  test('deletes an unfinished import without a dialog', async () => {
    const pending = anImport({ state: 'mapped' });
    const cancel = vi.spyOn(api, 'cancelImport').mockResolvedValue({ ...pending, state: 'cancelled' });
    const { router } = renderDetail(pending);

    await userEvent.click(await screen.findByRole('button', { name: 'Delete import' }));

    expect(cancel).toHaveBeenCalledWith('imp-1');
    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/data');
    });
  });

  test('names the restored records and states no drop when the import replaced records', async () => {
    renderDetail(
      anImport({
        record_count: 120,
        superseded_records: 95,
        charge_period: { from: '2026-09-01', to: '2026-09-30' },
        totals: [{ currency: 'USD', cost_kind: 'actual', amount: { amount: '284.5', currency: 'USD' } }],
        delete_change: [{ currency: 'USD', cost_kind: 'actual', amount: { amount: '-12.4', currency: 'USD' } }],
        partitions: [
          {
            provider: 'aws',
            billing_account_id: 'prod-main',
            billing_period_start: '2026-09-01',
            rows_new: 25,
            rows_duplicate: 0,
            rows_conflict: 95,
            active_records: 95,
            replaced: true,
          },
        ],
      }),
    );

    await userEvent.click(await screen.findByRole('button', { name: 'Delete import' }));

    const dialog = screen.getByRole('dialog');
    expect(dialog.textContent).not.toMatch(/drop/);
    expect(dialog.textContent).toContain('This deletes 120 cost records from September 2026.');
    expect(dialog.textContent).toContain('This import replaced September 2026 for account prod-main. The deletion restores the 95 earlier records.');
    expect(dialog.textContent).toContain('Totals will change by −12.40 USD.');
    expect(dialog.textContent).toContain('Findings update after the deletion.');
  });

  test('shows no counts and no Explore link for a cancelled import', async () => {
    renderDetail(
      anImport({
        state: 'cancelled',
        rows_new: 400000,
        charge_period: { from: '2026-09-01', to: '2026-09-30' },
      }),
    );

    expect(await screen.findByText('Cancelled. The tool wrote nothing.')).toBeDefined();
    expect(screen.queryByText(/400,000 new/)).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open in Explore' })).toBeNull();
  });

  test('says that an unknown import does not exist', async () => {
    vi.spyOn(api, 'import').mockRejectedValue(
      new ApiError('problem', 404, {
        type: 'about:blank',
        title: 'Not Found',
        status: 404,
        detail: 'Import 123 does not exist.',
      }),
    );
    renderWithApp(<ImportDetailScreen />, { path: '/data/imports/123' });

    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'This import does not exist',
      }),
    ).toBeDefined();
    expect(screen.getByRole('link', { name: 'Open Data' }).getAttribute('href')).toBe('/data');
    expect(screen.queryByText(/123/)).toBeNull();
  });

  test('tells the history in plain words', async () => {
    renderDetail(
      anImport({
        state: 'mapped',
        events: [
          { at: '2026-10-11T10:00:00Z', to_state: 'received' },
          {
            at: '2026-10-11T10:01:00Z',
            from_state: 'received',
            to_state: 'mapped',
            note: 'mapping accepted',
          },
        ],
      }),
    );

    expect(await screen.findByText(/Matched the columns\./)).toBeDefined();
    expect(screen.queryByText(/mapping accepted/)).toBeNull();
  });
});

describe('ImportDetailScreen, replaced import', () => {
  test('shows the records that a later import replaced, with a link to that import', async () => {
    renderDetail(
      anImport({
        replaced_by: [{ import_id: 'imp-2', source_name: 'sep-restated.csv', records: 152 }],
      }),
    );

    expect(
      await screen.findByRole('heading', {
        name: 'Replaced by a later import',
      }),
    ).toBeDefined();
    const link = screen.getByRole('link', { name: 'sep-restated.csv' });
    expect(link.getAttribute('href')).toBe('/data/imports/imp-2');
    expect(link.closest('p')?.textContent).toBe(
      'The import sep-restated.csv replaced 152 records of this import. They no longer count in totals. If you delete that import, the tool restores them.',
    );
  });
});

describe('ImportDetailScreen, partitions', () => {
  test('names the later import that replaced a partition', async () => {
    const partition = {
      provider: 'aws',
      billing_account_id: 'prod-main',
      rows_new: 10,
      rows_duplicate: 0,
      rows_conflict: 0,
      active_records: 0,
      replaced: false,
    };
    renderDetail(
      anImport({
        rows_new: 20,
        partitions: [
          { ...partition, billing_period_start: '2026-08-01' },
          {
            ...partition,
            billing_period_start: '2026-09-01',
            replaced_by: [{ import_id: 'imp-9', source_name: 'sep-restated.csv', records: 10 }],
          },
        ],
      }),
    );

    const rows = await screen.findAllByRole('row');
    expect(rows.find((row) => row.textContent.includes('August 2026'))?.textContent).toContain('–');
    const link = await screen.findByRole('link', { name: 'sep-restated.csv' });
    expect(link.getAttribute('href')).toBe('/data/imports/imp-9');
    expect(link.closest('td')?.textContent).toBe('Replaced by sep-restated.csv');
  });
});
