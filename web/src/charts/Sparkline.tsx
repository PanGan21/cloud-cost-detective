import type { TrendPoint } from '../api/types.ts';
import { chartNumber, completeBuckets, domainOf } from './chartNumber.ts';
import styles from './Sparkline.module.css';

const WIDTH = 80;
const HEIGHT = 20;
const INSET = 2;

// A small trend line in a table row. The row amounts carry the numbers, so the line is decoration.
// It leaves out a short or provisional bucket at either end, which would look like a fall in cost.
export function Sparkline({ points: all }: { points: TrendPoint[] }) {
  const complete = completeBuckets(all);
  const points = complete.length >= 2 ? complete : all;
  if (points.length < 2) return null;
  const values = points.map((point) => chartNumber(point.amount.amount));
  const domain = domainOf(values);
  const step = WIDTH / (values.length - 1);
  const path = values
    .map((value, index) => {
      const x = index * step;
      // The line keeps its stroke inside the box, also at the top and the bottom of the scale.
      const y = HEIGHT - INSET - ((value - domain.min) / (domain.max - domain.min)) * (HEIGHT - 2 * INSET);
      return `${index === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
  return (
    <svg className={styles.sparkline} viewBox={`0 0 ${String(WIDTH)} ${String(HEIGHT)}`} aria-hidden="true">
      <path d={path} />
    </svg>
  );
}
