import { useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { useAnalytics, useCoverage } from '../../api/queries.ts';
import type {
  BreakdownRequest,
  CompareRequest,
  ContributorsRequest,
  CostKind,
  Coverage,
  DimensionKey,
  Money,
  Period,
  Scope,
  TrendPoint,
  TrendRequest,
  TrendSeries,
} from '../../api/types.ts';
import { TrendChart } from '../../charts/TrendChart.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { listCostNote } from '../../components/listCostNote.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { accountTotalsNote, totalsNote } from '../../components/totalsNote.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { COST_KIND_LABELS, dimensionName, keyLabel } from '../../i18n/labels.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { tagKeyOf } from '../../state/dimensions.ts';
import {
  DEFAULT_EXPLORE_QUERY,
  droppedParts,
  exploreSearch,
  filterForKey,
  parseExploreQuery,
  toScope,
  withFilter,
  type ExploreQuery,
  type OptionalColumns,
} from '../../state/exploreQuery.ts';
import { isFuturePeriod, isPeriodPreset, resolveComparison, resolvePeriod } from '../../state/periods.ts';
import { recordsScope } from '../../state/records.ts';
import { firstValue, href, useGo, useRawSearch } from '../../state/url.ts';
import { Breadcrumbs } from './Breadcrumbs.tsx';
import { Menu } from './Menu.tsx';
import styles from './Explore.module.css';
import { ExploreActions } from './ExploreActions.tsx';
import { ExploreTable, type ExploreRow } from './ExploreTable.tsx';
import { mainCurrencyFirst } from './groups.ts';
import { otherScope } from './otherScope.ts';
import { comparable, dataDays, noDataBucket, partialNote, type DataDays } from './partialNote.ts';
import { QuerySentence } from './QuerySentence.tsx';
import { SavedViews } from './SavedViews.tsx';
import { byDailyChange, chartValues, tableRows, untilDataEnd } from './tableRows.ts';
import { cx } from '../../components/cx.ts';

const TABLE_ROWS = 10;
const CHART_SERIES = 6;
const SPARK_SERIES = 20;
const SPLIT_LIMIT = 50;

export function ExploreScreen() {
  const t = useT();
  const coverage = useCoverage();
  const search = useRawSearch();
  const query = parseExploreQuery(search);
  if (coverage.isPending) return <p className="page">{t('common.loading')}</p>;
  if (coverage.isError) {
    return (
      <div className="page">
        <ProblemNote error={coverage.error} />
      </div>
    );
  }
  if (coverage.data.empty || (coverage.data.reference_date ?? coverage.data.data_end_date) === undefined) return <EmptyExplore />;
  // A tag key that no record has is not valid, so Explore treats it like the other parts that are not valid.
  const tagKey = tagKeyOf(query.by);
  const unknownTag = tagKey !== undefined && !coverage.data.tag_keys.includes(tagKey);
  const shown = unknownTag ? { ...query, by: DEFAULT_EXPLORE_QUERY.by } : query;
  const dropped = droppedParts(search, shown);
  return <ExploreView coverage={coverage.data} query={shown} rawPeriod={firstValue(search, 'period')} dropped={dropped} />;
}

// A workspace with no cost data: the same box with the ways to add data as on the other screens.
function EmptyExplore() {
  const t = useT();
  return (
    <div className="page">
      <h1 className="screen-title">{t('explore.title')}</h1>
      <div className={styles.emptyState}>
        <p>{t('explore.noData')}</p>
        <p className={styles.emptyActions}>
          <AppLink href="/import">{t('explore.importFile')}</AppLink>
          <AppLink href="/">{t('explore.noData.sample')}</AppLink>
        </p>
      </div>
    </div>
  );
}

function groupKey(group: { currency: string; cost_kind: CostKind }): string {
  return `${group.currency}:${group.cost_kind}`;
}

function sameGroup(a: { currency: string; cost_kind: CostKind }) {
  return (b: { currency: string; cost_kind: CostKind }) => groupKey(a) === groupKey(b);
}

// A tag key outside the daily rollup reads the cost records, which can be slow (section 5.3.3 rule 7).
function readsRecords(query: ExploreQuery, coverage: Coverage): boolean {
  const dimensions = [query.by, ...query.filters.map((filter) => filter.dimension)];
  return dimensions.some((dimension) => {
    const key = tagKeyOf(dimension);
    return key !== undefined && !coverage.rollup_tag_keys.includes(key);
  });
}

function bucketLabeler(grain: ExploreQuery['grain'], format: Formatters): (point: TrendPoint) => string {
  if (grain === 'day') return (point) => format.date(point.start);
  if (grain === 'month') return (point) => format.monthYear(point.start);
  return (point) => format.period({ from: point.start, to: point.end });
}

// A period in the address that does not parse, or that starts after the data end date, gives the default period
// and a note. Thus a bad link never shows an empty or invented period without a word.
function checkedQuery(query: ExploreQuery, rawPeriod: string | undefined, coverage: Coverage): { query: ExploreQuery; rejected: boolean } {
  const referenceDate = coverage.reference_date ?? coverage.data_end_date;
  const end = coverage.data_end_date ?? referenceDate;
  const period = referenceDate === undefined ? undefined : resolvePeriod(query.period, referenceDate);
  const future = period !== undefined && end !== undefined && isFuturePeriod(period, end);
  const rejected = (rawPeriod !== undefined && rawPeriod !== query.period) || future;
  return { query: rejected ? { ...query, period: DEFAULT_EXPLORE_QUERY.period } : query, rejected };
}

const PART_NAMES = {
  by: 'explore.part.by',
  measure: 'explore.part.measure',
  grain: 'explore.part.grain',
  compare: 'explore.part.compare',
  filter: 'explore.part.filter',
} as const satisfies Record<ReturnType<typeof droppedParts>[number], MessageId>;

interface ExploreViewProps {
  coverage: Coverage;
  query: ExploreQuery;
  rawPeriod: string | undefined;
  // The parts of the address that are not valid. Explore uses its defaults for them, and a note says so.
  dropped: ReturnType<typeof droppedParts>;
}

function ExploreView({ coverage, query: asked, rawPeriod, dropped }: ExploreViewProps) {
  const t = useT();
  const format = useFormat();
  const go = useGo();
  const { query, rejected } = checkedQuery(asked, rawPeriod, coverage);
  const columns = query.columns;
  const referenceDate = coverage.reference_date ?? coverage.data_end_date;
  const period = referenceDate === undefined ? undefined : resolvePeriod(query.period, referenceDate);
  // The URL parser accepts only valid comparison tokens, so an unknown one cannot reach this point.
  const comparison = period === undefined ? null : (resolveComparison(query.compare, period) ?? null);
  const scope = toScope(query.filters, query.costKinds);
  const base = { measure: query.measure, tag_values: query.tagValues, scope };

  const compareRequest: CompareRequest | undefined =
    period === undefined || comparison === null
      ? undefined
      : { ...base, period_a: comparison, period_b: period, dimension: query.by, top_n: TABLE_ROWS };
  const breakdownRequest: BreakdownRequest | undefined =
    period === undefined ? undefined : { ...base, period, dimension: query.by, top_n: TABLE_ROWS };
  const compare = useAnalytics('compare', api.compare, compareRequest, true);
  const shownDays = compare.data === undefined ? undefined : { a: dataDays(compare.data.period_a.period, coverage), b: dataDays(compare.data.period_b.period, coverage) };
  const changesComparable = shownDays === undefined || comparable(shownDays.a, shownDays.b);
  const sparkRequest: TrendRequest | undefined =
    period === undefined ? undefined : { ...base, period, grain: query.grain, dimension: query.by, top_n: SPARK_SERIES };
  const splitRequest: ContributorsRequest | undefined =
    compareRequest === undefined || (!columns.usage && !columns.price)
      ? undefined
      : { ...base, period_a: compareRequest.period_a, period_b: compareRequest.period_b, dimension: query.by, limit: SPLIT_LIMIT };

  const breakdown = useAnalytics('breakdown', api.breakdown, breakdownRequest, true);
  const spark = useAnalytics('trend', api.trend, sparkRequest, true);
  const splits = useAnalytics('contributors', api.contributors, splitRequest, true);

  const setQuery = (next: ExploreQuery) => {
    go(href('/explore', exploreSearch(next)));
  };
  const table = compareRequest === undefined ? breakdown : compare;
  const slow = readsRecords(query, coverage) || compare.data?.reads_records === true || breakdown.data?.reads_records === true;
  // The notes come from the question and the coverage, so they change at once with the question and never
  // describe the previous answer. The change colors follow the answer on screen, which can still be the previous one.
  const days = period === undefined || comparison === null ? undefined : { a: dataDays(comparison, coverage), b: dataDays(period, coverage) };
  // The notes of the list cost come with the answer, in the room of the notes, so the measure switch keeps its size.
  const listNote =
    period === undefined
      ? undefined
      : listCostNote(
          comparison === null
            ? (breakdown.data?.groups ?? []).map((group) => ({ missing: group.missing_list_cost, period: format.period(period) }))
            : (compare.data?.groups ?? []).flatMap((group) => [
                { missing: group.missing_list_cost_b, period: format.period(period) },
                { missing: group.missing_list_cost_a, period: format.period(comparison) },
              ]),
          t,
          format,
        );
  const notes = [
    rejected ? t('explore.badPeriod') : undefined,
    dropped.length === 0 ? undefined : t('explore.badParts', { parts: format.list(dropped.map((part) => t(PART_NAMES[part]))) }),
    period === undefined || !isPeriodPreset(query.period) ? undefined : t('explore.resolved', { period: format.period(period) }),
    period === undefined ? undefined : partialNote(period, format.period(period), coverage, t),
    comparison === null ? undefined : partialNote(comparison, format.period(comparison), coverage, t),
    days === undefined || comparable(days.a, days.b) ? undefined : notComparableNote(days.a, days.b, t),
    period === undefined
      ? undefined
      : ((comparison === null ? undefined : accountTotalsNote(compare.data?.totals_accounts, { earlier: format.period(comparison), later: format.period(period) }, t)) ??
        totalsNote(coverage, comparison === null ? [period] : [period, comparison], t)),
    listNote,
  ].filter((note) => note !== undefined);
  const stale = table.isPlaceholderData;

  const groups = mainCurrencyFirst<{ currency: string; cost_kind: CostKind }>(
    (compareRequest === undefined ? breakdown.data?.groups : compare.data?.groups) ?? [],
    coverage,
  );
  const currencies = [...new Set(groups.map((group) => group.currency))];
  const noData = noDataBucket(coverage, query.filters);

  return (
    <div className="page">
      <h1 className="sr-only">{t('explore.title')}</h1>
      <div className={styles.top}>
        <QuerySentence query={query} coverage={coverage} period={period} onChange={setQuery} />
        <SavedViews query={query} />
      </div>
      {slow ? <p className="small-note">{t('explore.slow')}</p> : null}
      <div className={styles.lead}>
        {/* The notes have a fixed room, also when they are empty, so a new period never moves the page. */}
        <p className={cx('small-note', styles.notes, query.measure === 'list' && styles.listNotes)}>{notes.join(' ')}</p>
        <div className={styles.toolbar}>
          <Breadcrumbs query={query} />
          {compareRequest !== undefined ? (
            <ColumnMenu
              columns={columns}
              onChange={(next) => {
                setQuery({ ...query, columns: next });
              }}
            />
          ) : null}
        </div>
        {/* The screen knows the workspace currencies before the answer, so this line never moves the page when the answer comes. */}
        {coverage.currencies.length > 1 ? (
          <p className="small-note">
            {t('overview.currencyNote', { currencies: format.list(coverage.currencies.slice(1).map((item) => item.currency)) })}
          </p>
        ) : null}
      </div>
      {table.isPending && period !== undefined && table.fetchStatus !== 'idle' ? <p>{t('common.loading')}</p> : null}
      {table.isError ? <ProblemNote error={table.error} /> : null}
      {table.data !== undefined && groups.length === 0 ? <p>{t('explore.empty')}</p> : null}
      {period === undefined
        ? null
        : groups.map((group) => {
            const compareGroup = compare.data?.groups.find(sameGroup(group));
            const breakdownGroup = breakdown.data?.groups.find(sameGroup(group));
            const rows = orderedRows(
              tableRows(
                compareRequest === undefined ? undefined : compareGroup,
                breakdownGroup,
                spark.data?.groups.find(sameGroup(group)),
                splits.data?.groups.find(sameGroup(group)),
              ),
              changesComparable,
            );
            const title =
              group.cost_kind === 'actual'
                ? group.currency
                : t('explore.groupTitle', { currency: group.currency, kind: t(COST_KIND_LABELS[group.cost_kind]) });
            return (
              <section key={groupKey(group)} className={cx('section', stale && styles.stale)} aria-label={title} aria-busy={stale}>
                {groups.length > 1 ? <h2 className="section-heading">{title}</h2> : null}
                <ExploreChart
                  query={query}
                  period={period}
                  compared={comparison !== null}
                  costGroup={group}
                  values={chartValues(rows, CHART_SERIES)}
                  dataEnd={coverage.data_end_date}
                  noData={noData}
                  stale={table.isPlaceholderData}
                />
                <ExploreTable
                  query={query}
                  costKind={group.cost_kind}
                  rows={rows}
                  period={period}
                  comparison={comparison}
                  columns={columns}
                  queryRef={table.data?.query_ref ?? null}
                  comparable={changesComparable}
                  dataEnd={coverage.data_end_date}
                />
              </section>
            );
          })}
      {/* It comes with the first answer, so it never moves down when the table arrives. */}
      {period === undefined || table.data === undefined ? null : <ExploreActions query={query} period={period} hasRecords={groups.length > 0 && !stale} currencies={currencies} />}
    </div>
  );
}

function orderedRows(rows: ExploreRow[], changesComparable: boolean): ExploreRow[] {
  return changesComparable ? rows : byDailyChange(rows);
}

function seriesId(series: TrendSeries, index: number): string {
  return series.key === undefined ? String(index) : `${series.key.kind}:${series.key.value ?? ''}`;
}

interface ExploreChartProps {
  query: ExploreQuery;
  period: Period;
  compared: boolean;
  costGroup: { currency: string; cost_kind: CostKind };
  // The values at the top of the table of this group. The chart shows them, so its "Other" is the rest of this group.
  values: string[];
  dataEnd: string | undefined;
  noData: (point: TrendPoint) => boolean;
  // True while the table loads a new answer. Its top values are still those of the old answer.
  stale: boolean;
}

// Each currency and cost kind has its own chart query with the top values of its own table. Thus a value that
// moves the most never hides in the grey "Other" of the chart.
function ExploreChart({ costGroup, dataEnd, noData, stale, ...asked }: ExploreChartProps) {
  const t = useT();
  const format = useFormat();
  // The chart keeps its question while the table loads, so it never asks for the old top values of a new question.
  const [held, setHeld] = useState(asked);
  if (!stale && JSON.stringify(held) !== JSON.stringify(asked)) setHeld(asked);
  const { query, period, compared, values } = held;
  const scope = { ...toScope(query.filters, [costGroup.cost_kind]), currencies: [costGroup.currency] };
  const request: TrendRequest = {
    measure: query.measure,
    tag_values: query.tagValues,
    scope,
    period,
    grain: query.grain,
    dimension: query.by,
    top_n: CHART_SERIES,
    ...(values.length > 0 ? { values } : {}),
  };
  const chart = useAnalytics('trend', api.trend, request, true);
  if (chart.isError) return <ProblemNote error={chart.error} />;
  const group = chart.data?.groups.find(sameGroup(costGroup));
  if (group === undefined) return chart.data === undefined ? <div className={styles.chartLoading} aria-hidden="true" /> : null;
  const queryRef = chart.data?.query_ref ?? null;
  // The buckets after the data end date have no data yet, so the axis ends with the data.
  const series = group.series.map((item, index) => ({ ...item, id: seriesId(item, index), points: untilDataEnd(item.points, dataEnd) }));
  const keys = new Map(series.map((item) => [item.id, item.key]));
  const shown = group.series.flatMap((item) => (item.key === undefined ? [] : [item.key]));
  const only = series.length === 1 ? series[0] : undefined;
  // A single series has no legend, so the caption names its value.
  const caption =
    only?.key?.kind === 'value'
      ? t('explore.chartCaptionOne', { value: keyLabel(query.by, only.key, t) })
      : t('explore.chartCaption', { dimension: dimensionName(query.by, t) });
  return (
    <div className={cx(chart.isPlaceholderData && styles.stale)} aria-busy={chart.isPlaceholderData}>
      <TrendChart
        caption={caption}
        // The line stays, empty, with no comparison, so a new comparison does not move the chart.
        note={compared ? t('explore.chartCurrentOnly', { period: format.period(period) }) : ''}
        summary={t('explore.chartSummary', { count: series.length })}
        costKind={group.cost_kind}
        grain={query.grain}
        series={series.map((item) => ({
          id: item.id,
          label: item.key === undefined ? t('explore.total') : keyLabel(query.by, item.key, t),
          points: item.points,
        }))}
        bucketLabel={bucketLabeler(query.grain, format)}
        noData={noData}
        records={(item, point) => {
          const key = keys.get(item.id);
          const bucket = { from: point.start, to: point.end };
          const recordsScope = seriesScope(query, key, shown, group.cost_kind, point.amount);
          if (recordsScope === undefined) return undefined;
          return {
            amount: point.amount,
            costKind: group.cost_kind,
            context: [item.label, format.period(bucket)],
            scope: recordsScope,
            periods: [bucket],
            measure: query.measure,
            tagValues: query.tagValues,
            ref: queryRef,
          };
        }}
      />
    </div>
  );
}

// The records of one series: its value, the "other" values, or all values when the chart has no dimension.
function seriesScope(query: ExploreQuery, key: DimensionKey | undefined, shown: DimensionKey[], costKind: CostKind, amount: Money): Scope | undefined {
  if (key === undefined) return recordsScope(query.filters, costKind, amount);
  if (key.kind === 'other') return otherScope(query.filters, query.by, shown, costKind, amount);
  const filter = filterForKey(query.by, key);
  return filter === undefined ? undefined : recordsScope(withFilter(query.filters, filter), costKind, amount);
}

// It follows the notes of the periods. Those already say when the current period is not over yet.
function notComparableNote(a: DataDays, b: DataDays, t: Translate): string {
  return a.withData * b.total < b.withData * a.total
    ? t('explore.notComparable.previous', { days: a.withData, total: a.total })
    : t('explore.notComparable.current');
}

function ColumnMenu({ columns, onChange }: { columns: OptionalColumns; onChange: (columns: OptionalColumns) => void }) {
  const t = useT();
  const options = [
    { key: 'dailyAverage', label: t('explore.table.dailyAverage') },
    { key: 'usage', label: t('explore.table.usage') },
    { key: 'price', label: t('explore.table.price') },
  ] as const;
  return (
    <Menu label={t('explore.columns')}>
      {options.map((option) => (
        <label key={option.key} className={styles.check}>
          <input
            type="checkbox"
            checked={columns[option.key]}
            onChange={(event) => {
              onChange({ ...columns, [option.key]: event.target.checked });
            }}
          />
          {option.label}
        </label>
      ))}
    </Menu>
  );
}
