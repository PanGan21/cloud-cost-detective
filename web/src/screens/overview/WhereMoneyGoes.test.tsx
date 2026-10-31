import { cleanup, screen } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { BreakdownGroup, BreakdownRequest, Coverage } from '../../api/types.ts';
import { renderWithApp } from '../../test/render.tsx';
import type { OverviewState } from './model.ts';
import { WhereMoneyGoes } from './WhereMoneyGoes.tsx';

type BreakdownRow = BreakdownGroup['rows'][number];

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const COVERAGE: Coverage = {
  empty: false,
  first_date: '2026-06-03',
  data_end_date: '2026-10-10',
  reference_date: '2026-10-08',
  settle_window_days: 2,
  provisional_days: 0,
  missing_days: [],
  accounts: [],
  // Over the whole workspace most cost has the tag. The note must use the period instead.
  currencies: [{ currency: 'USD', resource_id_share: '0.88', tag_shares: [{ key: 'env', share: '0.9' }] }],
  time_zones: ['UTC'],
  tag_keys: ['env'],
  rollup_tag_keys: ['env'],
  purchases_not_spread: false,
  effective_cost_missing: false,
  metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
};

const STATE: OverviewState = {
  coverage: COVERAGE,
  period: { from: '2026-09-01', to: '2026-09-30' },
  comparison: { from: '2026-08-01', to: '2026-08-31' },
  measure: 'effective',
  currency: 'USD',
  names: { current: 'September', previous: 'August' },
};

function row(kind: BreakdownRow['key']['kind'], value: string | undefined, share: string): BreakdownRow {
  return { key: value === undefined ? { kind } : { kind, value }, amount: { amount: '1', currency: 'USD' }, share };
}

function mockBreakdown(tagRows: BreakdownRow[]) {
  return vi.spyOn(api, 'breakdown').mockImplementation((request: BreakdownRequest) => {
    const rows = request.dimension.startsWith('tag:') ? tagRows : [row('value', 'Compute', '0.6'), row('other', undefined, '0.4')];
    return Promise.resolve({
      dimension: request.dimension,
      groups: [{ currency: 'USD', cost_kind: 'actual', rows, total: { amount: '100', currency: 'USD' } }],
      measure: 'effective',
      period: { period: STATE.period, day_count: 30, days_with_data: 30, provisional_days: 0, partial: false },
      query_ref: { function: 'breakdown', params: {} },
      reads_records: false,
    });
  });
}

describe('WhereMoneyGoes', () => {
  test('takes the tag note from the tag breakdown of the period', async () => {
    mockBreakdown([row('value', 'prod', '0.025'), row('missing', undefined, '0.975')]);
    renderWithApp(<WhereMoneyGoes state={STATE} />);
    expect(await screen.findByText('Only 2.5 % of costs have tags. Tag views may be incomplete.')).toBeDefined();
  });

  test('shows no tag note when most cost of the period has tags', async () => {
    mockBreakdown([row('value', 'prod', '0.7'), row('missing', undefined, '0.3')]);
    renderWithApp(<WhereMoneyGoes state={STATE} />);
    expect(await screen.findByText(/prod/)).toBeDefined();
    expect(screen.queryByText(/have tags/)).toBeNull();
  });

  test('each bar segment opens the same Explore view as its legend item, and "Other" opens Explore without the shown values', async () => {
    mockBreakdown([row('value', 'prod', '0.7'), row('missing', undefined, '0.3')]);
    const { container } = renderWithApp(<WhereMoneyGoes state={STATE} />);
    const compute = (await screen.findAllByRole('link', { name: /^Compute/ }))[0];
    const segments = Array.from(container.querySelectorAll<HTMLAnchorElement>('a[tabindex="-1"]'));
    expect(segments.map((segment) => segment.getAttribute('href'))).toContain(compute?.getAttribute('href'));
    const other = (await screen.findAllByRole('link', { name: /^Other/ }))[0];
    const href = decodeURIComponent(other?.getAttribute('href') ?? '');
    expect(href).toContain('by=service');
    expect(href).toContain('filter=service!=Compute');
    expect(href).not.toContain('filter=service!&');
  });
});
