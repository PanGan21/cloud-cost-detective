import { AppLink } from '../components/AppLink.tsx';
import { decimalSign } from '../format/decimal.ts';
import { useFormat } from '../format/useFormat.ts';
import { chartNumber, seriesFills } from './chartNumber.ts';
import styles from './ShareBar.module.css';

interface ShareSegment {
  id: string;
  label: string;
  share: string | undefined;
  href: string | undefined;
}

// One bar of the parts of a total, with a link to Explore for each part.
export function ShareBar({ title, segments }: { title: string; segments: ShareSegment[] }) {
  const format = useFormat();
  const visible = segments.filter((segment) => segment.share !== undefined && decimalSign(segment.share) > 0);
  const fills = seriesFills(visible.map((segment) => segment.id));
  return (
    <div className={styles.row}>
      <span className={styles.title}>{title}</span>
      <div className={styles.bar} aria-hidden="true">
        {visible.map((segment, index) => {
          const style = { width: `${String(chartNumber(segment.share ?? '0') * 100)}%`, background: fills[index] };
          // Keyboard and screen reader users take the same link in the legend, so the segment is out of the tab order.
          return segment.href === undefined ? (
            <span key={segment.id} className={styles.segment} style={style} />
          ) : (
            <AppLink key={segment.id} href={segment.href} className={styles.segment} style={style} tabIndex={-1} title={segment.label} />
          );
        })}
      </div>
      <ul className={styles.items}>
        {segments.map((segment) => {
          const index = visible.indexOf(segment);
          const text = segment.share === undefined ? segment.label : `${segment.label} ${format.percent(segment.share)}`;
          return (
            <li key={segment.id}>
              {index === -1 ? null : <span className={styles.swatch} style={{ background: fills[index] }} />}
              {segment.href === undefined ? text : (
                <AppLink href={segment.href} className="quiet-link">
                  {text}
                </AppLink>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}
