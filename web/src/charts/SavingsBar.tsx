import type { Money } from '../api/types.ts';
import { chartNumber } from './chartNumber.ts';
import styles from './SavingsBar.module.css';

interface SavingsBarProps {
  low: Money;
  expected: Money;
  high: Money;
}

// The potential savings range as a hatched bar from the low to the high value, with a dot at the expected value, as
// in "95.75 ──●── 395.96" (section 13.3.2). The labels next to it give the numbers, so screen readers skip the bar.
export function SavingsBar({ low, expected, high }: SavingsBarProps) {
  const from = chartNumber(low.amount);
  const span = chartNumber(high.amount) - from;
  const at = span <= 0 ? 50 : Math.min(100, Math.max(0, ((chartNumber(expected.amount) - from) / span) * 100));
  return (
    <span className={styles.track} aria-hidden="true">
      <span className={styles.dot} style={{ left: `${String(at)}%` }} />
    </span>
  );
}
