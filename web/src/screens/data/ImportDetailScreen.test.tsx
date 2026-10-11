import { cleanup, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test, vi } from 'vitest';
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
});
