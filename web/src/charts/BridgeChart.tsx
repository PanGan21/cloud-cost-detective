import { useId, useRef, useState, type ReactNode } from 'react';
import type { CostKind, Money, PriceVolumeSplit } from '../api/types.ts';
import { Amount } from '../components/Amount.tsx';
import { AppLink } from '../components/AppLink.tsx';
import { EvidenceMark } from '../components/EvidenceMark.tsx';
import { decimalSign } from '../format/decimal.ts';
import { Msg } from '../i18n/Msg.tsx';
import { useT } from '../i18n/t.ts';
import type { RecordsTarget } from '../state/records.ts';
import styles from './BridgeChart.module.css';
import { chartNumber, percentOf, type Domain } from './chartNumber.ts';
import { WithoutQuantityCell } from './SplitReason.tsx';
import { splitReasonText } from './splitReasonText.ts';
import { cx } from '../components/cx.ts';
import { TableFrame } from '../components/TableFrame.tsx';

export interface BridgeRow {
  id: string;
  type: 'total' | 'change';
  label: string;
  amount: Money;
  costKind: CostKind;
  href?: string | undefined;
  records?: RecordsTarget | undefined;
  split?: PriceVolumeSplit | undefined;
  // The finding that explains this contributor. The row then carries the highlighter and the evidence mark "E".
  finding?: { href: string; title: string } | undefined;
}

const FINDING_MARK = 'E';

interface Geometry {
  left: number;
  width: number;
  // The side where the running total ends, for the connector to the next row.
  end: 'left' | 'right';
}

// Changes much smaller than the totals would be slivers on a scale from zero, so the scale then starts
// just below the lowest running total. The totals show a break mark, and a note says so.
const ZOOM_WHEN_RANGE_BELOW = 0.5;

const ROW_DELAY_MS = 80;
const BAR_MS = 260;

function bridgeDomain(levels: readonly number[]): { domain: Domain; zoomed: boolean } {
  const low = Math.min(...levels);
  const high = Math.max(...levels);
  const zoomed = low > 0 && high - low < ZOOM_WHEN_RANGE_BELOW * high;
  if (zoomed) {
    const pad = Math.max(high - low, high * 0.02);
    return { domain: { min: Math.max(0, low - pad * 0.75), max: high + pad * 0.1 }, zoomed };
  }
  const min = Math.min(0, low);
  const max = Math.max(0, high);
  return { domain: { min, max: max === min ? min + 1 : max }, zoomed };
}

// Totals start at the scale start. Each change starts where the row above ended, like a calculation.
function geometry(rows: readonly BridgeRow[]): { bars: Geometry[]; zoomed: boolean } {
  const spans: [number, number][] = [];
  const levels: number[] = [];
  let running = 0;
  for (const row of rows) {
    const value = chartNumber(row.amount.amount);
    if (row.type === 'total') {
      spans.push([0, value]);
      running = value;
      levels.push(value);
    } else {
      spans.push([running, running + value]);
      levels.push(running, running + value);
      running += value;
    }
  }
  const { domain, zoomed } = bridgeDomain(levels.length === 0 ? [0] : levels);
  const at = (value: number) => Math.min(Math.max(percentOf(value, domain), 0), 100);
  const bars = spans.map(([start, end]): Geometry => {
    const left = at(Math.min(start, end));
    return { left, width: Math.max(at(Math.max(start, end)) - left, 0.4), end: end < start ? 'left' : 'right' };
  });
  return { bars, zoomed };
}

// Muted bars keep their place in the calculation but have no up or down color, because the totals do not compare.
function barClass(row: BridgeRow, muted: boolean): string | undefined {
  if (row.type === 'total') return styles.total;
  if (muted) return styles.neutral;
  return decimalSign(row.amount.amount) < 0 ? styles.decrease : styles.increase;
}

function isZero(money: Money | undefined): boolean {
  return money === undefined || decimalSign(money.amount) === 0;
}

function SplitText({ split, currentName }: { split: PriceVolumeSplit; currentName: string }) {
  const t = useT();
  if (!split.available) return <>{splitReasonText(split.reason, t)}</>;
  const other = split.new_or_removed;
  const without = split.without_quantity;
  // Only new or removed items: the row says so, with no usage and price of zero.
  if (other !== undefined && isZero(split.volume) && isZero(split.price) && isZero(without) && !isZero(other)) {
    const id = decimalSign(other.amount) > 0 ? 'bridge.split.new' : 'bridge.split.removed';
    return <Msg id={id} values={{ period: currentName, amount: <Amount money={other} signed /> }} />;
  }
  const volume = split.volume === undefined ? '–' : <Amount money={split.volume} signed />;
  const price = split.price === undefined ? '–' : <Amount money={split.price} signed />;
  const usage = isZero(other) ? (
    <Msg id="bridge.split.usagePrice" values={{ volume, price }} />
  ) : (
    <Msg id="bridge.split.usagePriceOther" values={{ volume, price, other: other === undefined ? '–' : <Amount money={other} signed /> }} />
  );
  if (without === undefined) return usage;
  return (
    <>
      {usage}{' '}
      <Msg
        id="bridge.split.withoutQuantity"
        values={{ amount: <Amount money={without} signed />, reason: splitReasonText(split.without_quantity_reason, t) }}
      />
    </>
  );
}

interface BridgeChartProps {
  caption: string;
  summary: ReactNode;
  rows: BridgeRow[];
  reveal: boolean;
  // True when the two periods have data on a different share of their days. The changes then have no colors.
  muted?: boolean;
  // A note between the heading and the bars, so the user reads it before the bars.
  note?: ReactNode;
  // The name of the later period, for a row with only new items, such as "New in October: +100.80 USD".
  currentName?: string;
}

// The horizontal waterfall from the earlier total to the later total (section 13.5.3).
export function BridgeChart({ caption, summary, rows, reveal, muted = false, note, currentName = '' }: BridgeChartProps) {
  const t = useT();
  const headingId = useId();
  const [asTable, setAsTable] = useState(false);
  // The table takes the height of the chart and scrolls inside it, so nothing below the chart moves.
  const rowsRef = useRef<HTMLDivElement>(null);
  const [chartHeight, setChartHeight] = useState<number | undefined>(undefined);
  const { bars, zoomed } = geometry(rows);
  const markerDelay = (rows.length - 1) * ROW_DELAY_MS + BAR_MS;

  return (
    <figure className={styles.figure} aria-labelledby={headingId}>
      <h2 id={headingId} className="section-heading">
        {caption}
      </h2>
      <p className="sr-only">{summary}</p>
      {note}
      {asTable ? (
        <BridgeTable caption={caption} rows={rows} height={chartHeight} />
      ) : (
        <div ref={rowsRef} className={cx(styles.rows, reveal && styles.reveal)}>
          {rows.map((row, index) => (
            // A row keeps its place for a new answer, so the rows below do not count as moved. The bar of a new value is new.
            <BridgeChartRow
              key={index}
              row={row}
              bar={bars[index] ?? { left: 0, width: 0, end: 'right' }}
              broken={zoomed && row.type === 'total'}
              last={index === rows.length - 1}
              delay={index * ROW_DELAY_MS}
              markerDelay={markerDelay}
              muted={muted}
              currentName={currentName}
            />
          ))}
        </div>
      )}
      {/* The control comes first, so it stays in one place with or without the note. */}
      <div className={styles.footer}>
        <button
          type="button"
          className="link-button"
          onClick={() => {
            if (!asTable) setChartHeight(rowsRef.current?.offsetHeight);
            setAsTable(!asTable);
          }}
        >
          {asTable ? t('chart.showChart') : t('chart.showTable')}
        </button>
        {/* The note keeps its place in the table view, so the page does not move. */}
        {zoomed ? (
          <p className="small-note" style={asTable ? { visibility: 'hidden' } : undefined}>
            {t('bridge.zoomed')}
          </p>
        ) : null}
      </div>
    </figure>
  );
}

interface RowProps {
  row: BridgeRow;
  bar: Geometry;
  broken: boolean;
  last: boolean;
  delay: number;
  markerDelay: number;
  muted: boolean;
  currentName: string;
}

function BridgeChartRow({ row, bar, broken, last, delay, markerDelay, muted, currentName }: RowProps) {
  const t = useT();
  const splitId = useId();
  // The split stays open for its own row only, also when a new answer puts another value in this place.
  const [expandedId, setExpandedId] = useState<string | undefined>(undefined);
  const expanded = expandedId === row.id;
  const decrease = row.type === 'change' && decimalSign(row.amount.amount) < 0;
  // The highlighter marks evidence only: a contributor that a finding explains (section 13.5.3).
  const marked = row.finding !== undefined;
  return (
    <div className={cx(styles.row, row.type === 'total' && styles.totalRow, last && styles.lastRow, expanded && styles.expandedRow)}>
      <span className={styles.expand}>
        {row.split === undefined ? null : (
          <button
            type="button"
            className={styles.expandButton}
            aria-expanded={expanded}
            aria-controls={splitId}
            onClick={() => {
              setExpandedId(expanded ? undefined : row.id);
            }}
          >
            <span aria-hidden="true">{expanded ? '▾' : '▸'}</span>
            <span className="sr-only">{t('bridge.showSplit', { label: row.label })}</span>
          </button>
        )}
      </span>
      <span className={styles.label}>
        <span className={styles.labelText} title={row.label}>
          <span className={marked ? styles.marker : undefined} style={marked ? { animationDelay: `${String(markerDelay)}ms` } : undefined}>
            {row.href === undefined ? (
              row.label
            ) : (
              <AppLink href={row.href} className="quiet-link">
                {row.label}
              </AppLink>
            )}
          </span>
        </span>
        <FindingMark row={row} />
      </span>
      <span className={styles.amount}>
        <Amount money={row.amount} kind={row.costKind} signed={row.type === 'change'} mono records={row.records} />
      </span>
      <span className={styles.track} aria-hidden="true">
        {/* A change of zero has no bar, so no color says that it went up or down. */}
        {row.type === 'change' && decimalSign(row.amount.amount) === 0 ? null : (
          <span
            key={`${row.id}:${row.amount.amount}`}
            className={cx(
              styles.bar,
              barClass(row, muted),
              decrease && styles.fromRight,
              broken && styles.broken,
              !last && (bar.end === 'left' ? styles.joinLeft : styles.joinRight),
            )}
            style={{
              left: `${String(bar.left)}%`,
              width: `${String(bar.width)}%`,
              animationDelay: `${String(delay)}ms`,
            }}
          />
        )}
      </span>
      {expanded && row.split !== undefined ? (
        <p id={splitId} className={styles.split}>
          <SplitText split={row.split} currentName={currentName} />
        </p>
      ) : null}
    </div>
  );
}

function FindingMark({ row }: { row: BridgeRow }) {
  const t = useT();
  if (row.finding === undefined) return null;
  return <EvidenceMark label={FINDING_MARK} href={row.finding.href} title={t('bridge.openFinding', { title: row.finding.title })} />;
}

function BridgeTable({ caption, rows, height }: { caption: string; rows: BridgeRow[]; height: number | undefined }) {
  const t = useT();
  const effect = (row: BridgeRow, money: Money | undefined) =>
    money === undefined ? '–' : <Amount money={money} kind={row.costKind} signed mono />;
  return (
    <TableFrame label={t('table.chart')} className={styles.table} style={height === undefined ? undefined : { height }}>
      <table className="ledger stack-table">
        <caption className="sr-only">{caption}</caption>
        <thead>
          <tr>
            <th scope="col">{t('bridge.table.step')}</th>
            <th scope="col" className="number">
              {t('bridge.table.amount')}
            </th>
            <th scope="col" className="number">
              {t('bridge.table.usage')}
            </th>
            <th scope="col" className="number">
              {t('bridge.table.price')}
            </th>
            <th scope="col" className="number">
              {t('bridge.table.other')}
            </th>
            <th scope="col" className="number">
              {t('bridge.table.withoutQuantity')}
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const split = row.split?.available === true ? row.split : undefined;
            return (
              <tr key={row.id}>
                <th scope="row">
                  {row.label}
                  {row.finding === undefined ? null : (
                    <>
                      {' '}
                      <FindingMark row={row} />
                    </>
                  )}
                </th>
                <td className="number" data-label={t('bridge.table.amount')}>
                  <Amount money={row.amount} kind={row.costKind} signed={row.type === 'change'} mono records={row.records} />
                </td>
                <td className="number" data-label={t('bridge.table.usage')}>
                  {effect(row, split?.volume)}
                </td>
                <td className="number" data-label={t('bridge.table.price')}>
                  {effect(row, split?.price)}
                </td>
                <td className="number" data-label={t('bridge.table.other')}>
                  {effect(row, split?.new_or_removed)}
                </td>
                <td className="number" data-label={t('bridge.table.withoutQuantity')}>
                  {split === undefined ? '–' : <WithoutQuantityCell split={split} kind={row.costKind} />}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </TableFrame>
  );
}
