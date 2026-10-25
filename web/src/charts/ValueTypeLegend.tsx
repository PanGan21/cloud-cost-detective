import type { CostKind, Grain } from '../api/types.ts';
import type { MessageId } from '../i18n/messages.ts';
import { useT } from '../i18n/t.ts';
import styles from './ValueTypeLegend.module.css';
import { cx } from '../components/cx.ts';

const KIND_LABELS: Record<CostKind, MessageId> = {
  actual: 'legend.actual',
  estimated: 'legend.estimated',
  allocated: 'legend.allocated',
};

interface LegendProps {
  costKind: CostKind;
  // The grain of the chart when some buckets are partial or provisional.
  partial: Grain | undefined;
  series: { label: string; fill: string }[];
  // True when the chart marks buckets with days that have no data.
  noData?: boolean;
}

// Shown when a chart has more than one value type or more than one series (section 13.3.2).
export function ValueTypeLegend({ costKind, partial, series, noData = false }: LegendProps) {
  const t = useT();
  if (partial === undefined && series.length === 0 && costKind === 'actual' && !noData) return null;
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
      {partial === undefined ? null : (
        <li>
          <span className={cx(styles.swatch, styles.provisional)} />
          {partial === 'day' ? t('legend.provisional') : t('legend.partial', { grain: partial })}
        </li>
      )}
      {noData ? (
        <li>
          <span className={cx(styles.swatch, styles.noData)} />
          {t('legend.noData')}
        </li>
      ) : null}
    </ul>
  );
}
