import { cleanup, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { ImportDetail } from '../../api/types.ts';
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

  test('says that a committed file is already imported', async () => {
    vi.spyOn(api, 'import').mockResolvedValue(earlierImport('committed', 12402));
    renderWithApp(<ImportFlowScreen />, { path: '/import?duplicate=imp-1' });

    expect(await screen.findByText('This file is already imported (Oct 2, 2026, 12,402 rows). Nothing new to add.')).toBeDefined();
    expect(screen.getByRole('link', { name: 'Open that import' })).toBeDefined();
  });
});
