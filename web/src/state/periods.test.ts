import { expect, test } from 'vitest';
import { defaultMonth, isFuturePeriod } from './periods.ts';

test('opens on the newest complete month with data', () => {
  // A past bill for August, imported in October: August is complete.
  expect(defaultMonth('2026-08-01', '2026-08-31')).toEqual({
    from: '2026-08-01',
    to: '2026-08-31',
  });
  // Data to October 8: September is the newest complete month.
  expect(defaultMonth('2026-06-13', '2026-10-08')).toEqual({
    from: '2026-09-01',
    to: '2026-09-30',
  });
});

test('opens on the month of the reference date when no month with data is complete', () => {
  expect(defaultMonth('2026-08-05', '2026-08-20')).toEqual({
    from: '2026-08-01',
    to: '2026-08-31',
  });
  expect(defaultMonth('2026-07-13', '2026-08-20')).toEqual({
    from: '2026-08-01',
    to: '2026-08-31',
  });
});

test('a period that starts after the data end date is in the future', () => {
  expect(isFuturePeriod({ from: '2099-01-01', to: '2099-01-31' }, '2026-10-10')).toBe(true);
  expect(isFuturePeriod({ from: '2026-10-01', to: '2026-10-31' }, '2026-10-10')).toBe(false);
});
