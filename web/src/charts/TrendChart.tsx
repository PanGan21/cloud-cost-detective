import { useId, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode } from 'react';
import type { CostKind, Grain, Money, Period, TrendPoint } from '../api/types.ts';
import { dayCount, monthOf } from '../format/dates.ts';
import { Amount } from '../components/Amount.tsx';
import { EvidenceMark } from '../components/EvidenceMark.tsx';
import { useFormat } from '../format/useFormat.ts';
import { useT } from '../i18n/t.ts';
import { encodeRecordsTarget, type RecordsTarget } from '../state/records.ts';
import { useOverlayParam } from '../state/url.ts';
import { axisTicks, chartNumber, decimalText, domainOf, MISSING_FILL, niceCeil, type Domain, seriesFills } from './chartNumber.ts';
import { ValueTypeLegend } from './ValueTypeLegend.tsx';
import styles from './TrendChart.module.css';
import { cx } from '../components/cx.ts';
import { TableFrame } from '../components/TableFrame.tsx';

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
  // The grain of the buckets. Without it, the chart infers the grain from the longest bucket.
  grain?: Grain;
  // Evidence: the buckets of this period get the highlighter and the evidence number.
  mark?: ChartMark | undefined;
  // The usual value of one bucket. A dashed line labeled with its value shows it.
  baseline?: Money | undefined;
  // A line under the caption that tells what the chart leaves out, for example the period of a comparison.
  note?: string | undefined;
}

interface ChartMark {
  period: Period;
  label: string;
}

function isMarked(point: TrendPoint, mark: ChartMark | undefined): boolean {
  return mark !== undefined && point.start <= mark.period.to && point.end >= mark.period.from;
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

function fillFor(costKind: CostKind, hatchId: string, missingId: string, fills: readonly string[], index: number): string {
  if (costKind === 'estimated') return `url(#${hatchId})`;
  if (costKind === 'allocated') return 'var(--rule)';
  const fill = fills[index] ?? 'var(--series-other)';
  return fill === MISSING_FILL ? `url(#${missingId})` : fill;
}

// The points do not carry their grain, so the longest bucket tells it: a week has at most 7 days.
function grainOf(points: readonly TrendPoint[]): Grain {
  const longest = Math.max(0, ...points.map((point) => point.day_count));
  if (longest > 7) return 'month';
  return longest > 1 ? 'week' : 'day';
}

function fullDays(point: TrendPoint, grain: Grain): number {
  if (grain === 'month') return dayCount(monthOf(point.start));
  return grain === 'week' ? 7 : 1;
}

// A bucket is partial when it has fewer days than its week or month, or when some of its days can still change.
function isPartial(point: TrendPoint, grain: Grain): boolean {
  return point.provisional || point.day_count < fullDays(point, grain);
}

// The text of one bucket: the amount of each series, with "provisional" where it applies.
function bucketLines(bucket: number, series: readonly ChartSeries[], money: (point: TrendPoint) => string): { label: string; text: string }[] {
  return series.flatMap((item) => {
    const point = item.points[bucket];
    return point === undefined ? [] : [{ label: item.label, text: money(point) }];
  });
}

export function TrendChart({ caption, summary, costKind, series, bucketLabel, records, grain: knownGrain, mark, baseline, note }: TrendChartProps) {
  const t = useT();
  const headingId = useId();
  const format = useFormat();
  const hatchId = useId();
  const missingId = useId();
  const overlay = useOverlayParam('records');
  const [asTable, setAsTable] = useState(false);
  // The table takes the height of the chart and scrolls inside it, so nothing below the chart moves.
  const chartRef = useRef<HTMLDivElement>(null);
  const [chartHeight, setChartHeight] = useState<number | undefined>(undefined);
  const [active, setActive] = useState<number | undefined>(undefined);
  const buckets = series[0]?.points ?? [];
  const [focusIndex, setFocusIndex] = useState<number | undefined>(undefined);
  const bucketRefs = useRef<(HTMLAnchorElement | null)[]>([]);
  const fills = seriesFills(series.map((item) => item.id));
  const stacks = buckets.map((_, index) => stack(series, index));
  const baselineValue = baseline === undefined ? undefined : chartNumber(baseline.amount);
  const range = domainOf([...stacks.flatMap((item) => [item.top, item.bottom]), ...(baselineValue === undefined ? [] : [baselineValue])]);
  // The ends of the scale are round values beyond the tallest stacks. A label names each end that is not zero.
  const tallest = Math.max(0, ...stacks.map((item) => item.top));
  const deepest = Math.min(0, ...stacks.map((item) => item.bottom));
  const top = tallest > 0 ? niceCeil(range.max) : undefined;
  const bottom = deepest < 0 ? -niceCeil(-range.min) : undefined;
  const domain = { min: bottom ?? range.min, max: top ?? range.max };
  const scaleText = (value: number) => (currency === undefined ? '' : t('format.money', { number: format.decimal(decimalText(value)), currency }));
  const currency = buckets[0]?.amount.currency;
  const width = Math.max(buckets.length, 1) * SLOT;
  const grain = knownGrain ?? grainOf(buckets);
  const hasPartial = buckets.some((point) => isPartial(point, grain));
  const zeroY = toY(0, domain);
  const first = buckets[0];
  const last = buckets[buckets.length - 1];
  const marked = buckets.flatMap((point, index) => (isMarked(point, mark) ? [index] : []));
  const gridY = top === undefined ? undefined : toY(top, domain);
  const baselineY = baselineValue === undefined ? undefined : toY(baselineValue, domain);
  const band = markBand(marked);
  const title = (point: TrendPoint) => {
    const full = fullDays(point, grain);
    const label = bucketLabel(point);
    return point.day_count < full ? t('chart.partialBucket', { label, days: point.day_count, total: full }) : label;
  };
  const money = (point: TrendPoint) => {
    const text = format.money(point.amount);
    return point.provisional ? t('amount.provisional', { amount: text }) : text;
  };
  // Only a single series has an API amount for the whole bucket. With several series the bucket total is
  // not an API value, so those buckets show their values in the tooltip and in the table only.
  const only = series.length === 1 ? series[0] : undefined;
  const targets = buckets.map((point) => (only === undefined ? undefined : records(only, point)));
  const linked = targets.flatMap((target, index) => (target === undefined ? [] : [index]));
  // One tab stop for the whole chart. The arrow keys move between the buckets.
  const tabStop = focusIndex !== undefined && linked.includes(focusIndex) ? focusIndex : linked[linked.length - 1];

  const moveFocus = (event: KeyboardEvent<HTMLAnchorElement>, index: number) => {
    const position = linked.indexOf(index);
    let next: number | undefined;
    if (event.key === 'ArrowRight') next = linked[position + 1];
    else if (event.key === 'ArrowLeft') next = linked[position - 1];
    else if (event.key === 'Home') next = linked[0];
    else if (event.key === 'End') next = linked[linked.length - 1];
    else return;
    event.preventDefault();
    if (next !== undefined) bucketRefs.current[next]?.focus();
  };

  return (
    <figure className={styles.figure} aria-labelledby={headingId}>
      <h2 id={headingId} className="section-heading">
        {caption}
      </h2>
      <p className="sr-only">{summary}</p>
      {note === undefined ? null : <p className="small-note">{note}</p>}
      {asTable ? (
        <TrendTable caption={caption} costKind={costKind} series={series} bucketLabel={bucketLabel} records={records} mark={mark} height={chartHeight} />
      ) : (
        <div ref={chartRef} className={cx(styles.chart, marked.length > 0 && styles.withMark)}>
          <div
            className={styles.plot}
            onMouseLeave={() => {
              setActive(undefined);
            }}
          >
            <svg className={styles.svg} viewBox={`0 0 ${String(width)} ${String(HEIGHT)}`} preserveAspectRatio="none" aria-hidden="true">
              <defs>
                <pattern id={hatchId} width="4" height="4" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
                  <line x1="0" y1="0" x2="0" y2="4" stroke="var(--ink)" strokeWidth="1.5" />
                </pattern>
                <pattern id={missingId} width="4" height="4" patternUnits="userSpaceOnUse" patternTransform="rotate(-45)">
                  <line x1="0" y1="0" x2="0" y2="4" stroke="var(--series-other)" strokeWidth="2" />
                </pattern>
              </defs>
              {gridY === undefined ? null : (
                <line x1="0" x2={width} y1={gridY} y2={gridY} className={styles.grid} vectorEffect="non-scaling-stroke" />
              )}
              <line x1="0" x2={width} y1={zeroY} y2={zeroY} className={styles.axis} vectorEffect="non-scaling-stroke" />
              {stacks.map((item, bucket) => {
                const point = buckets[bucket];
                const x = bucket * SLOT + (SLOT - BAR) / 2;
                return (
                  <g key={point?.start ?? bucket}>
                    {bucket === active ? <rect x={bucket * SLOT} width={SLOT} y={0} height={HEIGHT} className={styles.wash} /> : null}
                    <g opacity={point !== undefined && isPartial(point, grain) ? 0.4 : 1}>
                      {item.marks.map((mark) => (
                        <rect
                          key={mark.series}
                          x={x}
                          width={BAR}
                          y={toY(mark.y, domain)}
                          height={Math.max((mark.height / (domain.max - domain.min)) * HEIGHT, 0)}
                          fill={fillFor(costKind, hatchId, missingId, fills, mark.series)}
                          stroke={costKind === 'allocated' ? 'var(--ink)' : 'var(--sheet)'}
                          strokeDasharray={costKind === 'allocated' ? '1 2' : undefined}
                          strokeWidth="1"
                          vectorEffect="non-scaling-stroke"
                        />
                      ))}
                    </g>
                    {point !== undefined && isPartial(point, grain) ? (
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
              {band === undefined ? null : <rect x={band.x} width={band.width} y={0} height={HEIGHT} className={styles.markBand} />}
              {baselineY === undefined ? null : (
                <line x1="0" x2={width} y1={baselineY} y2={baselineY} className={styles.baseline} vectorEffect="non-scaling-stroke" />
              )}
            </svg>
            {mark === undefined || marked.length === 0 ? null : <MarkLabel label={mark.label} first={marked[0] ?? 0} count={buckets.length} />}
            {top === undefined || currency === undefined ? null : (
              <span className={styles.gridLabel} aria-hidden="true">
                {scaleText(top)}
              </span>
            )}
            {bottom === undefined || currency === undefined ? null : (
              <span className={styles.bottomLabel} aria-hidden="true">
                {scaleText(bottom)}
              </span>
            )}
            {baseline === undefined || baselineY === undefined ? null : (
              <span className={styles.baselineLabel} style={{ top: `${String(baselineY)}%` }} aria-hidden="true">
                {t('chart.baseline', { amount: format.money(baseline) })}
              </span>
            )}
            <div className={styles.buckets}>
              {buckets.map((point, bucket) => {
                const target = targets[bucket];
                const show = () => {
                  setActive(bucket);
                };
                if (target === undefined) {
                  return <span key={point.start} className={styles.bucket} onMouseEnter={show} onClick={show} aria-hidden="true" />;
                }
                const encoded = encodeRecordsTarget(target);
                const open = (event: MouseEvent<HTMLAnchorElement>) => {
                  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                  event.preventDefault();
                  overlay.open(encoded);
                };
                return (
                  <a
                    key={point.start}
                    ref={(element) => {
                      bucketRefs.current[bucket] = element;
                    }}
                    className={styles.bucket}
                    href={overlay.hrefFor(encoded)}
                    tabIndex={bucket === tabStop ? 0 : -1}
                    aria-label={`${title(point)}: ${money(point)}`}
                    onClick={open}
                    onMouseEnter={show}
                    onFocus={() => {
                      setFocusIndex(bucket);
                      show();
                    }}
                    onBlur={() => {
                      setActive(undefined);
                    }}
                    onKeyDown={(event) => {
                      moveFocus(event, bucket);
                    }}
                  />
                );
              })}
            </div>
            {active === undefined || buckets[active] === undefined ? null : (
              <BucketTooltip
                label={title(buckets[active])}
                lines={bucketLines(active, series, money)}
                showLabels={series.length > 1}
                position={(active + 0.5) / buckets.length}
              />
            )}
          </div>
          {first === undefined || last === undefined ? null : (
            <div className={cx(styles.axisLabels, bottom !== undefined && styles.belowBottomLabel)} aria-hidden="true">
              {axisTicks(buckets.length, grain).map((index) => {
                const point = buckets[index];
                if (point === undefined) return null;
                const edge = index === 0 ? styles.tickStart : index === buckets.length - 1 ? styles.tickEnd : styles.tickMiddle;
                const style = edge === styles.tickMiddle ? { left: `${String(((index + 0.5) / buckets.length) * 100)}%` } : undefined;
                return (
                  <span key={point.start} className={cx(styles.tick, edge)} style={style}>
                    {bucketLabel(point)}
                  </span>
                );
              })}
            </div>
          )}
        </div>
      )}
      <ValueTypeLegend
        costKind={costKind}
        partial={hasPartial ? grain : undefined}
        series={series.length > 1 ? series.map((item, index) => ({ label: item.label, fill: fills[index] ?? 'var(--series-other)' })) : []}
      />
      <button
        type="button"
        className="link-button"
        onClick={() => {
          if (!asTable) setChartHeight(chartRef.current?.offsetHeight);
          setAsTable(!asTable);
        }}
      >
        {asTable ? t('chart.showChart') : t('chart.showTable')}
      </button>
    </figure>
  );
}

// The highlighter lies over the marked buckets from top to bottom, so it shows on a tall bar as well as on a short one.
function markBand(marked: readonly number[]): { x: number; width: number } | undefined {
  const first = marked[0];
  const last = marked[marked.length - 1];
  if (first === undefined || last === undefined) return undefined;
  return { x: first * SLOT, width: (last - first + 1) * SLOT };
}

// The evidence number sits above the first marked bucket. Near the right edge it ends there instead, so it stays inside the chart.
function MarkLabel({ label, first, count }: { label: string; first: number; count: number }) {
  const position = first / count;
  const atEnd = position > 0.9;
  return (
    <span className={cx(styles.markLabel, atEnd && styles.markLabelEnd)} style={{ left: `${String((atEnd ? 1 : position) * 100)}%` }} aria-hidden="true">
      <EvidenceMark label={label} />
    </span>
  );
}

interface TooltipProps {
  label: string;
  lines: { label: string; text: string }[];
  showLabels: boolean;
  // The center of the bucket, from 0 to 1 of the chart width.
  position: number;
}

// Screen readers get the same text from the aria-label of the bucket, or from the table, so the tooltip is hidden from them.
// It opens inside the plot beside the bucket, toward the wider side, so it covers no control and no label of the scale.
function BucketTooltip({ label, lines, showLabels, position }: TooltipProps) {
  return (
    <div className={cx(styles.tooltip, position > 0.5 && styles.tooltipLeft)} style={{ left: `${String(position * 100)}%` }} aria-hidden="true">
      <p className={styles.tooltipLabel}>{label}</p>
      {lines.map((line) => (
        <p key={line.label}>{showLabels ? `${line.label}: ${line.text}` : line.text}</p>
      ))}
    </div>
  );
}

function TrendTable({ caption, costKind, series, bucketLabel, records, mark, height }: Omit<TrendChartProps, 'summary'> & { height: number | undefined }) {
  const t = useT();
  const buckets = series[0]?.points ?? [];
  return (
    <TableFrame label={t('table.chart')} className={styles.tableFrame} style={height === undefined ? undefined : { height }}>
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
              <th scope="row">
                {bucketLabel(bucket)}
                {mark !== undefined && isMarked(bucket, mark) ? (
                  <>
                    {' '}
                    <EvidenceMark label={mark.label} />
                  </>
                ) : null}
              </th>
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
    </TableFrame>
  );
}
