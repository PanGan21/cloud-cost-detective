import { expect, test } from 'vitest';
import type { Coverage, FindingSummary, Period } from '../../api/types.ts';
import { newCostSummary } from '../../test/findings.ts';
import { accountGaps, bridgePeriods, explainingFinding, isCompletePeriod, minusAll, type OverviewState } from './model.ts';

const september = { from: '2026-09-01', to: '2026-09-30' };
const vectorDb = { dimension: 'service', values: ['Vector DB'], missing: false };
const withFilters = (filters: NonNullable<FindingSummary['scope']['filters']>): FindingSummary => ({ ...newCostSummary, scope: { ...newCostSummary.scope, filters } });

test('a service finding explains its service even though its scope also names the provider and billing account', () => {
  expect(explainingFinding([newCostSummary], vectorDb, [september])).toBe(newCostSummary);
});

test('a finding on another service does not explain the contributor', () => {
  expect(explainingFinding([newCostSummary], { ...vectorDb, values: ['Compute'] }, [september])).toBeUndefined();
});

test('a finding on a resource of the service does not explain the service', () => {
  const resource = withFilters([...(newCostSummary.scope.filters ?? []), { dimension: 'resource', values: ['vec-1'] }]);
  expect(explainingFinding([resource], vectorDb, [september])).toBeUndefined();
});

test('a finding with a filter on another dimension does not explain the service', () => {
  const region = withFilters([{ dimension: 'region', values: ['eu-west-1'] }, { dimension: 'service', values: ['Vector DB'] }]);
  expect(explainingFinding([region], vectorDb, [september])).toBeUndefined();
});

test('a finding with no filter on the service does not explain it', () => {
  const account = withFilters([{ dimension: 'provider', values: ['aws'] }, { dimension: 'billing_account', values: ['prod-main'] }]);
  expect(explainingFinding([account], vectorDb, [september])).toBeUndefined();
});

test('a finding whose event is outside the period does not explain the contributor', () => {
  expect(explainingFinding([newCostSummary], vectorDb, [{ from: '2026-10-01', to: '2026-10-31' }])).toBeUndefined();
});

test('a finding whose event is in the earlier period explains the contributor', () => {
  expect(explainingFinding([newCostSummary], vectorDb, [{ from: '2026-10-01', to: '2026-10-31' }, september])).toBe(newCostSummary);
});

const COVERAGE: Coverage = {
  empty: false,
  first_date: '2026-06-13',
  data_end_date: '2026-10-10',
  reference_date: '2026-10-08',
  settle_window_days: 2,
  provisional_days: 2,
  missing_days: [],
  accounts: [
    { provider: 'aws', billing_account_id: 'prod-main', first_date: '2026-06-13', last_date: '2026-10-10', missing_days: [], totals_months: [], currencies: ['USD'] },
    { provider: 'aws', billing_account_id: 'kunde-österreich', first_date: '2026-09-01', last_date: '2026-10-10', missing_days: [], totals_months: [], currencies: ['EUR'] },
  ],
  currencies: [],
  time_zones: [],
  tag_keys: [],
  rollup_tag_keys: [],
  purchases_not_spread: false,
  effective_cost_missing: false,
  metrics: { linked_resources: 0, metrics: { linked: 0, unlinked: 0 }, inventory: { linked: 0, unlinked: 0 } },
};

function overview(period: Period, comparison: Period): OverviewState {
  return { coverage: COVERAGE, period, comparison, measure: 'effective', currency: 'USD', names: { current: '', previous: '' } };
}

test('the bridge of a month that is not over compares its settled days with the same days of the earlier month', () => {
  expect(bridgePeriods(overview({ from: '2026-10-01', to: '2026-10-31' }, september))).toEqual({
    a: { from: '2026-09-01', to: '2026-09-08' },
    b: { from: '2026-10-01', to: '2026-10-08' },
    sameDays: true,
  });
  expect(bridgePeriods(overview(september, { from: '2026-08-01', to: '2026-08-31' })).sameDays).toBe(false);
});

test('an account with no data in a period is a gap of its currency only', () => {
  const august = { from: '2026-08-01', to: '2026-08-31' };
  expect(accountGaps(COVERAGE, 'EUR', august)).toEqual([{ account: 'kunde-österreich', days: 0, total: 31 }]);
  expect(accountGaps(COVERAGE, 'EUR', september)).toEqual([]);
  expect(accountGaps(COVERAGE, 'USD', august)).toEqual([]);
});

test('a complete period has data on all days and no provisional day', () => {
  expect(isCompletePeriod(COVERAGE, september)).toBe(true);
  expect(isCompletePeriod(COVERAGE, { from: '2026-10-01', to: '2026-10-31' })).toBe(false);
  expect(isCompletePeriod(COVERAGE, { from: '2026-06-01', to: '2026-06-30' })).toBe(false);
});

test('the rest of a bridge is its total minus its rows, exactly', () => {
  expect(minusAll('100.10', ['40.05', '-10', '0.05'])).toBe('70.00');
});
