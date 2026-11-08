import type { TestCheck } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { useT } from '../../i18n/t.ts';
import styles from './Settings.module.css';

// One line for each check of a connection test. Each line starts with "Passed", "Warning", or "Failed", so that color
// is not the only sign. A failed line shows its fix (section 13.5.10).
export function TestLines({ checks }: { checks: readonly TestCheck[] }) {
  const t = useT();
  return (
    <ul className={styles.testLines}>
      {checks.map((check, index) => (
        <li key={`${String(index)}:${check.text}`}>
          <strong>{t('connections.checkState', { state: check.state })}</strong> {check.text}
          {/* The space keeps the text and the fix apart when a screen reader reads the line. */}
          {check.fix === undefined || check.fix === '' ? null : ' '}
          {check.fix === undefined || check.fix === '' ? null : <span className={cx('small-note', styles.testFix)}>{check.fix}</span>}
        </li>
      ))}
    </ul>
  );
}
