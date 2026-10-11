import { cleanup, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { ImportSummary } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { DataScreen } from './DataScreen.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function anImport(id: string, state: ImportSummary['state']): ImportSummary {
  return {
    id,
    source_name: `${id}.csv`,
    input_method: 'upload',
    state,
    created_at: '2026-10-11T10:00:00Z',
    fingerprint: id,
    currencies: [],
    rows_new: 500,
    rows_duplicate: 20,
    rows_conflict: 0,
    rows_rejected: 0,
    record_count: 0,
    superseded_records: 0,
  };
}

describe('DataScreen imports', () => {
  test('says what to do with an unfinished import and shows no counts for a deleted one', async () => {
    vi.spyOn(api, 'imports').mockResolvedValue({ imports: [anImport('big', 'mapped'), anImport('old', 'deleted')] });
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    vi.spyOn(api, 'coverage').mockResolvedValue({
      accounts: [],
      currencies: [],
      effective_cost_missing: false,
      empty: true,
      missing_days: [],
      provisional_days: 0,
      purchases_not_spread: false,
      rollup_tag_keys: [],
      settle_window_days: 2,
      tag_keys: [],
      time_zones: [],
    });
    renderWithApp(<DataScreen />, { path: '/data' });

    expect(await screen.findByText('Not imported yet. Continue or delete.')).toBeDefined();
    const deleted = screen.getByRole('link', { name: 'old.csv' }).closest('tr');
    const counts = Array.from(deleted?.querySelectorAll('td.number') ?? [], (cell) => cell.textContent);
    expect(counts).toEqual(['–', '–']);
  });
});
