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
  QueryRef,
  Scope,
  TrendGroup,
  TrendPoint,
  TrendRequest,
  TrendSeries,
} from '../../api/types.ts';
import { TrendChart } from '../../charts/TrendChart.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { COST_KIND_LABELS, dimensionName, keyLabel } from '../../i18n/labels.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { tagKeyOf } from '../../state/dimensions.ts';
import {
  exploreSearch,
  filterForKey,
  parseExploreQuery,
  toScope,
  withFilter,
  type ExploreQuery,
  type OptionalColumns,
} from '../../state/exploreQuery.ts';
import { resolveComparison, resolvePeriod } from '../../state/periods.ts';
import { recordsScope } from '../../state/records.ts';
import { href, useGo, useRawSearch } from '../../state/url.ts';
import { Breadcrumbs } from './Breadcrumbs.tsx';
import { Menu } from './Menu.tsx';
import styles from './Explore.module.css';
import { ExploreActions } from './ExploreActions.tsx';
import { ExploreTable } from './ExploreTable.tsx';
import { mainCurrencyFirst } from './groups.ts';
import { otherScope } from './otherScope.ts';
import { comparable, dataDays, partialNote, type DataDays } from './partialNote.ts';
import { QuerySentence } from './QuerySentence.tsx';
import { SavedViews } from './SavedViews.tsx';
import { tableRows } from './tableRows.ts';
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
  return <ExploreView coverage={coverage.data} query={query} />;
}

function EmptyExplore() {
  const t = useT();
  return (
    <div className="page">
      <h1 className="sr-only">{t('explore.title')}</h1>
      <p>
        {t('explore.noData')} <AppLink href="/import">{t('explore.importFile')}</AppLink>
      </p>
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

function ExploreView({ coverage, query }: { coverage: Coverage; query: ExploreQuery }) {
  const t = useT();
  const format = useFormat();
  const go = useGo();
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
  const chartRequest: TrendRequest | undefined =
    period === undefined ? undefined : { ...base, period, grain: query.grain, dimension: query.by, top_n: CHART_SERIES };
  const sparkRequest: TrendRequest | undefined =
    period === undefined ? undefined : { ...base, period, grain: query.grain, dimension: query.by, top_n: SPARK_SERIES };
  const splitRequest: ContributorsRequest | undefined =
    compareRequest === undefined || (!columns.usage && !columns.price)
      ? undefined
      : { ...base, period_a: compareRequest.period_a, period_b: compareRequest.period_b, dimension: query.by, limit: SPLIT_LIMIT };

  const compare = useAnalytics('compare', api.compare, compareRequest, true);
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
  const shownCompare = compareRequest === undefined ? undefined : compare.data;
  const shownDays = shownCompare === undefined ? undefined : { a: dataDays(shownCompare.period_a.period, coverage), b: dataDays(shownCompare.period_b.period, coverage) };
  const changesComparable = shownDays === undefined || comparable(shownDays.a, shownDays.b);
  const days = period === undefined || comparison === null ? undefined : { a: dataDays(comparison, coverage), b: dataDays(period, coverage) };
  const notes = [
    period === undefined ? undefined : partialNote(period, format.period(period), coverage, t),
    comparison === null ? undefined : partialNote(comparison, format.period(comparison), coverage, t),
    days === undefined || comparable(days.a, days.b) ? undefined : notComparableNote(days.a, days.b, t),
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
        <SavedViews />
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
            const rows = tableRows(
              compareRequest === undefined ? undefined : compareGroup,
              breakdownGroup,
              spark.data?.groups.find(sameGroup(group)),
              splits.data?.groups.find(sameGroup(group)),
            );
            const chartGroup = chart.data?.groups.find(sameGroup(group));
            const title =
              group.cost_kind === 'actual'
                ? group.currency
                : t('explore.groupTitle', { currency: group.currency, kind: t(COST_KIND_LABELS[group.cost_kind]) });
            return (
              <section key={groupKey(group)} className={cx('section', stale && styles.stale)} aria-label={title} aria-busy={stale}>
                {groups.length > 1 ? <h2 className="section-heading">{title}</h2> : null}
                {chartGroup === undefined ? null : (
                  <ExploreChart query={query} group={chartGroup} queryRef={chart.data?.query_ref ?? null} />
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
      {period === undefined ? null : <ExploreActions query={query} period={period} hasRecords={groups.length > 0 && !stale} />}
    </div>
  );
}

function seriesId(series: TrendSeries, index: number): string {
  return series.key === undefined ? String(index) : `${series.key.kind}:${series.key.value ?? ''}`;
}

function ExploreChart({ query, group, queryRef }: { query: ExploreQuery; group: TrendGroup; queryRef: QueryRef | null }) {
  const t = useT();
  const format = useFormat();
  const keys = new Map(group.series.map((series, index) => [seriesId(series, index), series.key]));
  const shown = group.series.flatMap((series) => (series.key === undefined ? [] : [series.key]));
  return (
    <TrendChart
      caption={t('explore.chartCaption', { dimension: dimensionName(query.by, t) })}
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
