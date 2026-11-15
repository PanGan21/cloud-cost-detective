import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { ImportDetail, Mapping } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { MatchColumns, type SavedProfile } from './MatchColumns.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

// A FOCUS file with no ProviderName and no BillingAccountId column.
const detail: ImportDetail = {
  id: 'imp-1',
  source_name: 'focus.csv',
  input_method: 'upload',
  kind: 'billing',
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
  replaced: false,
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

async function renderMatch(shown: ImportDetail = detail, savedProfile?: SavedProfile) {
  vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
  renderWithApp(
    <MatchColumns detail={shown} savedProfile={savedProfile} onSaved={() => undefined} onValidating={() => undefined} onBack={() => undefined} />,
  );
  await screen.findByRole('button', { name: 'Continue' });
}

// The detail with two more columns: a Tags column with the given samples and one label column.
function withTagColumns(tagSamples: string[]): ImportDetail {
  return {
    ...detail,
    columns: [...detail.columns, { name: 'Tags', samples: tagSamples }, { name: 'label_team', samples: ['api'] }],
    preview_rows: [['2026-09-01', '12.40', 'USD', 'Compute', tagSamples[0] ?? '', 'api']],
  };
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

  test('sends back the list of values of a field and the service name of the tax rows', async () => {
    const values = { Usage: 'usage', Tax: 'tax' };
    const cur: ImportDetail = {
      ...detail,
      columns: [...detail.columns, { name: 'LineItemType', samples: ['Usage'] }, { name: 'ItemType', samples: ['Tax'] }],
      mapping: {
        ...(detail.mapping as Mapping),
        tax_service_name: 'Tax',
        fields: [...(detail.mapping?.fields ?? []), { field: 'ChargeCategory', columns: ['LineItemType'], values }],
      },
    };
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue(cur);
    vi.spyOn(api, 'validateImport').mockResolvedValue({ job: { id: 'job-1' } } as Awaited<ReturnType<typeof api.validateImport>>);
    await renderMatch(cur);
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));
    const mapping = setMapping.mock.calls[0]?.[1].mapping;
    expect(mapping?.tax_service_name).toBe('Tax');
    expect(mapping?.fields).toContainEqual({ field: 'ChargeCategory', columns: ['LineItemType'], values });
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

  test('warns when the values of the Tags column are not tags', async () => {
    await renderMatch(withTagColumns(['team0', 'team1']));

    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Tags' }), 'column:Tags');

    expect(screen.getByText(/These values are not tags\. The tool reads tags written like \{"team":"api"\} or team=api;env=prod\./)).toBeDefined();
  });

  test('reads JSON and key=value tags without a warning', async () => {
    await renderMatch(withTagColumns(['{"team":"api"}', 'env=prod;team=web']));

    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Tags' }), 'column:Tags');

    expect(screen.queryByText(/These values are not tags/)).toBeNull();
  });

  test('reads tags from all columns with a prefix', async () => {
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue(detail);
    vi.spyOn(api, 'validateImport').mockResolvedValue({ job: { id: 'job-1' } } as Awaited<ReturnType<typeof api.validateImport>>);
    await renderMatch(withTagColumns(['']));

    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Tags' }), 'Columns that start with…');

    expect(screen.getByRole('textbox', { name: 'Start of the tag column names' })).toHaveProperty('value', 'label_');
    expect(screen.getByText('team=api')).toBeDefined();
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(setMapping.mock.calls[0]?.[1].mapping.fields).toContainEqual({ field: 'Tags', column_prefix: 'label_' });
  });

  test('updates the profile that the flow saved, after the user went back', async () => {
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue(detail);
    vi.spyOn(api, 'validateImport').mockResolvedValue({ job: { id: 'job-1' } } as Awaited<ReturnType<typeof api.validateImport>>);
    await renderMatch({ ...detail, mapping_profile_id: 'p1' }, { id: 'p1', name: 'My export' });

    expect(screen.getByRole('textbox', { name: 'Save as profile:' })).toHaveProperty('value', 'My export');
    expect(screen.getByText('Updates the profile My export.')).toBeDefined();
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));
    const request = setMapping.mock.calls[0]?.[1];
    expect(request?.save_as_profile).toBe('My export');
    expect(request?.update_profile).toBe(true);
    expect(request?.mapping_profile_id).toBe('p1');
  });

  test('does not update a profile that the flow did not save', async () => {
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue(detail);
    vi.spyOn(api, 'validateImport').mockResolvedValue({ job: { id: 'job-1' } } as Awaited<ReturnType<typeof api.validateImport>>);
    await renderMatch({ ...detail, mapping_profile_id: 'p1' });

    await userEvent.type(screen.getByRole('textbox', { name: 'Save as profile:' }), 'My export');
    expect(screen.queryByText(/Updates the profile/)).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(setMapping.mock.calls[0]?.[1].update_profile).toBeUndefined();
  });

  test('asks for a tag prefix instead of sending an empty one', async () => {
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue(detail);
    await renderMatch(withTagColumns(['']));

    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Tags' }), 'Columns that start with…');
    await userEvent.clear(screen.getByRole('textbox', { name: 'Start of the tag column names' }));
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));

    expect(screen.getByText('Type the start of the tag column names, for example label_.')).toBeDefined();
    expect(screen.getByText('Fix the fields marked above, then continue.')).toBeDefined();
    expect(setMapping).not.toHaveBeenCalled();
  });
});

describe('MatchColumns, usability', () => {
  test('moves the focus to the first field with an error when Continue fails', async () => {
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue(detail);
    await renderMatch({
      ...detail,
      mapping: { source_time_zone: 'UTC', fields: [] },
    });

    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));

    expect(document.activeElement).toBe(screen.getByRole('combobox', { name: 'Charge date' }));
    expect(setMapping).not.toHaveBeenCalled();
  });

  test('asks if a file with no cost or date column is a bill', async () => {
    await renderMatch({
      ...detail,
      columns: [{ name: 'email', samples: ['ann@example.com'] }],
      mapping: { source_time_zone: 'UTC', fields: [] },
    });
    expect(screen.getByText('This file has no cost or date columns. Is it a billing export?')).toBeDefined();
  });

  test('suggests the file type that the columns of the file fit', async () => {
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue({ ...detail, kind: 'metrics' });
    await renderMatch({
      ...detail,
      columns: [{ name: 'instance', samples: ['i-1'] }, { name: 'timestamp', samples: ['2026-09-01T00:00:00Z'] }],
      mapping: { source_time_zone: 'UTC', fields: [] },
      suggested_kind: 'metrics',
    });
    expect(
      screen.getByText('This file has no cost or date columns. Is it a billing export? It has the columns of a metrics file. Change the File type to Metrics.'),
    ).toBeDefined();
    await userEvent.click(screen.getByRole('button', { name: 'Change to Metrics' }));
    expect(setMapping).toHaveBeenCalledWith(detail.id, { kind: 'metrics', mapping: { fields: [], source_time_zone: 'UTC' } });
  });

  test('keeps the decimal comma of the proposal and sends the choice', async () => {
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue(detail);
    vi.spyOn(api, 'validateImport').mockResolvedValue({
      job: { id: 'job-1' },
    } as Awaited<ReturnType<typeof api.validateImport>>);
    await renderMatch({
      ...detail,
      mapping: {
        ...(detail.mapping ?? { source_time_zone: 'UTC', fields: [] }),
        decimal_separator: 'comma',
      },
    });

    const decimal = screen.getByRole('combobox', { name: 'Decimal separator' });
    expect(decimal).toHaveProperty('value', 'comma');
    expect(screen.queryByText(/no cost or date columns/)).toBeNull();
    await userEvent.selectOptions(decimal, 'point');
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));

    expect(setMapping.mock.calls[0]?.[1].mapping.decimal_separator).toBe('point');
  });

  test('keeps the detected decimal comma when the user chooses a profile with no separator', async () => {
    vi.spyOn(api, 'mappings').mockResolvedValue({
      profiles: [
        {
          id: 'generic',
          name: 'Generic FOCUS',
          version: 1,
          built_in: true,
          mapping: detail.mapping ?? { source_time_zone: 'UTC', fields: [] },
        },
      ],
    });
    renderWithApp(
      <MatchColumns
        detail={{
          ...detail,
          mapping: {
            ...(detail.mapping ?? { source_time_zone: 'UTC', fields: [] }),
            decimal_separator: 'comma',
          },
        }}
        savedProfile={undefined}
        onSaved={() => undefined}
        onValidating={() => undefined}
        onBack={() => undefined}
      />,
    );
    await screen.findByRole('option', { name: 'Generic FOCUS (built-in)' });

    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Saved profile:' }), 'generic');

    expect(screen.getByRole('combobox', { name: 'Decimal separator' })).toHaveProperty('value', 'comma');
  });

  test('leaves out the profile columns that the file does not have and says why', async () => {
    vi.spyOn(api, 'mappings').mockResolvedValue({
      profiles: [
        {
          id: 'generic',
          name: 'Generic FOCUS',
          version: 1,
          built_in: true,
          mapping: {
            source_time_zone: 'UTC',
            fields: [
              ...(detail.mapping?.fields ?? []),
              { field: 'ChargePeriodEnd', columns: ['ChargePeriodEnd'] },
              { field: 'ResourceId', columns: ['ResourceId'] },
            ],
          },
        },
      ],
    });
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue(detail);
    vi.spyOn(api, 'validateImport').mockResolvedValue({ job: { id: 'job-1' } } as Awaited<ReturnType<typeof api.validateImport>>);
    renderWithApp(
      <MatchColumns detail={detail} savedProfile={undefined} onSaved={() => undefined} onValidating={() => undefined} onBack={() => undefined} />,
    );
    await screen.findByRole('option', { name: 'Generic FOCUS (built-in)' });

    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Saved profile:' }), 'generic');

    expect(screen.getByText('Generic FOCUS expects ResourceId, which is not in this file.')).toBeDefined();
    expect(screen.queryByText('Generic FOCUS expects ChargePeriodEnd, which is not in this file.')).toBeNull();
    expect(screen.getByRole('combobox', { name: 'Resource ID' })).toHaveProperty('value', '');
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));
    const fields = setMapping.mock.calls[0]?.[1].mapping.fields.map((item) => item.field) ?? [];
    expect(fields).not.toContain('ChargePeriodEnd');
    expect(fields).not.toContain('ResourceId');
  });

  test('keeps a quoted column name as it is in a server error, and moves the focus to the error', async () => {
    vi.spyOn(api, 'setMapping').mockRejectedValue(
      new ApiError('problem', 422, {
        type: 'about:blank',
        title: 'Unprocessable Entity',
        status: 422,
        detail: 'The mapping cannot read this file: field ChargePeriodEnd uses the column "ChargePeriodEnd", which the file does not have.',
      }),
    );
    await renderMatch();

    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));

    const text = await screen.findByText(
      'The mapping cannot read this file: field "Charge end" uses the column "ChargePeriodEnd", which the file does not have.',
    );
    expect(document.activeElement?.contains(text)).toBe(true);
  });

  test('names the columns that made the tool pick a profile', async () => {
    vi.spyOn(api, 'mappings').mockResolvedValue({
      profiles: [{ id: 'mine', name: 'My AWS FOCUS EUR', version: 1, built_in: false, mapping: detail.mapping ?? { source_time_zone: 'UTC', fields: [] } }],
    });
    renderWithApp(
      <MatchColumns
        detail={{ ...detail, mapping_profile_id: 'mine' }}
        savedProfile={undefined}
        onSaved={() => undefined}
        onValidating={() => undefined}
        onBack={() => undefined}
      />,
    );
    expect(
      await screen.findByText('Picked because the column names match: ChargePeriodStart, BilledCost, BillingCurrency, and ServiceName.'),
    ).toBeDefined();
  });

  test('cancels a file that is not a bill when the user chooses another file', async () => {
    const cancel = vi.spyOn(api, 'cancelImport').mockResolvedValue({ ...detail, state: 'cancelled' });
    const onBack = vi.fn();
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [] });
    renderWithApp(
      <MatchColumns
        detail={{ ...detail, columns: [{ name: 'email', samples: ['ann@example.com'] }], mapping: { source_time_zone: 'UTC', fields: [] } }}
        savedProfile={undefined}
        onSaved={() => undefined}
        onValidating={() => undefined}
        onBack={onBack}
      />,
    );

    await userEvent.click(await screen.findByRole('button', { name: 'Choose another file' }));

    expect(cancel).toHaveBeenCalledWith('imp-1');
    expect(onBack).toHaveBeenCalled();
  });

  test('gives the proposal again when the user picks the detected profile again', async () => {
    const google: Mapping = {
      source_time_zone: 'America/Los_Angeles',
      fields: [...(detail.mapping?.fields ?? []), { field: 'SkuId', columns: ['sku_id'] }],
    };
    vi.spyOn(api, 'mappings').mockResolvedValue({
      profiles: [
        { id: 'generic', name: 'Generic FOCUS', version: 1, built_in: true, mapping: detail.mapping ?? google },
        { id: 'gcp', name: 'Google Cloud billing export', version: 1, built_in: true, mapping: google },
      ],
    });
    // The file has sku_description and no sku_id, so the server proposal reads the SKU from sku_description.
    const proposal: ImportDetail = {
      ...detail,
      mapping_profile_id: 'gcp',
      columns: [...detail.columns, { name: 'sku_description', samples: ['N1 core'] }],
      mapping: { ...google, fields: [...(detail.mapping?.fields ?? []), { field: 'SkuId', columns: ['sku_description'] }] },
    };
    renderWithApp(
      <MatchColumns detail={proposal} savedProfile={undefined} onSaved={() => undefined} onValidating={() => undefined} onBack={() => undefined} />,
    );
    await screen.findByRole('option', { name: 'Generic FOCUS (built-in)' });
    const sku = screen.getByRole('combobox', { name: 'SKU' });
    expect(sku).toHaveProperty('value', 'column:sku_description');

    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Saved profile:' }), 'generic');
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Saved profile:' }), 'gcp');

    expect(sku).toHaveProperty('value', 'column:sku_description');
  });

  test('a metrics file shows its type and its own fields, and a missing field shows its error', async () => {
    const metrics: ImportDetail = {
      ...detail,
      kind: 'metrics',
      source_name: 'metrics-sep.csv',
      columns: [
        { name: 'ResourceId', samples: ['i-web-2:9100'] },
        { name: 'Timestamp', samples: ['2026-09-01T00:00:00Z'] },
        { name: 'MetricName', samples: ['cpu_utilization_pct'] },
        { name: 'Value', samples: ['3.5'] },
      ],
      mapping: {
        source_time_zone: 'UTC',
        fields: [
          { field: 'ResourceId', columns: ['ResourceId'] },
          { field: 'Timestamp', columns: ['Timestamp'] },
          { field: 'MetricName', columns: ['MetricName'] },
        ],
      },
    };
    const setMapping = vi.spyOn(api, 'setMapping');
    await renderMatch(metrics);
    expect(screen.getByLabelText<HTMLSelectElement>('File type:').value).toBe('metrics');
    expect(screen.getByLabelText('Metric name')).toBeDefined();
    expect(screen.getByLabelText('Labels')).toBeDefined();
    expect(screen.queryByLabelText('Cost')).toBeNull();
    expect(screen.queryByText('More fields')).toBeNull();
    expect(screen.getByText('Times with no offset use this time zone.')).toBeDefined();
    expect(screen.getByLabelText('Save as profile:').getAttribute('placeholder')).toBe('My metrics export');

    await userEvent.click(screen.getByRole('button', { name: 'Continue' }));
    expect(screen.getByText('Choose the column that holds the value of each sample.')).toBeDefined();
    expect(document.activeElement).toBe(screen.getByLabelText('Value'));
    expect(setMapping).not.toHaveBeenCalled();
  });

  test('a new file type asks the server for a new proposal', async () => {
    const setMapping = vi.spyOn(api, 'setMapping').mockResolvedValue({ ...detail, kind: 'inventory' });
    await renderMatch();
    expect(screen.getByLabelText<HTMLSelectElement>('File type:').value).toBe('billing');
    await userEvent.selectOptions(screen.getByLabelText('File type:'), 'Inventory');
    expect(setMapping).toHaveBeenCalledWith('imp-1', { kind: 'inventory', mapping: { fields: [], source_time_zone: 'UTC' } });
  });

  test('the profile list shows only the profiles of the file type', async () => {
    vi.spyOn(api, 'mappings').mockResolvedValue({
      profiles: [
        { id: 'p1', name: 'Generic FOCUS', version: 1, built_in: true, mapping: { fields: [], source_time_zone: 'UTC' } },
        { id: 'p2', name: 'Generic metrics', version: 1, built_in: true, mapping: { kind: 'metrics', fields: [], source_time_zone: 'UTC' } },
      ],
    });
    renderWithApp(
      <MatchColumns detail={{ ...detail, kind: 'metrics' }} savedProfile={undefined} onSaved={() => undefined} onValidating={() => undefined} onBack={() => undefined} />,
    );
    const profile = await screen.findByLabelText<HTMLSelectElement>('Saved profile:');
    await screen.findByRole('option', { name: 'Generic metrics (built-in)' });
    expect(Array.from(profile.options, (option) => option.textContent)).toEqual(['Detect automatically', 'Generic metrics (built-in)']);
  });
});

