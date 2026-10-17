import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import type { ImportDetail, SourcePartition } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ReviewProblems } from './ReviewProblems.tsx';

afterEach(cleanup);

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

function renderReview(review: ImportDetail = detail) {
  renderWithApp(<ReviewProblems detail={review} onCommitting={() => undefined} onBack={() => undefined} />);
}

describe('ReviewProblems', () => {
  test('with Replace, counts all rows of the replaced partitions, also their duplicates', async () => {
    renderReview();
    expect(await screen.findByRole('button', { name: 'Import 12,005 rows' })).toBeDefined();
    expect(screen.getByText('12,005 rows are ready to import.')).toBeDefined();
    expect(screen.getByText('40 rows are already in the workspace and will be skipped.')).toBeDefined();
  });

  test('with Skip, counts only the new rows and skips all duplicates', async () => {
    renderReview();
    await userEvent.click(await screen.findByRole('radio', { name: /Keep the old data/ }));
    expect(screen.getByRole('button', { name: 'Import 5 rows' })).toBeDefined();
    expect(screen.getByText('5 rows are ready to import.')).toBeDefined();
    expect(screen.getByText('12,022 rows are already in the workspace and will be skipped.')).toBeDefined();
  });

  test('without conflicts, counts only the new rows', async () => {
    renderReview({
      ...detail,
      rows_duplicate: 40,
      rows_conflict: 0,
      partitions: [partition('2026-09-01', { fresh: 5, duplicate: 0, conflict: 0 }), partition('2026-08-01', { fresh: 0, duplicate: 40, conflict: 0 })],
    });
    expect(await screen.findByRole('button', { name: 'Import 5 rows' })).toBeDefined();
    expect(screen.getByText('40 rows are already in the workspace and will be skipped.')).toBeDefined();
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
    expect(await screen.findByText('11,982 rows are already in the workspace. The replace imports them again.')).toBeDefined();
    await userEvent.click(screen.getByRole('radio', { name: /Keep the old data/ }));
    expect(screen.getByText('11,982 rows are already in the workspace and will be skipped.')).toBeDefined();
  });

  test('shows the changed rows with the cost before', async () => {
    renderReview(september);
    await userEvent.click(await screen.findByRole('button', { name: 'Show rows' }));
    const cells = Array.from(screen.getByRole('table').querySelectorAll('th, td'), (cell) => cell.textContent);
    expect(cells).toEqual(['Row', 'Charge date', 'Service', 'Cost', 'Cost before', '12', '2026-09-03', 'Compute', '6.00 USD', '5.50 USD']);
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
    expect(screen.getAllByRole('button', { name: 'Download rejected rows' })).toHaveLength(2);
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
    expect(await screen.findByText('3 rows have errors and will be skipped.')).toBeDefined();
    expect(screen.getByText('3 rows: Tags is not a JSON object. The rows are skipped.')).toBeDefined();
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
            message: 'Charge type is not in the file.',
            row_count: 5,
            examples: [{ source_row: 2 }],
          },
        ],
      },
    });
    expect(await screen.findByText(/^Charge type is not in the file\. The tool treats positive amounts as usage/)).toBeDefined();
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
    expect(await screen.findByText('1 row: Charge date is not a valid date. The row is skipped.')).toBeDefined();
    expect(screen.getByText('2 rows: Region is empty. They still count in all totals.')).toBeDefined();
  });
});
