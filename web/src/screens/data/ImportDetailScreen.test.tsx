import { cleanup, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { ImportDetail } from '../../api/types.ts';
import { aBillingConnection, billingConnectors } from '../../test/connections.ts';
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
    replaced: false,
    files: [],
    columns: [],
    preview_rows: [],
    partitions: [],
    totals: [],
    events: [],
    ...changes,
  };
}

const GENERIC_FOCUS = { id: 'generic-focus', name: 'Generic FOCUS', version: 1, built_in: true, mapping: { kind: 'billing' as const, fields: [], source_time_zone: 'UTC' } };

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

  test('a metrics import shows its samples for each metric and the resources with no link', async () => {
    renderDetail(
      anImport({
        kind: 'metrics',
        source_name: 'metrics-sep.csv',
        record_count: 84000,
        rows_new: 84000,
        charge_period: { from: '2026-09-01', to: '2026-09-30' },
        metric_counts: [
          { metric_name: 'cpu_utilization_pct', samples: 42000 },
          { metric_name: 'storage_used_bytes', samples: 42000 },
        ],
        unlinked_aliases: 6,
      }),
    );
    expect(await screen.findByText('Sample dates')).toBeDefined();
    expect(screen.getByText('84,000 samples. 84,000 new, 0 already in the workspace, 0 rejected.')).toBeDefined();
    expect(screen.getByText('cpu_utilization_pct')).toBeDefined();
    expect(screen.getAllByText('42,000 samples')).toHaveLength(2);
    expect(screen.getByText(/6 resources have no link to the bill\. Rules cannot use them\./)).toBeDefined();
    expect(screen.getByRole('link', { name: 'Match resources' }).getAttribute('href')).toBe('/data/resources');
    expect(screen.queryByText('Currencies')).toBeNull();
    expect(screen.queryByRole('link', { name: 'Open in Explore' })).toBeNull();
  });

  test('the delete dialog of an import with no active records says that totals do not change', async () => {
    renderDetail(anImport({ source_name: 'aws-sep.csv', record_count: 0, charge_period: { from: '2026-09-01', to: '2026-09-05' } }));
    await userEvent.click(await screen.findByRole('button', { name: 'Delete import' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete aws-sep.csv?' });
    expect(dialog.textContent).toContain('This import has no active records. Totals do not change.');
  });

  test('a rejected row of a fetch import names its charge month, not its row in the export file', async () => {
    vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: billingConnectors });
    vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aBillingConnection()] });
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    renderDetail(
      anImport({
        source_name: 'AWS billing, September 2026',
        input_method: 'connector',
        connection_id: 'b1',
        connection_name: 'AWS billing',
        rows_rejected: 1,
        partitions: [
          { provider: 'AWS', billing_account_id: '111122223333', billing_period_start: '2026-09-01', active_records: 4, replaced: false, rows_new: 4, rows_duplicate: 0, rows_conflict: 0 },
        ],
        validation: {
          rows_ready: 4,
          currencies: ['USD'],
          problems: [
            { code: 'amount_invalid', level: 'error', field: 'BilledCost', message: 'The cost is not a number.', row_count: 1, examples: [{ source_row: 3812, charge_date: '2026-09-03', value: 'abc' }] },
          ],
        },
      }),
    );
    await userEvent.click(await screen.findByRole('button', { name: 'Show rows' }));
    expect(screen.getByText('A row of September 2026')).toBeDefined();
    expect(screen.queryByText('3,812')).toBeNull();
  });

  test('the delete dialog of a metrics import says that totals do not change', async () => {
    renderDetail(anImport({ kind: 'metrics', source_name: 'metrics-sep.csv', record_count: 84000 }));
    await userEvent.click(await screen.findByRole('button', { name: 'Delete import' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete metrics-sep.csv?' });
    expect(dialog.textContent).toContain('This deletes 84,000 metric samples. Totals do not change.');
    expect(dialog.textContent).toContain('Findings update after the deletion.');
  });

  test('an import of a connection names the connection, and its delete dialog says that the next fetch skips these days', async () => {
    renderDetail(
      anImport({
        kind: 'metrics',
        source_name: 'prometheus-20261107T1000Z.metrics.csv.gz',
        input_method: 'connector',
        connection_id: 'c1',
        connection_name: 'Prometheus',
        fetch_id: 'f1',
        fetch_started_at: '2026-11-07T10:00:00Z',
        record_count: 86400,
      }),
    );
    expect((await screen.findByText(/^From the connection/)).textContent).toBe('From the connection Prometheus, fetch of Nov 7 at 10:00 AM');
    expect(screen.getByRole('link', { name: 'Prometheus' }).getAttribute('href')).toBe('/data/connections/c1');
    // The back link goes to the page of the connection, where the import came from.
    expect(screen.getByRole('link', { name: '‹ Prometheus' }).getAttribute('href')).toBe('/data/connections/c1');
    expect(screen.queryByText('Mapping profile')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Delete import' }));
    expect(screen.getByRole('dialog').textContent).toContain('The next fetch does not read these days again.');
  });

  test('a month import of a billing connection names its month and its profile, and its delete dialog names the month', async () => {
    vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: billingConnectors });
    vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aBillingConnection()] });
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    vi.spyOn(api, 'import').mockResolvedValue(
      anImport({
        source_name: 'AWS billing, September 2026',
        input_method: 'connector',
        connection_id: 'b1',
        connection_name: 'AWS billing',
        fetch_id: 'f1',
        fetch_started_at: '2026-11-14T10:00:00Z',
        mapping_profile_id: 'generic-focus',
        record_count: 1204,
        partitions: [
          {
            provider: 'AWS',
            billing_account_id: '111122223333',
            billing_period_start: '2026-09-01',
            active_records: 0,
            replaced: true,
            rows_new: 1204,
            rows_duplicate: 0,
            rows_conflict: 0,
          },
        ],
      }),
    );
    vi.spyOn(api, 'mappings').mockResolvedValue({ profiles: [{ ...GENERIC_FOCUS }] });
    renderWithApp(<ImportDetailScreen />, { path: '/data/imports/imp-1' });
    await waitFor(() => {
      expect(screen.getByText(/^From the connection/).textContent).toBe(
        'From the connection AWS billing, fetch of Nov 14 at 10:00 AM. September 2026, Generic FOCUS.',
      );
    });
    expect(screen.getByRole('heading', { level: 1, name: 'AWS billing, September 2026' })).toBeDefined();
    await userEvent.click(screen.getByRole('button', { name: 'Delete import' }));
    const dialog = screen.getByRole('dialog').textContent;
    // The deletion leaves the month with no records, so the next fetch reads it again.
    expect(dialog).toContain('The next fetch reads September 2026 again.');
    expect(dialog).not.toContain('only when');
    expect(dialog).not.toContain('these days');
  });

  test('the delete dialog of a month import that replaced records says that the next fetch reads it again only after a change', async () => {
    vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: billingConnectors });
    vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aBillingConnection()] });
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    renderDetail(
      anImport({
        source_name: 'AWS billing, September 2026',
        input_method: 'connector',
        connection_id: 'b1',
        connection_name: 'AWS billing',
        fetch_id: 'f1',
        fetch_started_at: '2026-11-14T10:00:00Z',
        record_count: 1204,
        superseded_records: 1100,
        partitions: [
          { provider: 'AWS', billing_account_id: '111122223333', billing_period_start: '2026-09-01', active_records: 1204, replaced: true, rows_new: 1204, rows_duplicate: 0, rows_conflict: 0 },
        ],
      }),
    );
    await userEvent.click(await screen.findByRole('button', { name: 'Delete import' }));
    await waitFor(() => {
      expect(screen.getByRole('dialog').textContent).toContain('The next fetch reads September 2026 again only when the export of that month changes.');
    });
  });

  test('the delete dialog of a quick-start month says when the next fetch reads the month again', async () => {
    vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: billingConnectors });
    vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aBillingConnection({ id: 'q1', name: 'AWS cost totals', connector: 'aws_cost_api' })] });
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
    renderDetail(
      anImport({
        source_name: 'AWS cost totals, November 2026',
        input_method: 'connector',
        connection_id: 'q1',
        connection_name: 'AWS cost totals',
        fetch_id: 'f1',
        fetch_started_at: '2026-11-14T10:00:00Z',
        partitions: [
          { provider: 'AWS', billing_account_id: '111122223333', billing_period_start: '2026-11-01', active_records: 0, replaced: false, rows_new: 41, rows_duplicate: 0, rows_conflict: 0 },
        ],
      }),
    );
    await userEvent.click(await screen.findByRole('button', { name: 'Delete import' }));
    await waitFor(() => {
      expect(screen.getByRole('dialog').textContent).toContain(
        'The next fetch reads November 2026 again only when it is the current month or the month before it.',
      );
    });
    expect(screen.getByRole('dialog').textContent).not.toContain('these days');
  });

  test('an allocated amount ends the sentence with its own period', async () => {
    renderDetail(
      anImport({
        kind: 'billing',
        source_name: 'opencost-20261107T1000Z.billing.csv.gz',
        record_count: 12,
        charge_period: { from: '2026-11-01', to: '2026-11-07' },
        totals: [{ currency: 'USD', cost_kind: 'allocated', amount: { amount: '5.6', currency: 'USD' } }],
      }),
    );
    await userEvent.click(await screen.findByRole('button', { name: 'Delete import' }));
    expect(screen.getByRole('dialog').textContent).toContain('Totals for November will drop by 5.60 USD alloc.Findings update');
  });

  test('an import of a file goes back to Data', async () => {
    renderDetail(anImport({}));
    expect((await screen.findByRole('link', { name: '‹ Data' })).getAttribute('href')).toBe('/data');
  });

  test('the delete dialog of an inventory import names its records', async () => {
    renderDetail(anImport({ kind: 'inventory', source_name: 'inventory-oct.csv', record_count: 1920 }));
    await userEvent.click(await screen.findByRole('button', { name: 'Delete import' }));
    expect(screen.getByRole('dialog').textContent).toContain('This deletes 1,920 inventory records. Totals do not change.');
  });

  test('a metrics import that is not committed says how many samples are ready, not a count of zero', async () => {
    renderDetail(anImport({ kind: 'metrics', state: 'validated', rows_new: 48, record_count: 0 }));
    expect(await screen.findByText('48 samples are ready to import.')).toBeDefined();
    expect(screen.queryByText(/^0 samples/)).toBeNull();
  });

  test('a change of the file type has its own line in the history', async () => {
    renderDetail(
      anImport({
        kind: 'metrics',
        state: 'received',
        events: [
          { at: '2026-10-02T10:00:00Z', to_state: 'received' },
          { at: '2026-10-02T10:01:00Z', from_state: 'mapped', to_state: 'received', note: 'Changed the file type to metrics.' },
        ],
      }),
    );
    expect(await screen.findByText(/Changed the file type to metrics\./)).toBeDefined();
    expect(screen.getAllByText(/Received the file\./)).toHaveLength(1);
  });
});

