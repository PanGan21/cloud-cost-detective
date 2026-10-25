import { useMemo, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import type { Money, Period } from '../api/types.ts';
import { isWholeMonth, parseIsoDate } from './dates.ts';
import { formatCount, formatDecimal, formatMoneyNumber, formatPercentNumber, formatRateNumber } from './number.ts';

export interface Formatters {
  // Plain text for places that cannot hold the Amount component, such as chart tooltips.
  money: (money: Money) => string;
  // A list such as "USD and EUR", in the UI language.
  list: (items: readonly string[], type?: 'conjunction' | 'disjunction' | 'unit') => string;
  // The same list for items that are not plain text, such as amounts.
  listNodes: (items: readonly ReactNode[]) => ReactNode[];
  percent: (ratio: string, signed?: boolean) => string;
  // A decimal from the API that is not money, for example a rule limit or a quantity.
  decimal: (value: string) => string;
  // A cost for each unit, such as "0.2300 USD per hour", with the same decimals in every place.
  rate: (value: string, currency: string) => string;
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
// Numbers use the number format setting (the IntlProvider locale). Dates use the UI language (its default locale).
export function useFormat(): Formatters {
  const intl = useIntl();
  return useMemo(() => {
    const locale = intl.locale;
    const language = intl.defaultLocale;
    const calendar = (options: Intl.DateTimeFormatOptions) => {
      const format = new Intl.DateTimeFormat(language, { ...options, timeZone: 'UTC' });
      return (iso: string) => format.format(parseIsoDate(iso));
    };
    const instant = (options: Intl.DateTimeFormatOptions) => {
      const format = new Intl.DateTimeFormat(language, { ...options, ...(intl.timeZone === undefined ? {} : { timeZone: intl.timeZone }) });
      return (iso: string) => format.format(new Date(iso));
    };
    const date = calendar({ month: 'short', day: 'numeric' });
    const dateWithYear = calendar({ month: 'short', day: 'numeric', year: 'numeric' });
    const monthYear = calendar({ month: 'long', year: 'numeric' });
    return {
      list: (items, type = 'conjunction') => new Intl.ListFormat(language, { type }).format(items),
      listNodes: (items) =>
        new Intl.ListFormat(language, { type: 'conjunction' })
          .formatToParts(items.map((_, index) => String(index)))
          .map((part) => (part.type === 'element' ? items[Number(part.value)] : part.value)),
      money: (money) =>
        intl.formatMessage({ id: 'format.money' }, { number: formatMoneyNumber(locale, money.amount, money.currency, false), currency: money.currency }),
      percent: (ratio, signed = false) =>
        intl.formatMessage({ id: 'format.percent' }, { number: formatPercentNumber(locale, ratio, signed) }),
      decimal: (value) => formatDecimal(locale, value, { fractionDigits: { min: 0, max: 4 }, signed: false }),
      rate: (value, currency) => formatRateNumber(locale, value, currency),
      count: (value) => formatCount(locale, value),
      date,
      dateWithYear,
      month: calendar({ month: 'long' }),
      monthYear,
      period: (period) => {
        if (period.from === period.to) return dateWithYear(period.from);
        if (isWholeMonth(period)) return monthYear(period.from);
        const from = period.from.slice(0, 4) === period.to.slice(0, 4) ? date(period.from) : dateWithYear(period.from);
        return intl.formatMessage({ id: 'format.range' }, { from, to: dateWithYear(period.to) });
      },
      instant: instant({ month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }),
      instantDate: instant({ month: 'short', day: 'numeric', year: 'numeric' }),
    };
  }, [intl]);
}
