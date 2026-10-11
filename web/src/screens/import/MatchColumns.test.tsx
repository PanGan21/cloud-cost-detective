import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { ImportDetail } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { MatchColumns } from './MatchColumns.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// A FOCUS file with no ProviderName and no BillingAccountId column.
const detail: ImportDetail = {
  id: 'imp-1',
  source_name: 'focus.csv',
  input_method: 'upload',
  state: 'received',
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
  columns: [
    { name: 'ChargePeriodStart', samples: ['2026-09-01'] },
    { name: 'BilledCost', samples: ['12.40'] },
    { name: 'BillingCurrency', samples: ['USD'] },
    { name: 'ServiceName', samples: ['Compute'] },
  ],
  preview_rows: [],
  mapping: {
    source_time_zone: 'UTC',
    fields: [
      { field: 'ChargePeriodStart', columns: ['ChargePeriodStart'] },
      { field: 'BilledCost', columns: ['BilledCost'] },
      { field: 'BillingCurrency', columns: ['BillingCurrency'] },
      { field: 'ServiceName', columns: ['ServiceName'] },
    ],
  },
  partitions: [],
  totals: [],
  events: [],
};

async function renderMatch() {
  vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
  renderWithApp(<MatchColumns detail={detail} onValidating={() => undefined} onBack={() => undefined} />);
  await screen.findByRole('button', { name: 'Continue' });
}

describe('MatchColumns', () => {
  test('gives a file with no provider or account column one preset value for each', async () => {
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue(detail);
    vi.spyOn(api, 'validateImport').mockResolvedValue({ job: { id: 'job-1' } } as Awaited<ReturnType<typeof api.validateImport>>);
    await renderMatch();

    expect(screen.getByRole('textbox', { name: 'Cloud provider for all rows' })).toHaveProperty('value', 'Unknown');
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));

    const fields = setMapping.mock.calls[0]?.[1].mapping.fields ?? [];
    expect(fields).toContainEqual({ field: 'ProviderName', constant: 'Unknown' });
    expect(fields).toContainEqual({ field: 'BillingAccountId', constant: 'Unknown' });
  });

  test('asks for a provider when the user clears the preset value', async () => {
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue(detail);
    await renderMatch();

    await userEvent.clear(screen.getByRole('textbox', { name: 'Cloud provider for all rows' }));
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));

    expect(screen.getByText('Choose the column that holds the cloud provider, or type one name for all rows.')).toBeDefined();
    expect(setMapping).not.toHaveBeenCalled();
  });

  test('puts an error under its field and links the field to it', async () => {
    await renderMatch();

    await userEvent.clear(screen.getByRole('textbox', { name: 'Cloud provider for all rows' }));
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));

    const input = screen.getByRole('textbox', { name: 'Cloud provider for all rows' });
    expect(input.getAttribute('aria-invalid')).toBe('true');
    const description = document.getElementById(input.getAttribute('aria-describedby') ?? '');
    expect(description?.textContent).toBe('Choose the column that holds the cloud provider, or type one name for all rows.');
    // The help stays next to the field, so the row does not change its content.
    expect(screen.getByText('All rows get this name when the file has no column for it.')).toBeDefined();
  });

  test('names fields by their labels in a server error', async () => {
    vi.spyOn(api, 'setMapping').mockRejectedValue(
      new ApiError('problem', 422, {
        type: 'about:blank',
        title: 'Unprocessable Entity',
        status: 422,
        detail: 'The mapping cannot read this file: field ProviderName has no value.',
        fix: 'Correct the mapping and send it again.',
      }),
    );
    await renderMatch();

    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));

    expect(await screen.findByText('The mapping cannot read this file: field "Cloud provider" has no value.')).toBeDefined();
    expect(screen.getByText('Change the column match above, then continue.')).toBeDefined();
  });
});
