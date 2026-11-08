import { useMemo, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import type { Money, Period } from '../api/types.ts';
import { isWholeMonth, parseIsoDate } from './dates.ts';
import { compareDecimals } from './decimal.ts';
import {
  formatBytes,
  formatCount,
  formatDecimal,
  formatGib,
  formatMoneyNumber,
  formatPercentNumber,
  formatRateNumber,
  inputNumber,
  isGibMetric,
  localNumbers,
  numberSeparators,
  readNumber,
  withUnit,
  type NumberRead,
} from './number.ts';

export interface Formatters {
  // Plain text for places that cannot hold the Amount component, such as chart tooltips.
  money: (money: Money) => string;
  // The number of an amount with no currency, for a place where the currency shows next to it once, as in a range.
  moneyNumber: (money: Money) => string;
  // "120.00–310.00 USD": two amounts in one currency, with the currency once. Equal amounts show once.
  moneyRange: (low: Money, high: Money) => string;
  // A list such as "USD and EUR", in the UI language.
  list: (items: readonly string[], type?: 'conjunction' | 'disjunction' | 'unit') => string;
  // The same list for items that are not plain text, such as amounts.
  listNodes: (items: readonly ReactNode[]) => ReactNode[];
  percent: (ratio: string, signed?: boolean) => string;
  // A decimal from the API that is not money, for example a rule limit or a quantity.
  decimal: (value: string) => string;
  // A size in bytes with a decimal unit, for example "5.1 TB".
  bytes: (value: string) => string;
  // A number with one decimal, for example "233.8".
  oneDecimal: (value: string) => string;
  // A metric value with its unit, for example "38.5 %" for the unit percent, or "5.1 TB" for bytes.
  // A table column of percents uses one fixed decimal, so the digits line up. The memory metrics of Kubernetes show in GiB.
  metricValue: (value: string, unit: string, column?: boolean, metric?: string) => string;
  // A cost for each unit, such as "0.2300 USD per hour", with the same decimals in every place.
  rate: (value: string, currency: string) => string;
  count: (value: number) => string;
  // A number that the user typed in a field, read in the number format of the user, for example "12,5" in de-DE.
  readNumber: (text: string) => NumberRead;
  // A decimal from the API as the text of a field, for example "12,5" in de-DE.
  inputNumber: (value: string) => string;
  // The decimal separator of the number format, for example "," in de-DE.
  decimalSeparator: string;
  // A text that the server writes, such as a finding title, with its numbers in the number format of the user.
  serverText: (text: string) => string;
  date: (iso: string) => string;
  dateWithYear: (iso: string) => string;
  month: (iso: string) => string;
  monthYear: (iso: string) => string;
  period: (period: Period) => string;
  instant: (iso: string) => string;
  instantDate: (iso: string) => string;
  // The day of an instant in the reporting time zone, for example "Nov 8".
  instantDay: (iso: string) => string;
  // The time of an instant in the reporting time zone, for example "10:00 AM".
  time: (iso: string) => string;
  // How long ago an instant was, for example "2 hours ago". Less than one minute counts as one minute.
  ago: (iso: string, now: number) => string;
  // Metric samples and their hours and days are in UTC (section 5.1.8), so their times say "UTC".
  utcInstant: (iso: string) => string;
  utcDate: (iso: string) => string;
}

const MINUTE_MS = 60_000;
const HOUR_MINUTES = 60;
const DAY_MINUTES = 1440;

// The largest whole unit of a duration: minutes below one hour, hours below one day, else days.
function elapsed(ms: number): { value: number; unit: 'minute' | 'hour' | 'day' } {
  const minutes = Math.max(1, Math.floor(ms / MINUTE_MS));
  if (minutes < HOUR_MINUTES) return { value: minutes, unit: 'minute' };
  if (minutes < DAY_MINUTES) return { value: Math.floor(minutes / HOUR_MINUTES), unit: 'hour' };
  return { value: Math.floor(minutes / DAY_MINUTES), unit: 'day' };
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
    const relative = new Intl.RelativeTimeFormat(language, { numeric: 'always' });
    const utcInstant = new Intl.DateTimeFormat(language, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZone: 'UTC' });
    const dateWithYear = calendar({ month: 'short', day: 'numeric', year: 'numeric' });
    const monthYear = calendar({ month: 'long', year: 'numeric' });
    const money = (value: Money) =>
      intl.formatMessage({ id: 'format.money' }, { number: formatMoneyNumber(locale, value.amount, value.currency, false), currency: value.currency });
    return {
      list: (items, type = 'conjunction') => new Intl.ListFormat(language, { type }).format(items),
      listNodes: (items) =>
        new Intl.ListFormat(language, { type: 'conjunction' })
          .formatToParts(items.map((_, index) => String(index)))
          .map((part) => (part.type === 'element' ? items[Number(part.value)] : part.value)),
      money,
      moneyNumber: (value) => formatMoneyNumber(locale, value.amount, value.currency, false),
      moneyRange: (low, high) =>
        compareDecimals(low.amount, high.amount) === 0
          ? money(high)
          : intl.formatMessage(
              { id: 'format.moneyRange' },
              {
                low: formatMoneyNumber(locale, low.amount, low.currency, false),
                high: formatMoneyNumber(locale, high.amount, high.currency, false),
                currency: low.currency,
              },
            ),
      percent: (ratio, signed = false) =>
        intl.formatMessage({ id: 'format.percent' }, { number: formatPercentNumber(locale, ratio, signed) }),
      decimal: (value) => formatDecimal(locale, value, { fractionDigits: { min: 0, max: 4 }, signed: false }),
      bytes: (value) => formatBytes(locale, value),
      oneDecimal: (value) => formatDecimal(locale, value, { fractionDigits: { min: 1, max: 1 }, signed: false }),
      metricValue: (value, unit, column = false, metric) => {
        if (unit === 'bytes') return isGibMetric(metric) ? formatGib(locale, value) : formatBytes(locale, value);
        const digits = column && unit === 'percent' ? { min: 1, max: 1 } : { min: 0, max: 4 };
        const number = formatDecimal(locale, value, { fractionDigits: digits, signed: false });
        // "1 core", but "0.5 cores" and "2 cores".
        const one = unit === 'cores' && number === formatDecimal(locale, '1', { fractionDigits: digits, signed: false });
        return withUnit(number, unit === 'percent' ? '%' : one ? 'core' : unit);
      },
      rate: (value, currency) => formatRateNumber(locale, value, currency),
      count: (value) => formatCount(locale, value),
      readNumber: (text) => readNumber(locale, text),
      inputNumber: (value) => inputNumber(locale, value),
      decimalSeparator: numberSeparators(locale).decimal,
      serverText: (text) => localNumbers(locale, text),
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
      instantDay: instant({ month: 'short', day: 'numeric' }),
      time: instant({ hour: 'numeric', minute: '2-digit' }),
      ago: (iso, now) => {
        const { value, unit } = elapsed(now - new Date(iso).getTime());
        return relative.format(-value, unit);
      },
      utcInstant: (iso) => intl.formatMessage({ id: 'format.utc' }, { time: utcInstant.format(new Date(iso)) }),
      utcDate: (iso) => dateWithYear(iso.slice(0, 10)),
    };
  }, [intl]);
}
