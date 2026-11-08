import { api } from '../../api/endpoints.ts';
import { useAnalytics } from '../../api/queries.ts';
import type { FindingDetail, MetricDailyRequest, MetricDailyResponse, Money, TrendPoint, TrendRequest, TrendResponse } from '../../api/types.ts';
import { chartNumber } from '../../charts/chartNumber.ts';
import { MetricChart, type MetricLine } from '../../charts/MetricChart.tsx';
import { TrendChart } from '../../charts/TrendChart.tsx';
import { QueryStatus } from '../../components/ProblemNote.tsx';
import { decimalSign } from '../../format/decimal.ts';
import { useFormat } from '../../format/useFormat.ts';
import { keyLabel } from '../../i18n/labels.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import type { RecordsTarget } from '../../state/records.ts';
import { pickGroup } from '../overview/model.ts';
import { chartMark, metricDailyRequestOf, trendRequestOf } from './evidence.ts';
import styles from './FindingDetail.module.css';

// The trend of the observation, with the evidence of the finding marked by the highlighter and its evidence number.
// An optimization finding shows its main metric by day instead.
export function FindingChart({ finding }: { finding: FindingDetail }) {
  const metric = metricDailyRequestOf(finding.observation.chart);
  if (metric !== undefined) return <MetricFindingChart finding={finding} request={metric} />;
  return <CostChart finding={finding} />;
}

function CostChart({ finding }: { finding: FindingDetail }) {
  const request = trendRequestOf(finding.observation.chart);
  const trend = useAnalytics('trend', api.trend, request);
  if (request === undefined) return null;
  // The loading line keeps the height of a chart, so the facts below do not move when the chart comes in.
  if (trend.data === undefined) {
    return (
      <div className={styles.chartLoading}>
        <QueryStatus query={trend} />
      </div>
    );
  }
  return <Chart finding={finding} request={request} response={trend.data} />;
}

const STORED_SIZE = 'storage_used_bytes';

// The lines of the chart (section 13.5.6). A gauge shows its daily p95 and maximum, and the stored size, a level,
// shows the size of each day. A count shows its total of each day, and the idle GPU rule its idle share.
function metricLines(response: MetricDailyResponse, metric: string, t: Translate): MetricLine[] {
  const number = (value: number | string | undefined) => (value === undefined ? 0 : typeof value === 'number' ? value : chartNumber(value));
  if (response.kind === 'total') return [{ label: t('metricChart.total'), value: (point) => number(point.total) }];
  if (response.kind === 'idle_share') return [{ label: t('metricChart.idleShare'), value: (point) => number(point.idle_share) }];
  if (metric === STORED_SIZE) return [{ label: t('metricChart.storedSize'), value: (point) => number(point.average) }];
  return [
    { label: t('metricChart.p95'), value: (point) => number(point.p95) },
    { label: t('metricChart.max'), value: (point) => number(point.max) },
  ];
}

function MetricFindingChart({ finding, request }: { finding: FindingDetail; request: MetricDailyRequest }) {
  const t = useT();
  const format = useFormat();
  const daily = useAnalytics('metric-daily', api.metricDaily, request);
  // The loading line keeps the height of a chart, so the facts below do not move when the chart comes in.
  if (daily.data === undefined) {
    return (
      <div className={styles.chartLoading}>
        <QueryStatus query={daily} />
      </div>
    );
  }
  const caption = t('metricChart.caption', { metric: request.metric, kind: daily.data.kind });
  if (daily.data.points.length === 0) {
    return (
      <div className={styles.chartLoading}>
        <p>{caption}</p>
        <p>{t('metricChart.empty')}</p>
      </div>
    );
  }
  const unit = daily.data.unit;
  const lines = metricLines(daily.data, request.metric, t);
  const limitValue = finding.observation.chart_limit?.number;
  const limit = limitValue === undefined ? undefined : chartNumber(limitValue);
  const shows = format.list(lines.map((line) => line.label.toLowerCase()));
  return (
    <div className={styles.chartLoading}>
      <MetricChart
        caption={caption}
        summary={
          limitValue === undefined
            ? t('metricChart.summary', { lines: shows })
            : t('metricChart.summaryLimit', { lines: shows, metric: request.metric, value: format.metricValue(limitValue, unit, false, request.metric) })
        }
        points={daily.data.points}
        lines={lines}
        limit={limit}
        unit={unit}
        metric={request.metric}
      />
    </div>
  );
}

// The usual cost of one bucket. A baseline of zero lies on the axis, so it needs no line.
function baselineOf(finding: FindingDetail, currency: string): Money | undefined {
  const money = finding.observation.chart_baseline;
  if (money === undefined || money.currency !== currency || decimalSign(money.amount) === 0) return undefined;
  return money;
}

interface ChartProps {
  finding: FindingDetail;
  request: TrendRequest;
  response: TrendResponse;
}

function Chart({ finding, request, response }: ChartProps) {
  const t = useT();
  const format = useFormat();
  const group = pickGroup(response.groups, finding.impact.currency);
  if (group === undefined) return null;
  const mark = chartMark(finding.evidence, finding.observation.period, request.period);
  const baseline = baselineOf(finding, group.currency);
  const markText = t('finding.chartSummary', { mark: mark.label, period: format.period(mark.period) });
  const total = group.series.length === 1 && group.series[0]?.key === undefined;
  const bucketLabel = (point: TrendPoint) => (request.grain === 'month' ? format.monthYear(point.start) : format.date(point.start));
  return (
    <TrendChart
      caption={t('finding.chart', { grain: request.grain })}
      summary={baseline === undefined ? markText : `${markText} ${t('finding.chartBaseline', { amount: format.money(baseline) })}`}
      costKind={group.cost_kind}
      grain={request.grain}
      series={group.series.map((series, index) => ({
        id: series.key === undefined ? String(index) : `${series.key.kind}:${series.key.value ?? ''}`,
        label: series.key === undefined || request.dimension === undefined ? t('finding.chartCost') : keyLabel(request.dimension, series.key, t),
        points: series.points,
      }))}
      bucketLabel={bucketLabel}
      // A series of one dimension value needs a filter that the chart query does not have, so only a total links to records.
      records={(_, point): RecordsTarget | undefined =>
        !total
          ? undefined
          : {
              amount: point.amount,
              costKind: group.cost_kind,
              context: [format.serverText(finding.title), format.period({ from: point.start, to: point.end })],
              scope: { ...(request.scope ?? {}), currencies: [group.currency], cost_kinds: [group.cost_kind] },
              periods: [{ from: point.start, to: point.end }],
              measure: request.measure,
              tagValues: request.tag_values,
              ref: finding.observation.chart ?? null,
            }
      }
      mark={mark}
      baseline={baseline}
    />
  );
}
