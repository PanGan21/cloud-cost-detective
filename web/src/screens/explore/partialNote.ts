import type { Coverage, Period } from '../../api/types.ts';
import { addDays, dayCount } from '../../format/dates.ts';
import type { Translate } from '../../i18n/t.ts';

export interface DataDays {
  // Days of the period up to the data end date. Later days are still to come, so they are not missing.
  elapsed: number;
  // Days of the period that have data in the workspace.
  withData: number;
  total: number;
}

// The days with data come from the workspace coverage, not from the scope, so a filter that matches nothing
// does not look like missing data.
export function dataDays(period: Period, coverage: Coverage): DataDays {
  const total = dayCount(period);
  const first = coverage.first_date;
  const end = coverage.data_end_date;
  if (first === undefined || end === undefined || end < period.from) return { elapsed: 0, withData: 0, total };
  const to = end < period.to ? end : period.to;
  const elapsed = dayCount({ from: period.from, to });
  const from = first > period.from ? first : period.from;
  if (from > to) return { elapsed, withData: 0, total };
  const missing = coverage.missing_days.filter((day) => day >= from && day <= to).length;
  return { elapsed, withData: dayCount({ from, to }) - missing, total };
}

// Changes are comparable when both periods have data on the same share of their days.
export function comparable(a: DataDays, b: DataDays): boolean {
  return a.withData * b.total === b.withData * a.total;
}

// Days of the period inside the settle window. Their costs can still change.
function provisionalDays(period: Period, coverage: Coverage): number {
  const reference = coverage.reference_date;
  const end = coverage.data_end_date;
  if (reference === undefined || end === undefined) return 0;
  const from = reference >= period.from ? addDays(reference, 1) : period.from;
  const to = end < period.to ? end : period.to;
  return from > to ? 0 : dayCount({ from, to });
}

// The note comes from the period and the coverage only, so it changes with the question, before the answer loads.
export function partialNote(period: Period, label: string, coverage: Coverage, t: Translate): string | undefined {
  const days = dataDays(period, coverage);
  const provisional = provisionalDays(period, coverage);
  const missing = Math.max(0, days.elapsed - days.withData);
  const sentences: string[] = [];
  if (days.elapsed < days.total) sentences.push(t('explore.partial.soFar', { period: label, elapsed: days.elapsed, total: days.total }));
  if (missing > 0) sentences.push(t('explore.partial.noData', { period: label, count: missing }));
  if (provisional > 0) {
    sentences.push(
      sentences.length === 0
        ? t('explore.partial.provisionalIn', { period: label, count: provisional })
        : t('explore.partial.provisional', { count: provisional }),
    );
  }
  return sentences.length === 0 ? undefined : sentences.join(' ');
}
