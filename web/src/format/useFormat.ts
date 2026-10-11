import { useMemo } from 'react';
import { useIntl } from 'react-intl';
import type { Money, Period } from '../api/types.ts';
import { isWholeMonth, parseIsoDate } from './dates.ts';
import { formatCount, formatMoneyNumber, formatPercentNumber } from './number.ts';

export interface Formatters {
  // Plain text for places that cannot hold the Amount component, such as chart tooltips.
  money: (money: Money) => string;
  percent: (ratio: string, signed?: boolean) => string;
  count: (value: number) => string;
  date: (iso: string) => string;
  dateWithYear: (iso: string) => string;
  month: (iso: string) => string;
  monthYear: (iso: string) => string;
  period: (period: Period) => string;
  instant: (iso: string) => string;
  instantDate: (iso: string) => string;
}

// Calendar dates have no time zone. Instants show in the reporting time zone of the IntlProvider.
export function useFormat(): Formatters {
  const intl = useIntl();
  return useMemo(() => {
    const locale = intl.locale;
    const calendar = (options: Intl.DateTimeFormatOptions) => {
      const format = new Intl.DateTimeFormat(locale, { ...options, timeZone: 'UTC' });
      return (iso: string) => format.format(parseIsoDate(iso));
    };
    const date = calendar({ month: 'short', day: 'numeric' });
    const dateWithYear = calendar({ month: 'short', day: 'numeric', year: 'numeric' });
    const monthYear = calendar({ month: 'long', year: 'numeric' });
    return {
      money: (money) =>
        intl.formatMessage({ id: 'format.money' }, { number: formatMoneyNumber(locale, money.amount, money.currency, false), currency: money.currency }),
      percent: (ratio, signed = false) =>
        intl.formatMessage({ id: 'format.percent' }, { number: formatPercentNumber(locale, ratio, signed) }),
      count: (value) => formatCount(locale, value),
      date,
      dateWithYear,
      month: calendar({ month: 'long' }),
      monthYear,
      period: (period) =>
        isWholeMonth(period)
          ? monthYear(period.from)
          : intl.formatMessage({ id: 'format.range' }, { from: date(period.from), to: dateWithYear(period.to) }),
      instant: (iso) => intl.formatDate(iso, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }),
      instantDate: (iso) => intl.formatDate(iso, { month: 'short', day: 'numeric', year: 'numeric' }),
    };
  }, [intl]);
}
