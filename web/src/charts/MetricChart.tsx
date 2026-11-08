import { useId, useState } from 'react';
import type { MetricDailyPoint } from '../api/types.ts';
import { TableFrame } from '../components/TableFrame.tsx';
import { useFormat } from '../format/useFormat.ts';
import { useT } from '../i18n/t.ts';
import { decimalText, niceCeil } from './chartNumber.ts';
import styles from './MetricChart.module.css';

const HEIGHT = 180;

// One line of the chart: its label for the legend and the table, and its value on each day.
export interface MetricLine {
  label: string;
  value: (point: MetricDailyPoint) => number;
}

interface MetricChartProps {
  caption: string;
  summary: string;
  points: readonly MetricDailyPoint[];
  // The first line is the main line, in ink. A second line, such as the daily maximum, is in a series color.
  lines: readonly MetricLine[];
  // The limit of the rule, drawn as a dashed line. Absent for a chart with no limit.
  limit: number | undefined;
  // The unit of the values, for example percent or bytes.
  unit: string;
  // The metric of the chart. The limit line of the CPU use of a Kubernetes workload has its own name.
  metric: string;
}

// The main metric of an optimization finding by day, with the limit of the rule as a dashed line (section 13.5.6).
// "Show as table" gives the same values.
export function MetricChart({ caption, summary, points, lines, limit, unit, metric }: MetricChartProps) {
  const t = useT();
  const format = useFormat();
  const valueText = (value: number) => format.metricValue(decimalText(value), unit, false, metric);
  const headingId = useId();
  const [asTable, setAsTable] = useState(false);
  const top = niceCeil(Math.max(1e-9, limit ?? 0, ...points.flatMap((point) => lines.map((line) => line.value(point)))));
  const last = Math.max(points.length - 1, 1);
  const x = (index: number) => (index / last) * 100;
  const y = (value: number) => HEIGHT - (value / top) * HEIGHT;
  const path = (line: MetricLine) => points.map((point, index) => `${String(x(index))},${String(y(line.value(point)))}`).join(' ');
  const first = points[0];
  const end = points.at(-1);
  const lineClass = (index: number) => (index === 0 ? styles.main : styles.second);
  return (
    <figure className={styles.figure} aria-labelledby={headingId}>
      <figcaption id={headingId} className={styles.caption}>
        {caption}
      </figcaption>
      <p className="sr-only">{summary}</p>
      {asTable ? (
        <MetricTable caption={caption} points={points} lines={lines} unit={unit} metric={metric} />
      ) : (
        <div className={styles.chart} aria-hidden="true">
          {/* The top and the bottom of the scale, in a column of their own, so they never cover a line. */}
          <span className={styles.scale}>
            <span>{valueText(top)}</span>
            <span>{valueText(top / 2)}</span>
            <span>{valueText(0)}</span>
          </span>
          <svg className={styles.svg} viewBox={`0 0 100 ${String(HEIGHT)}`} preserveAspectRatio="none">
            <line x1="0" x2="100" y1={HEIGHT} y2={HEIGHT} className={styles.axis} vectorEffect="non-scaling-stroke" />
            <line x1="0" x2="100" y1={y(top / 2)} y2={y(top / 2)} className={styles.grid} vectorEffect="non-scaling-stroke" />
            {limit === undefined ? null : (
              <line x1="0" x2="100" y1={y(limit)} y2={y(limit)} className={styles.limit} vectorEffect="non-scaling-stroke" />
            )}
            {/* The main line comes last, so it lies on top. */}
            {lines
              .map((line, index) => <polyline key={line.label} points={path(line)} className={lineClass(index)} vectorEffect="non-scaling-stroke" />)
              .reverse()}
          </svg>
          {first === undefined || end === undefined ? null : (
            <span className={styles.dates}>
              <span>{format.date(first.date)}</span>
              <span>{format.date(end.date)}</span>
            </span>
          )}
        </div>
      )}
      <ul className={styles.legend} aria-label={t('legend.label')}>
        {lines.map((line, index) => (
          <li key={line.label}>
            <span className={index === 0 ? styles.swatchMain : styles.swatchSecond} />
            {line.label}
          </li>
        ))}
        {limit === undefined ? null : (
          <li>
            <span className={styles.swatchLimit} />
            {t('metricChart.limit', { metric, value: valueText(limit) })}
          </li>
        )}
      </ul>
      <button
        type="button"
        className="link-button"
        onClick={() => {
          setAsTable(!asTable);
        }}
      >
        {asTable ? t('chart.showChart') : t('chart.showTable')}
      </button>
    </figure>
  );
}

function MetricTable({ caption, points, lines, unit, metric }: Pick<MetricChartProps, 'caption' | 'points' | 'lines' | 'unit' | 'metric'>) {
  const t = useT();
  const format = useFormat();
  const valueText = (value: number) => format.metricValue(decimalText(value), unit, true, metric);
  return (
    <TableFrame label={t('table.chart')} className={styles.table}>
      <table className="ledger">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr>
            <th scope="col">{t('metricChart.day')}</th>
            {lines.map((line) => (
              <th key={line.label} scope="col" className="number">
                {line.label}
              </th>
            ))}
            <th scope="col" className="number">
              {t('metricChart.samples')}
            </th>
          </tr>
        </thead>
        <tbody>
          {points.map((point) => (
            <tr key={point.date}>
              <th scope="row">{format.date(point.date)}</th>
              {lines.map((line) => (
                <td key={line.label} className="number mono">
                  {valueText(line.value(point))}
                </td>
              ))}
              <td className="number mono">{format.count(point.samples)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableFrame>
  );
}
