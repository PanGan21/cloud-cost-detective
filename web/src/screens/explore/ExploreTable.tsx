import { api } from '../../api/endpoints.ts';
import { useAnalytics } from '../../api/queries.ts';
import type { CompareValues, CostKind, DataDayAverages, DimensionKey, Money, Period, PriceVolumeSplit, QueryRef, Scope, TrendPoint } from '../../api/types.ts';
import { Sparkline } from '../../charts/Sparkline.tsx';
import { WithoutQuantityCell } from '../../charts/SplitReason.tsx';
import { splitReasonText } from '../../charts/splitReasonText.ts';
import { Amount } from '../../components/Amount.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { decimalSign } from '../../format/decimal.ts';
import { useFormat } from '../../format/useFormat.ts';
import { dimensionHeading, keyLabel } from '../../i18n/labels.ts';
import { useT } from '../../i18n/t.ts';
import { drillDown, exploreSearch, filterForKey, withFilter, type ExploreQuery, type OptionalColumns } from '../../state/exploreQuery.ts';
import { recordsScope, type RecordsTarget } from '../../state/records.ts';
import { href } from '../../state/url.ts';
import styles from './Explore.module.css';
import { cx } from '../../components/cx.ts';
import { changeArrow } from './changeArrow.ts';
import { otherScope } from './otherScope.ts';
import { untilDataEnd } from './tableRows.ts';
import { TableFrame } from '../../components/TableFrame.tsx';

export interface ExploreRow {
  key: DimensionKey;
  amount: Money;
  values: CompareValues | undefined;
  // The daily averages over the days with data. They compare when the totals do not.
  daily: DataDayAverages | undefined;
  share: string | undefined;
  spark: TrendPoint[] | undefined;
  split: PriceVolumeSplit | undefined;
}

interface ExploreTableProps {
  query: ExploreQuery;
  costKind: CostKind;
  rows: ExploreRow[];
  period: Period;
  comparison: Period | null;
  columns: OptionalColumns;
  queryRef: QueryRef | null;
  // False when the two periods have data on a different share of their days. The arrows and colors then stay off.
  comparable: boolean;
  dataEnd: string | undefined;
}

export function ExploreTable({ query, costKind, rows, period, comparison, columns, queryRef, comparable, dataEnd }: ExploreTableProps) {
  const t = useT();
  const format = useFormat();
  const heading = dimensionHeading(query.by, t);
  const keys = rows.map((row) => row.key);
  const scopeOf = (key: DimensionKey, money: Money): Scope | undefined => {
    if (key.kind === 'other') return otherScope(query.filters, query.by, keys, costKind, money);
    const filter = filterForKey(query.by, key);
    return filter === undefined ? undefined : recordsScope(withFilter(query.filters, filter), costKind, money);
  };
  const target = (row: ExploreRow, money: Money, periods: Period[], label: string): RecordsTarget | undefined => {
    const scope = scopeOf(row.key, money);
    if (scope === undefined) return undefined;
    return {
      amount: money,
      costKind,
      context: [keyLabel(query.by, row.key, t), label],
      scope,
      periods,
      measure: query.measure,
      tagValues: query.tagValues,
      ref: queryRef,
    };
  };
  const periodLabel = format.period(period);
  const comparisonLabel = comparison === null ? '' : format.period(comparison);
  const changeLabel = t('records.context.minus', { b: periodLabel, a: comparisonLabel });
  // The records of a change list both periods, each with its total, so the change has its two parts.
  const changeTarget = (row: ExploreRow, values: CompareValues, previous: Period): RecordsTarget | undefined => {
    const base = target(row, values.change, [period, previous], changeLabel);
    return base === undefined ? undefined : { ...base, periodAmounts: [values.b, values.a] };
  };
  // With unequal coverage, the change of the totals says little, so a column shows the change each day with data.
  // The usage and price split then splits a change of totals, so it stays off (section 13.5.4).
  const showDaily = comparison !== null && !comparable;
  const showUsage = comparison !== null && comparable && columns.usage;
  const showPrice = comparison !== null && comparable && columns.price;
  // Usage and price leave out the items that exist in only one period, so that part shows next to them.
  const showSplit = showUsage || showPrice;

  return (
    <TableFrame label={t('table.explore')}>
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
            {showDaily ? (
              <th scope="col" className="number">
                {t('explore.table.dailyChange')}
              </th>
            ) : null}
            <th scope="col" className="number">
              {t('explore.table.share')}
            </th>
            {comparison !== null && columns.dailyAverage ? (
              <th scope="col" className="number">
                {t('explore.table.dailyAverage')}
              </th>
            ) : null}
            {showUsage ? (
              <th scope="col" className="number">
                {t('explore.table.usage')}
              </th>
            ) : null}
            {showPrice ? (
              <th scope="col" className="number">
                {t('explore.table.price')}
              </th>
            ) : null}
            {showSplit ? (
              <>
                <th scope="col" className="number">
                  {t('explore.table.newOrRemoved')}
                </th>
                <th scope="col" className="number">
                  {t('explore.table.withoutQuantity')}
                </th>
              </>
            ) : null}
            <th scope="col">{t('explore.table.trend')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => {
            const label = keyLabel(query.by, row.key, t);
            const drilled = drillDown(query, row.key);
            const arrow = row.values === undefined || !comparable ? undefined : changeArrow(row.values);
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
                      <span className={styles.change}>
                        <Amount
                          money={row.values.change}
                          kind={costKind}
                          signed
                          tone={comparable}
                          mono
                          records={changeTarget(row, row.values, comparison)}
                        />
                        {arrow === undefined ? null : (
                          <span className={decimalSign(row.values.change.amount) > 0 ? 'up' : 'down'} aria-hidden="true">
                            {arrow}
                          </span>
                        )}
                      </span>
                    </td>
                  </>
                )}
                {showDaily ? (
                  <td className="number" data-label={t('explore.table.dailyChange')}>
                    {row.daily === undefined ? '–' : <Amount money={row.daily.change} kind={costKind} signed mono />}
                  </td>
                ) : null}
                <td className="number" data-label={t('explore.table.share')}>
                  {row.share === undefined ? '–' : format.percent(row.share)}
                </td>
                {comparison !== null && columns.dailyAverage ? (
                  <td className="number" data-label={t('explore.table.dailyAverage')}>
                    {row.daily === undefined ? '–' : <Amount money={row.daily.b} kind={costKind} mono />}
                  </td>
                ) : null}
                {showUsage ? (
                  <td className="number" data-label={t('explore.table.usage')}>
                    {/* With no split, the first split column says why. */}
                    {row.split?.available === false ? <span className="small-note">{splitReasonText(row.split.reason, t)}</span> : splitAmount(row.split?.volume)}
                  </td>
                ) : null}
                {showPrice ? (
                  <td className="number" data-label={t('explore.table.price')}>
                    {splitAmount(row.split?.price)}
                  </td>
                ) : null}
                {showSplit ? (
                  <>
                    <td className="number" data-label={t('explore.table.newOrRemoved')}>
                      {splitAmount(row.split?.new_or_removed)}
                    </td>
                    <td className="number" data-label={t('explore.table.withoutQuantity')}>
                      {row.split === undefined ? '–' : <WithoutQuantityCell split={row.split} kind={costKind} />}
                    </td>
                  </>
                ) : null}
                <td data-label={t('explore.table.trend')} className={styles.trendCell}>
                  {row.key.kind === 'other' ? (
                    <OtherTrend query={query} period={period} scope={scopeOf(row.key, row.amount)} dataEnd={dataEnd} />
                  ) : row.spark === undefined ? (
                    '–'
                  ) : (
                    <Sparkline points={untilDataEnd(row.spark, dataEnd)} />
                  )}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </TableFrame>
  );
}

// The trend of the "other" row needs its own query, because each query ranks its own top values.
function OtherTrend({ query, period, scope, dataEnd }: { query: ExploreQuery; period: Period; scope: Scope | undefined; dataEnd: string | undefined }) {
  const trend = useAnalytics(
    'trend',
    api.trend,
    scope === undefined ? undefined : { scope, period, grain: query.grain, measure: query.measure, tag_values: query.tagValues, top_n: 1 },
  );
  const points = trend.data?.groups[0]?.series[0]?.points;
  return points === undefined ? '–' : <Sparkline points={untilDataEnd(points, dataEnd)} />;
}
