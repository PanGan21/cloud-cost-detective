import type { Money } from '../api/types.ts';
import { useFormat } from '../format/useFormat.ts';
import { Msg } from '../i18n/Msg.tsx';
import { useT } from '../i18n/t.ts';
import { Amount } from './Amount.tsx';
import { cx } from './cx.ts';
import styles from './SavingsRange.module.css';

interface SavingsRangeProps {
  low: Money;
  high: Money;
  // Adds "a month, potential", so the range never reads as an actual amount (section 13.3.2).
  withLabel?: boolean;
  mono?: boolean;
}

// A potential savings range in one currency, for example "120.00–310.00 USD a month, potential".
export function SavingsRange({ low, high, withLabel = false, mono = false }: SavingsRangeProps) {
  const t = useT();
  const format = useFormat();
  const text = format.moneyRange(low, high);
  return <span className={cx(styles.range, mono && 'mono')}>{withLabel ? t('savings.potential', { range: text }) : text}</span>;
}

// Measured savings use the `down` color and the word "measured" (section 13.3.2).
export function MeasuredSavings({ value }: { value: Money }) {
  return (
    <span className="down">
      <Msg id="savings.measuredValue" values={{ amount: <Amount money={value} /> }} />
    </span>
  );
}
