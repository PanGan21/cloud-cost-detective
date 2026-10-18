import type { Period } from '../api/types.ts';
import { useFormat } from '../format/useFormat.ts';
import { monthToken } from '../state/periods.ts';

// The selected month stays a choice, also when the data no longer covers it.
function monthOptions(months: readonly Period[], selected: Period): readonly Period[] {
  return months.some((month) => month.from === selected.from) ? months : [selected, ...months];
}

// A choice of one month, such as "September 2026". It gives the month token, such as "2026-09".
export function MonthSelect({ id, months, value, onChange }: { id: string; months: readonly Period[]; value: Period; onChange: (token: string) => void }) {
  const format = useFormat();
  return (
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
  );
}
