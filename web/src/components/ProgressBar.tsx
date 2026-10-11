import styles from './ProgressBar.module.css';
import { cx } from './cx.ts';

export function ProgressBar({ percent, label, thin = false }: { percent: number; label: string; thin?: boolean }) {
  const clamped = Math.min(100, Math.max(0, percent));
  return (
    <div
      className={cx(styles.track, thin && styles.thin)}
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={clamped}
    >
      <div className={styles.fill} style={{ width: `${String(clamped)}%` }} />
    </div>
  );
}
