import { api } from '../../api/endpoints.ts';
import { useAnalytics } from '../../api/queries.ts';
import type { TrendRequest, TrendResponse } from '../../api/types.ts';
import { TrendChart } from '../../charts/TrendChart.tsx';
import { cx } from '../../components/cx.ts';
import { resolvePeriod } from '../../state/periods.ts';
import { useFormat } from '../../format/useFormat.ts';
import { useT } from '../../i18n/t.ts';
import { LoadingSlot } from './LoadingSlot.tsx';
import { pickGroup, recordsTarget, type OverviewState } from './model.ts';
import styles from './Overview.module.css';

const DAYS = 90;

// The same last 90 days as in Explore, which end at the reference date, then the provisional days with their mark.
export function DailyCost({ state }: { state: OverviewState }) {
  const end = state.coverage.data_end_date;
  const reference = state.coverage.reference_date ?? end;
  const request: TrendRequest | undefined =
    end === undefined || reference === undefined
      ? undefined
      : {
          period: {
            from: resolvePeriod('last-90-days', reference)?.from ?? reference,
            to: end,
          },
          grain: 'day',
          measure: state.measure,
          tag_values: 'as_charged',
          top_n: 6,
        };
  const trend = useAnalytics('trend', api.trend, request, true);
  if (request === undefined) return null;
  return (
    <section className={cx('section', trend.isPlaceholderData && styles.stale)}>
      <LoadingSlot query={trend} className={styles.dailyLoading} />
      {trend.data === undefined ? null : <DailyChart state={state} response={trend.data} />}
    </section>
  );
}

function DailyChart({ state, response }: { state: OverviewState; response: TrendResponse }) {
  const t = useT();
  const format = useFormat();
  const group = pickGroup(response.groups, state.currency);
  const series = group?.series[0];
  if (group === undefined || series === undefined) return <p>{t('overview.noDaily')}</p>;
  const provisional = series.points.filter((point) => point.provisional).length;
  return (
    <TrendChart
      caption={provisional === 0 ? t('overview.daily', { days: DAYS }) : t('overview.dailyProvisional', { days: DAYS, count: provisional })}
      summary={t('overview.dailySummary', {
        days: series.points.length,
        provisional,
      })}
      costKind={group.cost_kind}
      grain="day"
      series={[{ id: 'total', label: t('overview.dailySeries'), points: series.points }]}
      bucketLabel={(point) => format.date(point.start)}
      records={(_, point) =>
        recordsTarget(
          state,
          point.amount,
          group.cost_kind,
          [t('records.context.total'), format.dateWithYear(point.start)],
          [{ from: point.start, to: point.end }],
          [],
          response.query_ref,
        )
      }
    />
  );
}
