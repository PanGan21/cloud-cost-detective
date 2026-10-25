import { useConnectionProblem, useCoverage } from '../api/queries.ts';
import { useFormat } from '../format/useFormat.ts';
import { useT } from '../i18n/t.ts';
import { AppLink } from './AppLink.tsx';
import styles from './TopBar.module.css';
import { cx } from './cx.ts';

// Always tells which dates the numbers cover. A click opens Data, or the import flow when there is no data.
export function CoverageLine() {
  const t = useT();
  const format = useFormat();
  const coverage = useCoverage();
  // While the server does not answer, the line can be out of date, so it looks neutral.
  const stale = useConnectionProblem() === 'network';
  const data = coverage.data;
  if (data === undefined) return null;
  if (data.empty || data.first_date === undefined || data.data_end_date === undefined) {
    return (
      <AppLink href="/import" className={styles.coverage}>
        <span className={cx(styles.dot, styles.dotEmpty)} aria-hidden="true" />
        <span className={styles.coverageText}>{t('coverage.empty')}</span>
      </AppLink>
    );
  }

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
  // The short text keeps the provisional days, because they change how much the user can trust the numbers.
  const short =
    (gaps > 0 ? main : t('coverage.short', { to: format.date(data.data_end_date) })) +
    (data.provisional_days > 0 ? t('coverage.shortProvisional', { count: data.provisional_days }) : '');
  return (
    // On medium widths the line shows a short text. The title keeps the full text.
    <AppLink href="/data" className={cx(styles.coverage, gaps > 0 && !stale && 'up', stale && styles.coverageStale)} title={main + provisional}>
      <span className={cx(styles.dot, gaps > 0 && styles.dotWarning, stale && styles.dotEmpty)} aria-hidden="true" />
      <span className={styles.coverageText}>
        <span className={styles.coverageFull}>
          {main}
          {provisional}
        </span>
        <span className={styles.coverageShort}>{short}</span>
      </span>
    </AppLink>
  );
}
