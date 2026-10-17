import { expect, test } from 'vitest';
import type { QueryRef } from '../../api/types.ts';
import { chartMark } from './evidence.ts';

const records = (from: string, to: string): QueryRef => ({ function: 'records', params: { period: { from, to } } });
const chart = { from: '2026-06-19', to: '2026-10-08' };
const lastWeek = { from: '2026-10-02', to: '2026-10-08' };

test('the counted weeks of a growth give the mark, not only the last week', () => {
  const evidence = [
    { id: 'E1', query_ref: records('2026-10-02', '2026-10-08') },
    { id: 'E3', query_ref: records('2026-08-28', '2026-10-08') },
  ];
  expect(chartMark(evidence, lastWeek, chart)).toEqual({ period: { from: '2026-08-28', to: '2026-10-08' }, label: 'E3' });
});

test('an item that covers the whole chart marks nothing', () => {
  const evidence = [{ id: 'E2', query_ref: records(chart.from, chart.to) }];
  expect(chartMark(evidence, lastWeek, chart)).toEqual({ period: lastWeek, label: 'E' });
});

test('a baseline period that does not contain the finding marks nothing', () => {
  const evidence = [{ id: 'E2', query_ref: records('2026-07-01', '2026-08-19') }];
  const spike = { from: '2026-08-26', to: '2026-08-26' };
  expect(chartMark(evidence, spike, { from: '2026-07-01', to: '2026-09-09' })).toEqual({ period: spike, label: 'E' });
});
