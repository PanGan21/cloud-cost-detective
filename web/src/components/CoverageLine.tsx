import { useCoverage } from '../api/queries.ts';
import { useFormat } from '../format/useFormat.ts';
import { useT } from '../i18n/t.ts';
import { AppLink } from './AppLink.tsx';
import styles from './TopBar.module.css';
import { cx } from './cx.ts';

// Always tells which dates the numbers cover. A click opens Data.
export function CoverageLine() {
  const t = useT();
  const format = useFormat();
  const coverage = useCoverage();
  const data = coverage.data;
  if (data === undefined || data.empty || data.first_date === undefined || data.data_end_date === undefined) return null;

  const gaps = data.missing_days.length;
  const main =
    gaps > 0
      ? t('coverage.missing', { count: gaps })
      : t('coverage.range', {
          from: format.date(data.first_date),
          to: format.date(data.data_end_date),
          accounts: data.accounts.length,
        });
  const provisional = data.provisional_days > 0 ? t('coverage.provisional', { count: data.provisional_days }) : '';
  return (
    <AppLink href="/data" className={cx(styles.coverage, gaps > 0 && 'up')}>
      <span className={cx(styles.dot, gaps > 0 && styles.dotWarning)} aria-hidden="true" />
      <span>
        {main}
        {provisional}
      </span>
    </AppLink>
  );
}
