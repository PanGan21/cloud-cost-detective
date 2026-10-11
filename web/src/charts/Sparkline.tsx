import type { TrendPoint } from '../api/types.ts';
import { chartNumber, domainOf } from './chartNumber.ts';
import styles from './Sparkline.module.css';

const WIDTH = 80;
const HEIGHT = 20;

// A small trend line in a table row. The row amounts carry the numbers, so the line is decoration.
export function Sparkline({ points }: { points: TrendPoint[] }) {
  if (points.length < 2) return null;
  const values = points.map((point) => chartNumber(point.amount.amount));
  const domain = domainOf(values);
  const step = WIDTH / (values.length - 1);
  const path = values
    .map((value, index) => {
      const x = index * step;
      const y = HEIGHT - ((value - domain.min) / (domain.max - domain.min)) * HEIGHT;
      return `${index === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
  return (
    <svg className={styles.sparkline} viewBox={`0 0 ${String(WIDTH)} ${String(HEIGHT)}`} aria-hidden="true">
      <path d={path} />
    </svg>
  );
}
