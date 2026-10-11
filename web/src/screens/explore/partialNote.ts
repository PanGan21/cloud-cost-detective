import type { PeriodStatus } from '../../api/types.ts';
import { dayCount } from '../../format/dates.ts';
import type { Translate } from '../../i18n/t.ts';

// Days after the data end date are still to come, so they are not missing (section 5.3.4 rule 8).
export function partialNote(status: PeriodStatus | undefined, label: string, dataEndDate: string, t: Translate): string | undefined {
  if (status?.partial !== true) return undefined;
  const { from, to } = status.period;
  const elapsed = dataEndDate < from ? 0 : dayCount({ from, to: dataEndDate < to ? dataEndDate : to });
  const missing = Math.max(0, elapsed - status.days_with_data);
  const sentences: string[] = [];
  if (elapsed < status.day_count) sentences.push(t('explore.partial.soFar', { period: label, elapsed, total: status.day_count }));
  if (missing > 0) sentences.push(t('explore.partial.noData', { period: label, count: missing }));
  if (status.provisional_days > 0) {
    sentences.push(
      sentences.length === 0
        ? t('explore.partial.provisionalIn', { period: label, count: status.provisional_days })
        : t('explore.partial.provisional', { count: status.provisional_days }),
    );
  }
  return sentences.length === 0 ? undefined : sentences.join(' ');
}
