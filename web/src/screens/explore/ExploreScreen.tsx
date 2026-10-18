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
  QueryRef,
  Scope,
  TrendGroup,
  TrendPoint,
  TrendRequest,
  TrendSeries,
} from '../../api/types.ts';
import { TrendChart } from '../../charts/TrendChart.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { listCostNote } from '../../components/listCostNote.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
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
import { comparable, dataDays, partialNote, type DataDays } from './partialNote.ts';
import { QuerySentence } from './QuerySentence.tsx';
import { SavedViews } from './SavedViews.tsx';
import { byDailyChange, chartValues, tableRows } from './tableRows.ts';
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
  return <ExploreView coverage={coverage.data} query={query} rawPeriod={firstValue(search, 'period')} dropped={droppedParts(search, query)} />;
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
// and a note, so a bad link never shows an empty or invented period without a word.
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
  // With a comparison, the chart shows the values at the top of the table, so a value that moves the most
  // never hides in the grey "Other" of the chart. It waits for the comparison to know them.
  // One request serves the charts of all groups, so with several currencies or cost kinds the charts keep their own top values.
  const compareGroups = compare.data?.groups;
  const onlyGroup = compareGroups?.length === 1 ? compareGroups[0] : undefined;
  const topValues =
    compareRequest === undefined || (compareGroups !== undefined && onlyGroup === undefined)
      ? []
      : onlyGroup === undefined
        ? undefined
        : chartValues(orderedRows(tableRows(onlyGroup, undefined, undefined, undefined), changesComparable), CHART_SERIES);
  const chartRequest: TrendRequest | undefined =
    period === undefined || topValues === undefined
      ? undefined
      : { ...base, period, grain: query.grain, dimension: query.by, top_n: CHART_SERIES, ...(topValues.length > 0 ? { values: topValues } : {}) };
  const sparkRequest: TrendRequest | undefined =
    period === undefined ? undefined : { ...base, period, grain: query.grain, dimension: query.by, top_n: SPARK_SERIES };
  const splitRequest: ContributorsRequest | undefined =
    compareRequest === undefined || (!columns.usage && !columns.price)
      ? undefined
      : { ...base, period_a: compareRequest.period_a, period_b: compareRequest.period_b, dimension: query.by, limit: SPLIT_LIMIT };

  const breakdown = useAnalytics('breakdown', api.breakdown, breakdownRequest, true);
  const chart = useAnalytics('trend', api.trend, chartRequest, true);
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
    listNote,
  ].filter((note) => note !== undefined);
  const stale = table.isPlaceholderData || chart.isPlaceholderData;

  const groups = mainCurrencyFirst<{ currency: string; cost_kind: CostKind }>(
    (compareRequest === undefined ? breakdown.data?.groups : compare.data?.groups) ?? [],
    coverage,
  );
  const currencies = [...new Set(groups.map((group) => group.currency))];

  return (
    <div className="page">
      <h1 className="sr-only">{t('explore.title')}</h1>
      <div className={styles.top}>
        <QuerySentence query={query} coverage={coverage} period={period} onChange={setQuery} />
        <SavedViews query={query} />
      </div>
      {slow ? <p className="small-note">{t('explore.slow')}</p> : null}
      {/* One line of notes with a fixed room, also when it is empty, so a new period never moves the page. */}
      <p className={cx('small-note', styles.notes)}>{notes.join(' ')}</p>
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
      {table.isPending && period !== undefined && table.fetchStatus !== 'idle' ? <p>{t('common.loading')}</p> : null}
      {table.isError ? <ProblemNote error={table.error} /> : null}
      {chart.isError ? <ProblemNote error={chart.error} /> : null}
      {table.data !== undefined && groups.length === 0 ? <p>{t('explore.empty')}</p> : null}
      {currencies.length > 1 ? (
        <p className="small-note">
          {t('overview.currencyNote', { currencies: format.list(currencies.slice(1)) })}
        </p>
      ) : null}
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
            const chartGroup = chart.data?.groups.find(sameGroup(group));
            const title =
              group.cost_kind === 'actual'
                ? group.currency
                : t('explore.groupTitle', { currency: group.currency, kind: t(COST_KIND_LABELS[group.cost_kind]) });
            return (
              <section key={groupKey(group)} className={cx('section', stale && styles.stale)} aria-label={title} aria-busy={stale}>
                {groups.length > 1 ? <h2 className="section-heading">{title}</h2> : null}
                {chartGroup === undefined ? (
                  chart.data === undefined && !chart.isError ? <div className={styles.chartLoading} aria-hidden="true" /> : null
                ) : (
                  <ExploreChart
                    query={query}
                    period={period}
                    compared={comparison !== null}
                    group={chartGroup}
                    queryRef={chart.data?.query_ref ?? null}
                  />
                )}
                <ExploreTable
                  query={query}
                  costKind={group.cost_kind}
                  rows={rows}
                  period={period}
                  comparison={comparison}
                  columns={columns}
                  queryRef={table.data?.query_ref ?? null}
                  comparable={changesComparable}
                />
              </section>
            );
          })}
      {/* It comes with the first answer, so it never moves down when the table arrives. */}
      {period === undefined || table.data === undefined ? null : <ExploreActions query={query} period={period} hasRecords={groups.length > 0 && !stale} />}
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
  group: TrendGroup;
  queryRef: QueryRef | null;
}

function ExploreChart({ query, period, compared, group, queryRef }: ExploreChartProps) {
  const t = useT();
  const format = useFormat();
  const keys = new Map(group.series.map((series, index) => [seriesId(series, index), series.key]));
  const shown = group.series.flatMap((series) => (series.key === undefined ? [] : [series.key]));
  return (
    <TrendChart
      caption={t('explore.chartCaption', { dimension: dimensionName(query.by, t) })}
      note={compared ? t('explore.chartCurrentOnly', { period: format.period(period) }) : undefined}
      summary={t('explore.chartSummary', { count: group.series.length })}
      costKind={group.cost_kind}
      grain={query.grain}
      series={group.series.map((series, index) => ({
        id: seriesId(series, index),
        label: series.key === undefined ? t('explore.total') : keyLabel(query.by, series.key, t),
        points: series.points,
      }))}
      bucketLabel={bucketLabeler(query.grain, format)}
      records={(series, point) => {
        const key = keys.get(series.id);
        const bucket = { from: point.start, to: point.end };
        const scope = seriesScope(query, key, shown, group.cost_kind, point.amount);
        if (scope === undefined) return undefined;
        return {
          amount: point.amount,
          costKind: group.cost_kind,
          context: [series.label, format.period(bucket)],
          scope,
          periods: [bucket],
          measure: query.measure,
          tagValues: query.tagValues,
          ref: queryRef,
        };
      }}
    />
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
