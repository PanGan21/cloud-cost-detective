import type { CostKind } from '../api/types.ts';
import type { MessageId } from '../i18n/messages.ts';
import { useT } from '../i18n/t.ts';
import styles from './ValueTypeLegend.module.css';
import { cx } from '../components/cx.ts';

const KIND_LABELS: Record<CostKind, MessageId> = {
  actual: 'legend.actual',
  estimated: 'legend.estimated',
  allocated: 'legend.allocated',
};

// Shown when a chart has more than one value type or more than one series (section 13.3.2).
export function ValueTypeLegend({ costKind, provisional, series }: { costKind: CostKind; provisional: boolean; series: { label: string; fill: string }[] }) {
  const t = useT();
  if (!provisional && series.length === 0 && costKind === 'actual') return null;
  return (
    <ul className={styles.legend} aria-label={t('legend.label')}>
      {series.map((item) => (
        <li key={item.label}>
          <span className={styles.swatch} style={{ background: item.fill }} />
          {item.label}
        </li>
      ))}
      {series.length === 0 || costKind !== 'actual' ? (
        <li>
          <span className={cx(styles.swatch, series.length === 0 && costKind === 'actual' ? styles.quiet : styles[costKind])} />
          {t(KIND_LABELS[costKind])}
        </li>
      ) : null}
      {provisional ? (
        <li>
          <span className={cx(styles.swatch, styles.provisional)} />
          {t('legend.provisional')}
        </li>
      ) : null}
    </ul>
  );
}
