import { useId, useState, type ReactNode } from 'react';
import type { CostKind, Money, PriceVolumeSplit } from '../api/types.ts';
import { Amount } from '../components/Amount.tsx';
import { AppLink } from '../components/AppLink.tsx';
import { absDecimal, compareDecimals, decimalSign } from '../format/decimal.ts';
import { Msg } from '../i18n/Msg.tsx';
import { useT } from '../i18n/t.ts';
import type { RecordsTarget } from '../state/records.ts';
import styles from './BridgeChart.module.css';
import { chartNumber, domainOf, percentOf } from './chartNumber.ts';
import { cx } from '../components/cx.ts';

export interface BridgeRow {
  id: string;
  type: 'total' | 'change';
  label: string;
  amount: Money;
  costKind: CostKind;
  href?: string | undefined;
  records?: RecordsTarget | undefined;
  split?: PriceVolumeSplit | undefined;
}

interface Geometry {
  left: number;
  width: number;
}

const ROW_DELAY_MS = 80;
const BAR_MS = 260;

// Totals start at zero. Each change starts where the row above ended, like a calculation.
function geometry(rows: readonly BridgeRow[]): Geometry[] {
  const spans: [number, number][] = [];
  let running = 0;
  for (const row of rows) {
    const value = chartNumber(row.amount.amount);
    if (row.type === 'total') {
      spans.push([0, value]);
      running = value;
    } else {
      spans.push([running, running + value]);
      running += value;
    }
  }
  const domain = domainOf(spans.flat());
  return spans.map(([start, end]) => {
    const left = percentOf(Math.min(start, end), domain);
    return { left, width: Math.max(percentOf(Math.max(start, end), domain) - left, 0.4) };
  });
}

// The change row with the largest size gets the highlighter.
function largestChange(rows: readonly BridgeRow[]): string | undefined {
  let largest: BridgeRow | undefined;
  for (const row of rows) {
    if (row.type !== 'change' || decimalSign(row.amount.amount) === 0) continue;
    if (largest === undefined || compareDecimals(absDecimal(row.amount.amount), absDecimal(largest.amount.amount)) > 0) {
      largest = row;
    }
  }
  return largest?.id;
}

function barClass(row: BridgeRow): string | undefined {
  if (row.type === 'total') return styles.total;
  return decimalSign(row.amount.amount) < 0 ? styles.decrease : styles.increase;
}

function SplitText({ split }: { split: PriceVolumeSplit }) {
  const t = useT();
  if (!split.available) {
    return <>{split.reason === 'unit_mismatch' ? t('bridge.split.unitMismatch') : t('bridge.split.noQuantity')}</>;
  }
  const volume = split.volume === undefined ? '–' : <Amount money={split.volume} signed />;
  const price = split.price === undefined ? '–' : <Amount money={split.price} signed />;
  const other = split.new_or_removed;
  if (other === undefined || decimalSign(other.amount) === 0) {
    return <Msg id="bridge.split.usagePrice" values={{ volume, price }} />;
  }
  return <Msg id="bridge.split.usagePriceOther" values={{ volume, price, other: <Amount money={other} signed /> }} />;
}

interface BridgeChartProps {
  caption: string;
  summary: ReactNode;
  rows: BridgeRow[];
  reveal: boolean;
}

// The horizontal waterfall from the earlier total to the later total (section 13.5.3).
export function BridgeChart({ caption, summary, rows, reveal }: BridgeChartProps) {
  const t = useT();
  const [asTable, setAsTable] = useState(false);
  const bars = geometry(rows);
  const highlighted = largestChange(rows);
  const markerDelay = (rows.length - 1) * ROW_DELAY_MS + BAR_MS;

  return (
    <figure className={styles.figure}>
      <figcaption className="section-heading">{caption}</figcaption>
      <p className="sr-only">{summary}</p>
      {asTable ? (
        <BridgeTable caption={caption} rows={rows} />
      ) : (
        <div className={cx(styles.rows, reveal && styles.reveal)}>
          {rows.map((row, index) => (
            <BridgeChartRow
              key={row.id}
              row={row}
              bar={bars[index] ?? { left: 0, width: 0 }}
              highlighted={row.id === highlighted}
              delay={index * ROW_DELAY_MS}
              markerDelay={markerDelay}
            />
          ))}
        </div>
      )}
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

interface RowProps {
  row: BridgeRow;
  bar: Geometry;
  highlighted: boolean;
  delay: number;
  markerDelay: number;
}

function BridgeChartRow({ row, bar, highlighted, delay, markerDelay }: RowProps) {
  const t = useT();
  const splitId = useId();
  const [expanded, setExpanded] = useState(false);
  const decrease = row.type === 'change' && decimalSign(row.amount.amount) < 0;
  return (
    <div className={cx(styles.row, row.type === 'total' && styles.totalRow)}>
      <span className={styles.expand}>
        {row.split === undefined ? null : (
          <button
            type="button"
            className={styles.expandButton}
            aria-expanded={expanded}
            aria-controls={splitId}
            onClick={() => {
              setExpanded(!expanded);
            }}
          >
            <span aria-hidden="true">{expanded ? '▾' : '▸'}</span>
            <span className="sr-only">{t('bridge.showSplit', { label: row.label })}</span>
          </button>
        )}
      </span>
      <span className={styles.label} title={row.label}>
        <span className={highlighted ? styles.marker : undefined} style={highlighted ? { animationDelay: `${String(markerDelay)}ms` } : undefined}>
          {row.href === undefined ? row.label : <AppLink href={row.href}>{row.label}</AppLink>}
        </span>
      </span>
      <span className={styles.amount}>
        <Amount money={row.amount} kind={row.costKind} signed={row.type === 'change'} mono records={row.records} />
      </span>
      <span className={styles.track} aria-hidden="true">
        <span
          className={cx(styles.bar, barClass(row), decrease && styles.fromRight)}
          style={{ left: `${String(bar.left)}%`, width: `${String(bar.width)}%`, animationDelay: `${String(delay)}ms` }}
        />
      </span>
      {expanded && row.split !== undefined ? (
        <p id={splitId} className={styles.split}>
          <SplitText split={row.split} />
        </p>
      ) : null}
    </div>
  );
}

function BridgeTable({ caption, rows }: { caption: string; rows: BridgeRow[] }) {
  const t = useT();
  const effect = (row: BridgeRow, money: Money | undefined) =>
    money === undefined ? '–' : <Amount money={money} kind={row.costKind} signed mono />;
  return (
    <div className="table-frame">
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
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const split = row.split?.available === true ? row.split : undefined;
            return (
              <tr key={row.id}>
                <th scope="row">{row.label}</th>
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
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
