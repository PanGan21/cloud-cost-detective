import { useId, useState, type ReactNode } from 'react';
import type { CostKind, TrendPoint } from '../api/types.ts';
import { Amount } from '../components/Amount.tsx';
import { useFormat } from '../format/useFormat.ts';
import { useT } from '../i18n/t.ts';
import type { RecordsTarget } from '../state/records.ts';
import { chartNumber, domainOf, type Domain, seriesFills } from './chartNumber.ts';
import { ValueTypeLegend } from './ValueTypeLegend.tsx';
import styles from './TrendChart.module.css';
import { cx } from '../components/cx.ts';

interface ChartSeries {
  id: string;
  label: string;
  points: TrendPoint[];
}

interface TrendChartProps {
  caption: string;
  summary: ReactNode;
  costKind: CostKind;
  series: ChartSeries[];
  bucketLabel: (point: TrendPoint) => string;
  records: (series: ChartSeries, point: TrendPoint) => RecordsTarget | undefined;
}

const SLOT = 10;
const BAR = 8;
const HEIGHT = 100;

interface Mark {
  series: number;
  y: number;
  height: number;
}

// Positive values stack up from zero and negative values stack down, so credits stay visible.
function stack(series: readonly ChartSeries[], bucket: number): { marks: Mark[]; top: number; bottom: number } {
  let up = 0;
  let down = 0;
  const marks: Mark[] = [];
  series.forEach((item, index) => {
    const point = item.points[bucket];
    if (point === undefined) return;
    const value = chartNumber(point.amount.amount);
    if (value >= 0) {
      marks.push({ series: index, y: up + value, height: value });
      up += value;
    } else {
      marks.push({ series: index, y: down, height: -value });
      down += value;
    }
  });
  return { marks, top: up, bottom: down };
}

function toY(value: number, domain: Domain): number {
  return ((domain.max - value) / (domain.max - domain.min)) * HEIGHT;
}

function fillFor(costKind: CostKind, hatchId: string, fills: readonly string[], index: number): string {
  if (costKind === 'estimated') return `url(#${hatchId})`;
  if (costKind === 'allocated') return 'var(--rule)';
  return fills[index] ?? 'var(--series-other)';
}

// The hover text of one bucket: its date, then the amount of each series.
function bucketTitle(
  point: TrendPoint,
  bucket: number,
  series: readonly ChartSeries[],
  bucketLabel: (point: TrendPoint) => string,
  money: (money: TrendPoint['amount']) => string,
): string {
  if (series.length <= 1) return `${bucketLabel(point)}: ${money(point.amount)}`;
  const lines = series.flatMap((item) => {
    const value = item.points[bucket];
    return value === undefined ? [] : [`${item.label}: ${money(value.amount)}`];
  });
  return [bucketLabel(point), ...lines].join('\n');
}

export function TrendChart({ caption, summary, costKind, series, bucketLabel, records }: TrendChartProps) {
  const t = useT();
  const headingId = useId();
  const format = useFormat();
  const hatchId = useId();
  const [asTable, setAsTable] = useState(false);
  const buckets = series[0]?.points ?? [];
  const fills = seriesFills(series.map((item) => item.id));
  const stacks = buckets.map((_, index) => stack(series, index));
  const domain = domainOf(stacks.flatMap((item) => [item.top, item.bottom]));
  const width = Math.max(buckets.length, 1) * SLOT;
  const hasProvisional = buckets.some((point) => point.provisional);
  const zeroY = toY(0, domain);
  const first = buckets[0];
  const last = buckets[buckets.length - 1];

  return (
    <figure className={styles.figure} aria-labelledby={headingId}>
      <h2 id={headingId} className="section-heading">
        {caption}
      </h2>
      <p className="sr-only">{summary}</p>
      {asTable ? (
        <TrendTable caption={caption} costKind={costKind} series={series} bucketLabel={bucketLabel} records={records} />
      ) : (
        <div className={styles.chart}>
          <svg className={styles.svg} viewBox={`0 0 ${String(width)} ${String(HEIGHT)}`} preserveAspectRatio="none" aria-hidden="true">
            <defs>
              <pattern id={hatchId} width="4" height="4" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
                <line x1="0" y1="0" x2="0" y2="4" stroke="var(--ink)" strokeWidth="1.5" />
              </pattern>
            </defs>
            <line x1="0" x2={width} y1={zeroY} y2={zeroY} className={styles.axis} vectorEffect="non-scaling-stroke" />
            {stacks.map((item, bucket) => {
              const point = buckets[bucket];
              const x = bucket * SLOT + (SLOT - BAR) / 2;
              return (
                <g key={point?.start ?? bucket}>
                  <g opacity={point?.provisional === true ? 0.4 : 1}>
                    {item.marks.map((mark) => (
                      <rect
                        key={mark.series}
                        x={x}
                        width={BAR}
                        y={toY(mark.y, domain)}
                        height={Math.max((mark.height / (domain.max - domain.min)) * HEIGHT, 0)}
                        fill={fillFor(costKind, hatchId, fills, mark.series)}
                        stroke={costKind === 'allocated' ? 'var(--ink)' : 'var(--sheet)'}
                        strokeDasharray={costKind === 'allocated' ? '1 2' : undefined}
                        strokeWidth="1"
                        vectorEffect="non-scaling-stroke"
                      />
                    ))}
                  </g>
                  {point === undefined ? null : (
                    <rect x={bucket * SLOT} width={SLOT} y={0} height={HEIGHT} className={styles.hit}>
                      <title>{bucketTitle(point, bucket, series, bucketLabel, format.money)}</title>
                    </rect>
                  )}
                  {point?.provisional === true ? (
                    <line
                      x1={x}
                      x2={x + BAR}
                      y1={toY(item.top, domain)}
                      y2={toY(item.top, domain)}
                      className={styles.provisionalEdge}
                      vectorEffect="non-scaling-stroke"
                    />
                  ) : null}
                </g>
              );
            })}
          </svg>
          {first === undefined || last === undefined ? null : (
            <div className={styles.axisLabels} aria-hidden="true">
              <span>{bucketLabel(first)}</span>
              <span>{bucketLabel(last)}</span>
            </div>
          )}
        </div>
      )}
      <ValueTypeLegend
        costKind={costKind}
        provisional={hasProvisional}
        series={series.length > 1 ? series.map((item, index) => ({ label: item.label, fill: fills[index] ?? 'var(--series-other)' })) : []}
      />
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

function TrendTable({ caption, costKind, series, bucketLabel, records }: Omit<TrendChartProps, 'summary'>) {
  const t = useT();
  const buckets = series[0]?.points ?? [];
  return (
    <div className={cx('table-frame', styles.tableFrame)}>
      <table className="ledger">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr>
            <th scope="col">{t('chart.period')}</th>
            {series.map((item) => (
              <th key={item.id} scope="col" className="number">
                {item.label}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {buckets.map((bucket, index) => (
            <tr key={bucket.start}>
              <th scope="row">{bucketLabel(bucket)}</th>
              {series.map((item) => {
                const point = item.points[index];
                return (
                  <td key={item.id} className="number">
                    {point === undefined ? '–' : (
                      <Amount money={point.amount} kind={costKind} provisional={point.provisional} mono records={records(item, point)} />
                    )}
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
