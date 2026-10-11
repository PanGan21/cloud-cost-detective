import type { AccountCoverage, Period } from '../api/types.ts';
import { dayCount } from '../format/dates.ts';
import styles from './CoverageBar.module.css';

function dayIndex(range: Period, day: string): number {
  return dayCount({ from: range.from, to: day }) - 1;
}

// The days with data of one account inside the date range of the workspace. Gaps show as unfilled days.
export function CoverageBar({ range, account }: { range: Period; account: AccountCoverage }) {
  const days = dayCount(range);
  const start = dayIndex(range, account.first_date);
  const end = dayIndex(range, account.last_date);
  return (
    <svg className={styles.bar} viewBox={`0 0 ${String(days)} 1`} preserveAspectRatio="none" aria-hidden="true">
      <rect x="0" y="0" width={days} height="1" className={styles.track} />
      <rect x={start} y="0" width={end - start + 1} height="1" className={styles.filled} />
      {account.missing_days.map((day) => (
        <rect key={day} x={dayIndex(range, day)} y="0" width="1" height="1" className={styles.gap} />
      ))}
    </svg>
  );
}
