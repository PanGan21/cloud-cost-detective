import { cleanup, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { ImportSummary } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { FirstStart } from './FirstStart.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const unfinished: ImportSummary = {
  id: 'imp-1',
  source_name: 'billing.csv',
  input_method: 'upload',
  kind: 'billing',
  state: 'mapped',
  created_at: '2026-10-11T10:00:00Z',
  fingerprint: 'abc',
  currencies: [],
  rows_new: 0,
  rows_duplicate: 0,
  rows_conflict: 0,
  rows_rejected: 0,
  record_count: 0,
  superseded_records: 0,
  replaced: false,
};

test('links to Data when imports are not finished', async () => {
  vi.spyOn(api, 'imports').mockResolvedValue({ imports: [unfinished, { ...unfinished, id: 'imp-2', state: 'cancelled' }] });
  renderWithApp(<FirstStart localPathImports={false} />);

  expect(await screen.findByText(/1 import is not finished\./)).toBeDefined();
  expect(screen.getByRole('link', { name: 'Open Data' }).getAttribute('href')).toBe('/data');
});

test('a text link next to the import says that the tool can fetch the bill each day', async () => {
  vi.spyOn(api, 'imports').mockResolvedValue({ imports: [] });
  renderWithApp(<FirstStart localPathImports={false} />);
  expect((await screen.findByRole('link', { name: 'Fetch your bill each day' })).getAttribute('href')).toBe('/settings#connections');
  // The sample stays the one primary action.
  expect(document.querySelectorAll('.button-primary')).toHaveLength(1);
});
