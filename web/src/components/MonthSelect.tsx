import type { Period } from '../api/types.ts';
import { useFormat } from '../format/useFormat.ts';
import { monthOf, shiftMonths } from '../format/dates.ts';
import { monthToken } from '../state/periods.ts';
import styles from './MonthSelect.module.css';
import { cx } from './cx.ts';

// The selected month stays a choice, also when the data no longer covers it.
function monthOptions(months: readonly Period[], selected: Period): readonly Period[] {
  return months.some((month) => month.from === selected.from) ? months : [selected, ...months];
}

// A choice of one month, such as "September 2026". It gives the month token, such as "2026-09".
export function MonthSelect({ id, months, value, onChange }: { id: string; months: readonly Period[]; value: Period; onChange: (token: string) => void }) {
  const format = useFormat();
  const year = Array.from({ length: 12 }, (_, index) => shiftMonths(monthOf(`${value.from.slice(0, 4)}-01-01`), index));
  return (
    <span className={styles.frame}>
      <select
        id={id}
        className="select"
        value={monthToken(value)}
        onChange={(event) => {
          onChange(event.target.value);
        }}
      >
        {monthOptions(months, value).map((month) => (
          <option key={month.from} value={monthToken(month)}>
            {format.monthYear(month.from)}
          </option>
        ))}
      </select>
      <span className={cx('select', styles.sizer)} aria-hidden="true">
        {year.map((month) => (
          <span key={month.from}>{format.monthYear(month.from)}</span>
        ))}
      </span>
    </span>
  );
}
