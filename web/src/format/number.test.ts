import { expect, test } from 'vitest';
import { localNumbers } from './number.ts';

test('the numbers of a server text take the number format of the user and keep their decimals', () => {
  const title = 'Price for each unit of vm-standard-4 in prod-main rose 15.0 % from Sep 6';
  expect(localNumbers('de-DE', title)).toBe('Price for each unit of vm-standard-4 in prod-main rose 15,0 % from Sep 6');
  expect(localNumbers('en-US', title)).toBe(title);
  expect(localNumbers('de-DE', 'It grew about 1.29 USD each week for 16 weeks, from 1,234.50 USD.')).toBe(
    'It grew about 1,29 USD each week for 16 weeks, from 1.234,50 USD.',
  );
});

test('a savings formula keeps its operators and labels', () => {
  const formula = 'avoidable_expected = 175.05 × (1 − 31.0 GB × 90 ÷ 5.1 TB) = 79.54 USD\navoidable_low = 79.54 × 0.5 = 39.77 USD';
  expect(localNumbers('de-DE', formula)).toBe(
    'avoidable_expected = 175,05 × (1 − 31,0 GB × 90 ÷ 5,1 TB) = 79,54 USD\navoidable_low = 79,54 × 0,5 = 39,77 USD',
  );
  expect(localNumbers('en-US', formula)).toBe(formula);
});

test('IDs, names, dates, times, and whole numbers do not change', () => {
  const text = 'i-0abc1.5 vm-standard-4 vm-1.5 v1.2.3 10.0.0.1 p95 2026-09-01 20:00 Sep 9, 2026 720 hours';
  expect(localNumbers('de-DE', text)).toBe(text);
  expect(localNumbers('en-US', text)).toBe(text);
});

test('a number with more decimals than the browser can format stays as the server wrote it', () => {
  const text = 'ratio 0.123456789012345678901';
  expect(localNumbers('de-DE', text)).toBe(text);
});
