import { expect, test } from 'vitest';
import type { FindingSummary } from '../../api/types.ts';
import { newCostSummary } from '../../test/findings.ts';
import { explainingFinding } from './model.ts';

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
