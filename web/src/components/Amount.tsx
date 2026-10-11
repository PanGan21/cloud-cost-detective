import type { MouseEvent } from 'react';
import { useIntl } from 'react-intl';
import type { CostKind, Money } from '../api/types.ts';
import { absDecimal, decimalSign } from '../format/decimal.ts';
import { formatMoneyNumber } from '../format/number.ts';
import { useT } from '../i18n/t.ts';
import { encodeRecordsTarget, type RecordsTarget } from '../state/records.ts';
import { useOverlayParam } from '../state/url.ts';
import styles from './Amount.module.css';
import { cx } from './cx.ts';

export interface AmountProps {
  money: Money;
  kind?: CostKind;
  provisional?: boolean;
  // Shows "+" or "−". Without it, only negative amounts have a sign.
  signed?: boolean;
  // Shows the size of a change with no sign, for sentences such as "100.00 USD more".
  magnitude?: boolean;
  // Colors a change with the up or down token. The sign always says the same.
  tone?: boolean;
  mono?: boolean;
  records?: RecordsTarget | undefined;
}

// The only component that shows money. It formats the decimal string from the API and never calculates.
export function Amount({ money, kind = 'actual', provisional = false, signed = false, magnitude = false, tone = false, mono = false, records }: AmountProps) {
  const intl = useIntl();
  const t = useT();
  const overlay = useOverlayParam('records');
  const shown = magnitude ? { amount: absDecimal(money.amount), currency: money.currency } : money;
  const number = formatMoneyNumber(intl.locale, shown.amount, shown.currency, signed && !magnitude);
  let text = t('format.money', { number, currency: shown.currency });
  if (kind === 'estimated') text = t('amount.estimated', { amount: text });
  if (kind === 'allocated') text = t('amount.allocated', { amount: text });
  if (provisional) text = t('amount.provisional', { amount: text });

  const sign = decimalSign(money.amount);
  const classes = [styles.amount];
  if (mono) classes.push('mono');
  if (tone && sign > 0) classes.push('up');
  if (tone && sign < 0) classes.push('down');
  const className = classes.join(' ');

  if (records === undefined) return <span className={className}>{text}</span>;

  const encoded = encodeRecordsTarget(records);
  const open = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    overlay.open(encoded);
  };
  return (
    <a className={cx(className, styles.link)} href={overlay.hrefFor(encoded)} onClick={open} title={t('amount.showRecords')}>
      {text}
    </a>
  );
}
