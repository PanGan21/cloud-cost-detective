import { expect, test } from 'vitest';
import { fetchMonths, monthRanges, shortPlace } from './connectionText.ts';

test('the period of a billing fetch gives its oldest and its newest month', () => {
  expect(fetchMonths('2026-07-01T00:00:00Z', '2026-11-01T00:00:00Z')).toEqual({ from: '2026-07-01', to: '2026-10-01' });
  expect(fetchMonths('2026-12-01T00:00:00Z', '2027-01-01T00:00:00Z')).toEqual({ from: '2026-12-01', to: '2026-12-01' });
});

test('a long place is cut with an ellipsis', () => {
  expect(shortPlace('s3://my-billing/billing/ccd-focus')).toBe('s3://my-billing/billing/ccd-focus');
  expect(shortPlace('s3://my-billing-exports-of-the-company/billing/ccd-focus')).toHaveLength(36);
});

test('consecutive months make one range', () => {
  expect(monthRanges(['2026-11', '2026-08', '2026-09', '2026-12', '2027-01'])).toEqual([
    { from: '2026-08-01', to: '2026-09-01' },
    { from: '2026-11-01', to: '2027-01-01' },
  ]);
  expect(monthRanges([])).toEqual([]);
});
