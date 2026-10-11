import type { CompareValues, CostKind, DimensionKey, Money, Period, PriceVolumeSplit, QueryRef, TrendPoint } from '../../api/types.ts';
import { Sparkline } from '../../charts/Sparkline.tsx';
import { Amount } from '../../components/Amount.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { absDecimal, compareDecimals, decimalSign } from '../../format/decimal.ts';
import { useFormat } from '../../format/useFormat.ts';
import { dimensionHeading, keyLabel } from '../../i18n/labels.ts';
import { useT } from '../../i18n/t.ts';
import { drillDown, exploreSearch, filterForKey, withFilter, type ExploreQuery } from '../../state/exploreQuery.ts';
import { recordsScope, type RecordsTarget } from '../../state/records.ts';
import { href } from '../../state/url.ts';
import styles from './Explore.module.css';
import { cx } from '../../components/cx.ts';

// Changes larger than this ratio get an arrow next to the amount.
const ARROW_LIMIT = '0.1';

export interface ExploreRow {
  key: DimensionKey;
  amount: Money;
  values: CompareValues | undefined;
  share: string | undefined;
  spark: TrendPoint[] | undefined;
  split: PriceVolumeSplit | undefined;
}

export interface OptionalColumns {
  dailyAverage: boolean;
  usage: boolean;
  price: boolean;
}

interface ExploreTableProps {
  query: ExploreQuery;
  costKind: CostKind;
  rows: ExploreRow[];
  period: Period;
  comparison: Period | null;
  columns: OptionalColumns;
  queryRef: QueryRef | null;
}

export function ExploreTable({ query, costKind, rows, period, comparison, columns, queryRef }: ExploreTableProps) {
  const t = useT();
  const format = useFormat();
  const heading = dimensionHeading(query.by, t);
  const target = (row: ExploreRow, money: Money, periods: Period[], label: string): RecordsTarget | undefined => {
    const filter = filterForKey(query.by, row.key);
    if (filter === undefined) return undefined;
    return {
      amount: money,
      costKind,
      context: [keyLabel(query.by, row.key, t), label],
      scope: recordsScope(withFilter(query.filters, filter), costKind, money),
      periods,
      measure: query.measure,
      tagValues: query.tagValues,
      ref: queryRef,
    };
  };
  const periodLabel = format.period(period);
  const comparisonLabel = comparison === null ? '' : format.period(comparison);
  const changeLabel = t('records.context.minus', { b: periodLabel, a: comparisonLabel });

  return (
    <div className="table-frame">
      <table className="ledger stack-table">
        <thead>
          <tr>
            <th scope="col">{heading}</th>
            <th scope="col" className="number">
              {comparison === null ? t('explore.table.amount') : t('explore.table.thisPeriod')}
            </th>
            {comparison === null ? null : (
              <>
                <th scope="col" className="number">
                  {t('explore.table.previous')}
                </th>
                <th scope="col" className="number">
                  {t('explore.table.change')}
                </th>
              </>
            )}
            <th scope="col" className="number">
              {t('explore.table.share')}
            </th>
            {comparison !== null && columns.dailyAverage ? (
              <th scope="col" className="number">
                {t('explore.table.dailyAverage')}
              </th>
            ) : null}
            {comparison !== null && columns.usage ? (
              <th scope="col" className="number">
                {t('explore.table.usage')}
              </th>
            ) : null}
            {comparison !== null && columns.price ? (
              <th scope="col" className="number">
                {t('explore.table.price')}
              </th>
            ) : null}
            <th scope="col">{t('explore.table.trend')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const label = keyLabel(query.by, row.key, t);
            const drilled = drillDown(query, row.key);
            const relative = row.values?.relative_change;
            const arrow =
              relative !== undefined && compareDecimals(absDecimal(relative), ARROW_LIMIT) > 0
                ? decimalSign(relative) > 0
                  ? '▲'
                  : '▼'
                : '';
            const splitAmount = (money: Money | undefined) =>
              row.split?.available === true && money !== undefined ? <Amount money={money} kind={costKind} signed mono /> : '–';
            return (
              <tr key={`${row.key.kind}:${row.key.value ?? ''}`}>
                <th scope="row" className={cx(styles.keyCell, row.key.kind !== 'value' && styles.special)}>
                  {drilled === undefined ? (
                    label
                  ) : (
                    <AppLink href={href('/explore', exploreSearch(drilled))} className="quiet-link" data-nav-row="">
                      {label}
                    </AppLink>
                  )}
                </th>
                <td className="number" data-label={comparison === null ? t('explore.table.amount') : t('explore.table.thisPeriod')}>
                  <Amount money={row.amount} kind={costKind} mono records={target(row, row.amount, [period], periodLabel)} />
                </td>
                {comparison === null || row.values === undefined ? null : (
                  <>
                    <td className="number" data-label={t('explore.table.previous')}>
                      <Amount money={row.values.a} kind={costKind} mono records={target(row, row.values.a, [comparison], comparisonLabel)} />
                    </td>
                    <td className="number" data-label={t('explore.table.change')}>
                      <Amount
                        money={row.values.change}
                        kind={costKind}
                        signed
                        tone
                        mono
                        records={target(row, row.values.change, [period, comparison], changeLabel)}
                      />
                      {arrow === '' ? null : (
                        <span className={decimalSign(row.values.change.amount) > 0 ? 'up' : 'down'} aria-hidden="true">
                          {' '}
                          {arrow}
                        </span>
                      )}
                    </td>
                  </>
                )}
                <td className="number" data-label={t('explore.table.share')}>
                  {row.share === undefined ? '–' : format.percent(row.share)}
                </td>
                {comparison !== null && columns.dailyAverage && row.values !== undefined ? (
                  <td className="number" data-label={t('explore.table.dailyAverage')}>
                    <Amount money={row.values.daily_average_b} kind={costKind} mono />
                  </td>
                ) : null}
                {comparison !== null && columns.usage ? (
                  <td className="number" data-label={t('explore.table.usage')}>
                    {splitAmount(row.split?.volume)}
                  </td>
                ) : null}
                {comparison !== null && columns.price ? (
                  <td className="number" data-label={t('explore.table.price')}>
                    {splitAmount(row.split?.price)}
                  </td>
                ) : null}
                <td data-label={t('explore.table.trend')}>{row.spark === undefined ? '–' : <Sparkline points={row.spark} />}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
