import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import type { Money } from '../api/types.ts';
import { decodeRecordsTarget, type RecordsTarget } from '../state/records.ts';
import { firstValue, parseSearch } from '../state/url.ts';
import { renderWithApp } from '../test/render.tsx';
import { Amount, type AmountProps } from './Amount.tsx';

afterEach(cleanup);

async function shown(props: AmountProps, locale = 'en-US'): Promise<string> {
  renderWithApp(
    <p data-testid="amount">
      <Amount {...props} />
    </p>,
    { locale },
  );
  return (await screen.findByTestId('amount')).textContent;
}

function money(amount: string, currency: string): Money {
  return { amount, currency };
}

describe('Amount', () => {
  test.each([
    ['USD', '4812.4000000000', '4,812.40 USD'],
    ['USD', '0.0050000000', '0.00 USD'],
    ['USD', '0.0150000000', '0.02 USD'],
    ['JPY', '1234.5000000000', '1,234 JPY'],
    ['JPY', '1235.5000000000', '1,236 JPY'],
    ['BHD', '12.3456000000', '12.346 BHD'],
    ['BHD', '7', '7.000 BHD'],
    ['IQD', '12.3456000000', '12.346 IQD'],
    ['IQD', '5', '5.000 IQD'],
    ['RSD', '12.5000000000', '12.50 RSD'],
    ['CLF', '1.23456', '1.2346 CLF'],
  ])('shows %s with the minor units of ISO 4217 and round-half-even: %s', async (currency, amount, expected) => {
    expect(await shown({ money: money(amount, currency) })).toBe(expected);
  });

  test('formats the decimal string exactly, with no floating-point step', async () => {
    // A JavaScript number has about 16 significant digits. This amount has 23.
    expect(await shown({ money: money('12345678901234567890.125', 'USD') })).toBe('12,345,678,901,234,567,890.12 USD');
  });

  test('never adds anything to the amount it gets', async () => {
    expect(await shown({ money: money('0.1000000000', 'USD') })).toBe('0.10 USD');
    cleanup();
    expect(await shown({ money: money('0.2000000000', 'USD') })).toBe('0.20 USD');
  });

  test('shows the true minus sign and never a negative zero', async () => {
    expect(await shown({ money: money('-68.2000000000', 'USD') })).toBe('−68.20 USD');
    cleanup();
    expect(await shown({ money: money('-0.0010000000', 'USD') })).toBe('0.00 USD');
  });

  test('shows a sign on changes, and only the size in sentences', async () => {
    expect(await shown({ money: money('612.4', 'USD'), signed: true })).toBe('+612.40 USD');
    cleanup();
    expect(await shown({ money: money('-612.4', 'USD'), signed: true })).toBe('−612.40 USD');
    cleanup();
    expect(await shown({ money: money('-1036.1', 'USD'), magnitude: true })).toBe('1,036.10 USD');
  });

  test('marks estimated, allocated, and provisional amounts', async () => {
    expect(await shown({ money: money('310', 'USD'), kind: 'estimated' })).toBe('≈ 310.00 USD est.');
    cleanup();
    expect(await shown({ money: money('1200', 'USD'), kind: 'allocated' })).toBe('1,200.00 USD alloc.');
    cleanup();
    expect(await shown({ money: money('96.1', 'USD'), provisional: true })).toBe('96.10 USD provisional');
  });

  test('uses the number format of the locale and always the currency code', async () => {
    expect(await shown({ money: money('-1234.5', 'EUR') }, 'de-DE')).toBe('−1.234,50 EUR');
  });

  test('links to the records drawer with the records behind the amount', async () => {
    const amount = money('612.4', 'USD');
    const target: RecordsTarget = {
      amount,
      costKind: 'actual',
      context: ['Object Storage'],
      scope: { filters: [{ dimension: 'service', values: ['Object Storage'] }] },
      periods: [{ from: '2026-09-01', to: '2026-09-30' }],
      measure: 'effective',
      tagValues: 'as_charged',
      ref: null,
    };
    const { router } = renderWithApp(<Amount money={amount} records={target} />);
    await userEvent.click(await screen.findByRole('link', { name: '612.40 USD' }));
    const encoded = firstValue(parseSearch(router.state.location.searchStr), 'records');
    expect(encoded === undefined ? undefined : decodeRecordsTarget(encoded)).toEqual(target);
  });
});
