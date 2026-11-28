import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { ImportDetail, SourcePartition } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ReviewProblems } from './ReviewProblems.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function partition(month: string, rows: { fresh: number; duplicate: number; conflict: number }): SourcePartition {
  return {
    provider: 'aws',
    billing_account_id: 'prod-main',
    billing_period_start: month,
    active_records: rows.duplicate + rows.conflict,
    replaced: false,
    rows_new: rows.fresh,
    rows_duplicate: rows.duplicate,
    rows_conflict: rows.conflict,
  };
}

// A re-export of September with 18 restated rows, and an August partition that is only duplicates.
const detail: ImportDetail = {
  id: 'imp-2',
  source_name: 'billing-sep.csv',
  input_method: 'upload',
  kind: 'billing',
  state: 'validated',
  created_at: '2026-10-02T10:00:00Z',
  fingerprint: 'abc123',
  currencies: ['USD'],
  rows_new: 5,
  rows_duplicate: 11982 + 40,
  rows_conflict: 18,
  rows_rejected: 0,
  record_count: 0,
  superseded_records: 0,
  replaced: false,
  files: [],
  columns: [],
  preview_rows: [],
  partitions: [
    partition('2026-09-01', { fresh: 5, duplicate: 11982, conflict: 18 }),
    partition('2026-08-01', { fresh: 0, duplicate: 40, conflict: 0 }),
  ],
  totals: [],
  events: [],
  validation: { rows_ready: 5, problems: [], currencies: ['USD'] },
};

function renderReview(review: ImportDetail = detail, onStale: () => void = () => undefined) {
  renderWithApp(<ReviewProblems detail={review} onCommitting={() => undefined} onBack={() => undefined} onStale={onStale} />);
}

describe('ReviewProblems', () => {
  test('with Replace, counts all rows of the replaced partitions, also their duplicates', async () => {
    renderReview();
    expect(await screen.findByRole('button', { name: 'Import 12,005 rows' })).toBeDefined();
    expect(screen.getByText('12,005 rows are ready to import.')).toBeDefined();
    expect(screen.getByText('40 rows are already in the workspace. The tool will skip them.')).toBeDefined();
  });

  test('with Skip, counts only the new rows and skips all duplicates', async () => {
    renderReview();
    await userEvent.click(await screen.findByRole('radio', { name: /Keep the old data/ }));
    expect(screen.getByRole('button', { name: 'Import 5 rows' })).toBeDefined();
    expect(screen.getByText('5 rows are ready to import.')).toBeDefined();
    expect(screen.getByText('12,022 rows are already in the workspace. The tool will skip them.')).toBeDefined();
  });

  test('without conflicts, counts only the new rows', async () => {
    renderReview({
      ...detail,
      rows_duplicate: 40,
      rows_conflict: 0,
      partitions: [partition('2026-09-01', { fresh: 5, duplicate: 0, conflict: 0 }), partition('2026-08-01', { fresh: 0, duplicate: 40, conflict: 0 })],
    });
    expect(await screen.findByRole('button', { name: 'Import 5 rows' })).toBeDefined();
    expect(screen.getByText('40 rows are already in the workspace. The tool will skip them.')).toBeDefined();
    expect(screen.queryByRole('radio')).toBeNull();
  });
});

describe('ReviewProblems, restated rows', () => {
  const september = {
    ...detail,
    rows_duplicate: 11982,
    partitions: [partition('2026-09-01', { fresh: 5, duplicate: 11982, conflict: 18 })],
    conflict_examples: [{ source_row: 12, charge_date: '2026-09-03', service: 'Compute', cost: '6.00 USD', value: '5.50 USD' }],
  };

  test('says how many records a replace takes out of the totals', async () => {
    renderReview(september);
    expect(
      await screen.findByText(
        /This replaces the 12,000 records of September 2026 for account prod-main that are in the workspace now\. Records that are not in this file no longer count in totals\./,
      ),
    ).toBeDefined();
  });

  test('keeps the line about rows in the workspace with both choices', async () => {
    renderReview(september);
    expect(
      await screen.findByText('11,982 rows are already in the workspace. The replacement imports these rows again.'),
    ).toBeDefined();
    await userEvent.click(screen.getByRole('radio', { name: /Keep the old data/ }));
    expect(screen.getByText('11,982 rows are already in the workspace. The tool will skip them.')).toBeDefined();
  });

  test('shows the changed rows with the cost before', async () => {
    renderReview(september);
    await userEvent.click(await screen.findByRole('button', { name: 'Show rows' }));
    const cells = Array.from(screen.getByRole('table').querySelectorAll('th, td'), (cell) => cell.textContent);
    expect(cells).toEqual(['Row', 'Charge date', 'Service', 'Cost', 'Cost before', '12', '2026-09-03', 'Compute', '6.00 USD', '5.50 USD']);
  });
});

describe('ReviewProblems, metric lines', () => {
  test('each metric problem is a full sentence that counts its rows', async () => {
    const line = (code: 'count_negative' | 'unit_invalid' | 'percent_out_of_range' | 'time_future', level: 'error' | 'warning', row_count: number, rest: object) => ({
      code,
      level,
      message: 'Use percent for cpu_utilization_pct. The tool does not convert units.',
      row_count,
      examples: [],
      ...rest,
    });
    renderReview({
      ...detail,
      kind: 'metrics',
      rows_rejected: 3,
      validation: {
        rows_ready: 5,
        currencies: [],
        problems: [
          line('count_negative', 'error', 1, { field: 'Value' }),
          line('unit_invalid', 'error', 2, { field: 'Unit' }),
          line('percent_out_of_range', 'warning', 1, { field: 'Value' }),
          line('time_future', 'warning', 2, { field: 'Timestamp', check_date: '2026-11-01' }),
        ],
      },
    });
    expect(
      await screen.findByText(
        '1 row has a value below 0. Counts and Kubernetes requests and usage cannot be below 0. The tool skips the row.',
      ),
    ).toBeDefined();
    expect(
      screen.getByText(
        '2 rows have units that do not fit their metric. Use percent for cpu_utilization_pct. The tool does not convert units. The tool skips the rows.',
      ),
    ).toBeDefined();
    expect(screen.getByText('1 row has a percent below 0 or above 100. The tool keeps it.')).toBeDefined();
    expect(screen.getByText('2 rows have a time after the day of the check, Nov 1. Check the year or the time zone.')).toBeDefined();
  });
});

describe('ReviewProblems, example rows', () => {
  test('shows each example row with its charge date, service, cost, and the value with the problem', async () => {
    renderReview({
      ...detail,
      rows_rejected: 25,
      validation: {
        rows_ready: 5,
        currencies: ['USD'],
        problems: [
          {
            code: 'date_invalid',
            level: 'error',
            field: 'ChargePeriodEnd',
            message: 'Charge end is not a valid date, or it is not after the charge date. The row is skipped.',
            row_count: 25,
            examples: [
              { source_row: 4, value: '2026-13-01', charge_date: '2026-09-01', service: 'Compute', cost: '12.40' },
              { source_row: 7, value: 'soon', charge_date: '2026-09-02', service: 'DNS', cost: '0.50' },
            ],
          },
        ],
      },
    });
    await userEvent.click(await screen.findByRole('button', { name: 'Show rows' }));

    const table = screen.getByRole('table');
    expect(Array.from(table.querySelectorAll('th'), (cell) => cell.textContent)).toEqual(['Row', 'Charge date', 'Service', 'Cost', 'Charge end']);
    expect(Array.from(table.querySelectorAll('tbody tr:first-child td'), (cell) => cell.textContent)).toEqual([
      '4',
      '2026-09-01',
      'Compute',
      '12.40',
      '2026-13-01',
    ]);
    expect(screen.getByText('And 23 more rows.')).toBeDefined();
    // The step has one download of the rejected rows, under all lines.
    expect(screen.getAllByRole('button', { name: 'Download rejected rows' })).toHaveLength(1);
  });

  test('shows a metric sample with its own columns and the file of a folder import', async () => {
    renderReview({
      ...detail,
      kind: 'metrics',
      rows_rejected: 1,
      validation: {
        rows_ready: 5,
        currencies: [],
        problems: [
          {
            code: 'value_too_large',
            level: 'error',
            field: 'Value',
            message: 'The value is too large.',
            row_count: 1,
            examples: [
              {
                source_file: 'sample-a.csv',
                source_row: 2,
                value: '2e15',
                resource: 'i-web-1',
                time: '2026-09-01T00:00:00Z',
                metric: 'cpu_utilization_pct',
                metric_value: '2e15',
                unit: 'percent',
              },
            ],
          },
        ],
      },
    });
    await userEvent.click(await screen.findByRole('button', { name: 'Show rows' }));

    const table = screen.getByRole('table');
    expect(Array.from(table.querySelectorAll('th'), (cell) => cell.textContent)).toEqual(['Row', 'Resource', 'Time', 'Metric', 'Value', 'Unit']);
    expect(Array.from(table.querySelectorAll('tbody td'), (cell) => cell.textContent)).toEqual([
      'sample-a.csv, row 2',
      'i-web-1',
      '2026-09-01T00:00:00Z',
      'cpu_utilization_pct',
      '2e15',
      'percent',
    ]);
  });

  test('shows an inventory record with its own columns and the value of a field that has no column', async () => {
    renderReview({
      ...detail,
      kind: 'inventory',
      rows_rejected: 1,
      validation: {
        rows_ready: 5,
        currencies: [],
        problems: [
          {
            code: 'value_invalid',
            level: 'error',
            field: 'RetentionDays',
            message: 'Retention days is not a whole number of 0 or more.',
            row_count: 1,
            examples: [{ source_row: 3, value: '-3', resource: 'i-y', resource_type: 'instance', observed_at: '2026-09-30' }],
          },
        ],
      },
    });
    expect(await screen.findByText('1 row has a retention that the tool does not know. The tool skips the row.')).toBeDefined();
    await userEvent.click(screen.getByRole('button', { name: 'Show rows' }));

    const table = screen.getByRole('table');
    expect(Array.from(table.querySelectorAll('th'), (cell) => cell.textContent)).toEqual([
      'Row',
      'Resource',
      'Type',
      'State',
      'Observed at',
      'Retention days',
    ]);
    expect(Array.from(table.querySelectorAll('tbody td'), (cell) => cell.textContent)).toEqual(['3', 'i-y', 'instance', '–', '2026-09-30', '-3']);
  });
});

describe('ReviewProblems, errors', () => {
  test('names the reason also when all errors have one reason', async () => {
    renderReview({
      ...detail,
      rows_conflict: 0,
      rows_rejected: 3,
      partitions: [],
      validation: {
        rows_ready: 5,
        currencies: ['USD'],
        problems: [
          { code: 'value_invalid', level: 'error', field: 'Tags', message: 'Tags is not a JSON object.', row_count: 3, examples: [] },
        ],
      },
    });
    expect(await screen.findByText('3 rows have errors. The tool will skip them.')).toBeDefined();
    expect(
      screen.getByText(
        '3 rows have tags that the tool cannot read. Use key=value text, for example team=api;env=prod, or a JSON object. The tool skips the rows.',
      ),
    ).toBeDefined();
  });
});

describe('ReviewProblems, notes', () => {
  test('shows a field that is not in the file as one note with no rows', async () => {
    renderReview({
      ...detail,
      rows_conflict: 0,
      partitions: [],
      mapping: { source_time_zone: 'UTC', fields: [] },
      validation: {
        rows_ready: 5,
        currencies: ['USD'],
        problems: [
          {
            code: 'charge_category_inferred',
            level: 'warning',
            field: 'ChargeCategory',
            message: 'Charge category is not in the file.',
            row_count: 5,
            examples: [{ source_row: 2 }],
          },
        ],
      },
    });
    expect(await screen.findByText(/^Charge category is not in the file\. The tool treats positive amounts as usage/)).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Show rows' })).toBeNull();
  });
});

describe('ReviewProblems, wording', () => {
  test('fits the consequence to one row', async () => {
    renderReview({
      ...detail,
      rows_conflict: 0,
      rows_rejected: 1,
      partitions: [],
      validation: {
        rows_ready: 5,
        currencies: ['USD'],
        problems: [
          { code: 'date_invalid', level: 'error', field: 'ChargePeriodStart', message: 'Charge date is not a valid date.', row_count: 1, examples: [] },
          { code: 'optional_field_empty', level: 'warning', field: 'RegionId', message: 'Region is empty.', row_count: 2, examples: [] },
        ],
      },
    });
    expect(
      await screen.findByText(
        '1 row has no valid charge date. The tool reads ISO 8601 dates, for example 2026-09-01 or 2026-09-01T10:00:00Z, or the date format of the mapping. For Azure, export the type Cost and usage (FOCUS). The tool skips the row.',
      ),
    ).toBeDefined();
    expect(screen.getByText('2 rows have no region. They still count in all totals.')).toBeDefined();
  });

  test('gives the date fix of the CLI only for the charge date', async () => {
    renderReview({
      ...detail,
      rows_conflict: 0,
      rows_rejected: 2,
      partitions: [],
      validation: {
        rows_ready: 5,
        currencies: ['USD'],
        problems: [
          { code: 'date_invalid', level: 'error', field: 'ChargePeriodStart', message: 'Charge date is not a valid date.', row_count: 1, examples: [] },
          { code: 'date_invalid', level: 'error', field: 'BillingPeriodStart', message: 'Invoice month is not a valid date.', row_count: 1, examples: [] },
        ],
      },
    });
    expect(await screen.findByText(/^1 row has no valid charge date\. The tool reads ISO 8601 dates.*For Azure, export the type Cost and usage \(FOCUS\)\./)).toBeDefined();
    expect(screen.queryAllByText(/For Azure/)).toHaveLength(1);
  });
});

describe('ReviewProblems, usability', () => {
  const onlyRestated = {
    ...detail,
    rows_new: 0,
    rows_duplicate: 143,
    rows_conflict: 9,
    partitions: [partition('2026-09-01', { fresh: 0, duplicate: 143, conflict: 9 })],
    validation: {
      rows_ready: 0,
      currencies: ['USD'],
      problems: [
        {
          code: 'optional_field_empty' as const,
          level: 'warning' as const,
          field: 'SubAccountId' as const,
          message: 'Sub-account is empty.',
          row_count: 152,
          examples: [{ source_row: 2 }],
        },
        {
          code: 'charge_period_spread' as const,
          level: 'info' as const,
          field: 'ChargePeriodEnd' as const,
          message: 'Charges are longer than one day.',
          row_count: 1,
          examples: [],
        },
      ],
    },
  };

  test('says that nothing is new when the old data stays, and keeps the button off', async () => {
    renderReview(onlyRestated);
    expect(await screen.findByRole('button', { name: 'Import 152 rows' })).toBeDefined();
    await userEvent.click(screen.getByRole('radio', { name: /Keep the old data/ }));
    const button = screen.getByRole('button', {
      name: 'Nothing new to import',
    });
    expect((button as HTMLButtonElement).disabled).toBe(true);
  });

  test('puts the help of Replace on a line of its own', async () => {
    renderReview(onlyRestated);
    const help = await screen.findByText(/^This replaces the 152 records/);
    expect(help.className).toMatch(/radioHelp/);
  });

  test('shows a field that is empty in every row once, as a note about the file', async () => {
    renderReview(onlyRestated);
    expect(await screen.findByText('Sub-account is empty in this file.')).toBeDefined();
    expect(screen.queryByText(/152 rows: Sub-account/)).toBeNull();
  });

  test('says one row is longer than one day in the singular', async () => {
    renderReview(onlyRestated);
    expect(await screen.findByText('1 row is longer than one day. Daily totals spread it over its days.')).toBeDefined();
  });

  test('shows the question about restated rows before the warnings', async () => {
    renderReview(onlyRestated);
    const question = await screen.findByText('Cloud providers sometimes restate past charges. What should happen?');
    const note = screen.getByText('Sub-account is empty in this file.');
    expect(question.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  test('loads the import again on a conflict, and keeps the error while the step stays', async () => {
    const problem = {
      type: 'about:blank',
      title: 'Conflict',
      status: 409,
      detail: 'billing-sep.csv is already imported.',
      fix: 'Open that import to see its rows.',
    };
    vi.spyOn(api, 'commitImport').mockRejectedValue(new ApiError('problem', 409, problem));
    const onStale = vi.fn();
    renderReview(detail, onStale);
    await userEvent.click(await screen.findByRole('button', { name: 'Import 12,005 rows' }));
    expect(onStale).toHaveBeenCalled();
    // While the import is still validated here, the step keeps the error.
    expect(screen.getByText('billing-sep.csv is already imported.')).toBeDefined();
  });

  test('names the time zone of rows that cover two dates', async () => {
    renderReview({
      ...detail,
      rows_conflict: 0,
      partitions: [],
      source_time_zone: 'America/Los_Angeles',
      validation: {
        rows_ready: 5,
        currencies: ['USD'],
        problems: [
          {
            code: 'charge_period_split',
            level: 'info',
            field: 'ChargePeriodEnd',
            message: 'Charges of one day or less cover two dates in America/Los_Angeles. Daily totals split them.',
            row_count: 2,
            examples: [],
          },
        ],
      },
    });
    expect(await screen.findByText('2 rows cover two dates in America/Los_Angeles. Daily totals split them.')).toBeDefined();
  });
});

describe('ReviewProblems, more lines', () => {
  test('keeps the decimal comma hint on its own line of bad amounts', async () => {
    renderReview({
      ...detail,
      rows_conflict: 0,
      rows_rejected: 2,
      partitions: [],
      validation: {
        rows_ready: 5,
        currencies: ['USD'],
        problems: [
          { code: 'amount_invalid', level: 'error', field: 'BilledCost', message: 'Cost is not a number.', row_count: 1, examples: [] },
          {
            code: 'amount_invalid',
            level: 'error',
            field: 'BilledCost',
            message: 'Cost is not a number. The file seems to write amounts with a decimal comma.',
            row_count: 1,
            examples: [],
            decimal_hint: 'comma',
          },
        ],
      },
    });
    expect(await screen.findByText('1 row has no valid cost. The value is not a number. The tool skips the row.')).toBeDefined();
    expect(
      screen.getByText(
        '1 row has no valid cost. The value is not a number. The file seems to write amounts with a decimal comma, for example 5,41. Set the decimal separator to comma. The tool skips the row.',
      ),
    ).toBeDefined();
  });

  test('warns about charge dates after the day of the check, and keeps the rows', async () => {
    renderReview({
      ...detail,
      rows_conflict: 0,
      partitions: [],
      validation: {
        rows_ready: 5,
        currencies: ['USD'],
        problems: [
          {
            code: 'charge_date_future',
            level: 'warning',
            field: 'ChargePeriodStart',
            message: 'Charge dates are after the day of the check, 2026-10-25. Check the year or the time zone.',
            row_count: 12,
            check_date: '2026-10-25',
            examples: [],
          },
        ],
      },
    });
    expect(await screen.findByText('12 rows have charge dates after the day of the check, Oct 25. Check the year or the time zone.')).toBeDefined();
    expect(screen.getByRole('button', { name: 'Import 5 rows' })).toBeDefined();
  });

  test('offers all changed rows as a download when the list shows only some of them', async () => {
    const download = vi.spyOn(api, 'downloadChangedRows').mockResolvedValue('billing-sep-changed.csv');
    renderReview({
      ...detail,
      rows_conflict: 21,
      conflict_examples: Array.from({ length: 20 }, (_, index) => ({ source_row: index + 2, charge_date: '2026-09-03', cost: '6.00 USD', value: '5.50 USD' })),
    });

    await userEvent.click(await screen.findByRole('button', { name: 'Show rows' }));
    expect(screen.getByText('And 1 more row.')).toBeDefined();
    await userEvent.click(screen.getByRole('button', { name: 'Download all changed rows' }));

    expect(download).toHaveBeenCalledWith('imp-2');
  });

  test('a metrics file counts samples, has no question about restated charges, and names the count on the button', async () => {
    const metrics: ImportDetail = {
      ...detail,
      kind: 'metrics',
      rows_new: 84000,
      rows_duplicate: 1200,
      rows_conflict: 0,
      partitions: [],
      validation: {
        rows_ready: 84000,
        currencies: [],
        problems: [
          {
            code: 'alias_unlinked',
            level: 'info',
            field: 'ResourceId',
            row_count: 1680,
            examples: [],
            message: '6 metric resources have no link to the bill. Rules cannot use them. You can match them after the import.',
          },
        ],
      },
    };
    renderWithApp(<ReviewProblems detail={metrics} onCommitting={() => undefined} onBack={() => undefined} onStale={() => undefined} />);
    expect(await screen.findByText('84,000 samples are ready to import.')).toBeDefined();
    // The server writes this line in full, with its own count.
    expect(screen.getByText('6 metric resources have no link to the bill. Rules cannot use them. You can match them after the import.')).toBeDefined();
    expect(screen.getByText('1,200 samples are already in the workspace. The tool will skip them.')).toBeDefined();
    expect(screen.queryByText(/restate/)).toBeNull();
    expect(screen.getByRole('button', { name: 'Import 84,000 samples' })).toBeDefined();
  });

  test('an inventory file names records on the button', async () => {
    const inventory: ImportDetail = {
      ...detail,
      kind: 'inventory',
      rows_duplicate: 0,
      rows_conflict: 0,
      partitions: [],
      validation: { rows_ready: 1920, currencies: [], problems: [] },
    };
    renderWithApp(<ReviewProblems detail={inventory} onCommitting={() => undefined} onBack={() => undefined} onStale={() => undefined} />);
    expect(await screen.findByRole('button', { name: 'Import 1,920 records' })).toBeDefined();
  });

  test.each([
    ['en-US', '−1,000,000,000,000,000 to 1,000,000,000,000,000'],
    ['de-DE', '−1.000.000.000.000.000 to 1.000.000.000.000.000'],
  ])('a metric value that is too large says the allowed range in %s, and the row is skipped', async (locale, range) => {
    const metrics: ImportDetail = {
      ...detail,
      kind: 'metrics',
      rows_duplicate: 0,
      rows_conflict: 0,
      rows_rejected: 2,
      partitions: [],
      validation: {
        rows_ready: 10,
        currencies: [],
        problems: [
          {
            code: 'value_too_large',
            level: 'error',
            field: 'Value',
            row_count: 2,
            examples: [{ source_row: 4, value: '1e30' }],
            message: 'The value is too large. Use values from -1,000,000,000,000,000 to 1,000,000,000,000,000.',
          },
        ],
      },
    };
    renderWithApp(<ReviewProblems detail={metrics} onCommitting={() => undefined} onBack={() => undefined} onStale={() => undefined} />, {
      locale,
    });
    expect(await screen.findByText(`2 rows have a value that is too large. Use values from ${range}. The tool skips the rows.`)).toBeDefined();
  });
});

describe('ReviewProblems with a month of a billing connection', () => {
  // The rows of the file are new, but the month comes from a connection, so the commit needs a choice (section 5.1.7).
  const held: SourcePartition = {
    ...partition('2026-09-01', { fresh: 12_402, duplicate: 0, conflict: 0 }),
    billing_account_id: '111122223333',
    active_records: 12_380,
    connection_name: 'AWS billing',
    connection_kind: 'billing_connection',
  };
  const file: ImportDetail = {
    ...detail,
    rows_new: 12_402,
    rows_duplicate: 0,
    rows_conflict: 0,
    partitions: [held],
    validation: { rows_ready: 12_402, problems: [], currencies: ['USD'] },
  };

  test('names the connection and keeps its data by default', async () => {
    const commit = vi.spyOn(api, 'commitImport').mockResolvedValue({ job: { id: 'job-1' } } as Awaited<ReturnType<typeof api.commitImport>>);
    renderReview(file);
    expect(await screen.findByText('September 2026 for account 111122223333 comes from the connection AWS billing.')).toBeDefined();
    const keep = screen.getByRole<HTMLInputElement>('radio', { name: 'Keep the data of the connection and skip these 12,402 rows' });
    expect(keep.checked).toBe(true);
    expect(screen.getByText('0 rows are ready to import.')).toBeDefined();
    expect(screen.getByText(/The connection replaces it again when the export of September changes\./)).toBeDefined();
    // No row of the month changed, so no line says so.
    expect(screen.queryByText(/changed since the last import/)).toBeNull();
    // With no new row, the commit still records the choice.
    await userEvent.click(screen.getByRole('button', { name: 'Skip 12,402 rows' }));
    expect(commit).toHaveBeenCalledWith('imp-2', { conflict_choice: 'skip' });
  });

  test('Replace writes the file and sends the choice', async () => {
    const commit = vi.spyOn(api, 'commitImport').mockResolvedValue({ job: { id: 'job-1' } } as Awaited<ReturnType<typeof api.commitImport>>);
    renderReview(file);
    await userEvent.click(await screen.findByRole('radio', { name: /Replace September 2026 with this file/ }));
    expect(screen.getByText('12,402 rows are ready to import.')).toBeDefined();
    await userEvent.click(screen.getByRole('button', { name: 'Import 12,402 rows' }));
    expect(commit).toHaveBeenCalledWith('imp-2', { conflict_choice: 'replace' });
  });

  test('one question covers the changed rows and the month of the connection', async () => {
    const changed = { ...held, rows_new: 2, rows_duplicate: 12_390, rows_conflict: 10 };
    renderReview({
      ...detail,
      rows_new: 7,
      rows_duplicate: detail.rows_duplicate + 12_390,
      rows_conflict: 28,
      partitions: [...detail.partitions, changed],
      validation: { rows_ready: 7, problems: [], currencies: ['USD'] },
    });
    expect(await screen.findByText('28 rows changed since the last import of September.')).toBeDefined();
    expect(screen.getAllByRole('radio')).toHaveLength(2);
    // Keep writes the 5 new rows of the other September partition only.
    expect(screen.getByText('5 rows are ready to import.')).toBeDefined();
    expect(screen.getByRole('button', { name: 'Import 5 rows' })).toBeDefined();
    // Replace writes all rows of both September partitions: 7 new, 28 changed and 11,982 + 12,390 duplicates.
    await userEvent.click(screen.getByRole('radio', { name: /Replace September 2026 with this file/ }));
    expect(screen.getByText('24,407 rows are ready to import.')).toBeDefined();
    expect(screen.getByRole('button', { name: 'Import 24,407 rows' })).toBeDefined();
  });

  test('replaces a month of a quick start with no question', async () => {
    const commit = vi.spyOn(api, 'commitImport').mockResolvedValue({ job: { id: 'job-1' } } as Awaited<ReturnType<typeof api.commitImport>>);
    const totals = { ...held, connection_name: 'AWS cost totals', connection_kind: 'quick_start' as const };
    renderReview({ ...file, rows_new: 12_402, rows_conflict: 0, partitions: [totals], validation: { rows_ready: 12_402, problems: [], currencies: ['USD'] } });
    expect(await screen.findByText('September 2026 replaces the totals of the quick start AWS cost totals.')).toBeDefined();
    await userEvent.click(screen.getByRole('button', { name: 'Import 12,402 rows' }));
    expect(screen.queryAllByRole('radio')).toHaveLength(0);
    expect(screen.queryByText(/comes from the connection/)).toBeNull();
    expect(commit).toHaveBeenCalledWith('imp-2', {});
  });
});
