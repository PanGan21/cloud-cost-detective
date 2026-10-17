import { useEffect, useId, useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { useAnalytics, useCoverage, useFindings } from '../../api/queries.ts';
import type {
  CompareRequest,
  CompareResponse,
  ContributorsRequest,
  ContributorsResponse,
  Coverage,
  FindingSummary,
  Measure,
  Money,
  Period,
  SummaryRequest,
  SummaryResponse,
} from '../../api/types.ts';
import { BridgeChart, type BridgeRow } from '../../charts/BridgeChart.tsx';
import { Amount } from '../../components/Amount.tsx';
import { MeasureSwitch } from '../../components/MeasureSwitch.tsx';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { decimalSign } from '../../format/decimal.ts';
import { isWholeMonth, monthsBetween, parseIsoDate } from '../../format/dates.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { keyLabel, restLabel } from '../../i18n/labels.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT, type Translate } from '../../i18n/t.ts';
import { filterForKey, MEASURES } from '../../state/exploreQuery.ts';
import { lastFullMonth, monthToken, parseMonth, previousPeriod } from '../../state/periods.ts';
import { clearReveal, isRevealPending } from '../../state/reveal.ts';
import { firstValue, href, useGo, usePathname, useRawSearch, withParam, type RawSearch } from '../../state/url.ts';
import { findingHref } from '../findings/findingText.ts';
import { AnswerSentence } from './AnswerSentence.tsx';
import { DailyCost } from './DailyCost.tsx';
import { LoadingSlot } from './LoadingSlot.tsx';
import { explainingFinding, exploreHref, pickGroup, recordsTarget, type OverviewState } from './model.ts';
import styles from './Overview.module.css';
import { cx } from '../../components/cx.ts';
import { OtherCurrencies } from './OtherCurrencies.tsx';
import { WhatNext } from './WhatNext.tsx';
import { WhereMoneyGoes } from './WhereMoneyGoes.tsx';

const BRIDGE_DIMENSION = 'service';
const BRIDGE_LIMIT = 5;
// The API maximum: the bridge marks the contributor of any open finding, not only the top ones.
const FINDINGS_LIMIT = 500;

function periodName(period: Period, other: Period, format: Formatters): string {
  if (!isWholeMonth(period)) return format.period(period);
  const sameYear = parseIsoDate(period.from).getUTCFullYear() === parseIsoDate(other.from).getUTCFullYear();
  return sameYear ? format.month(period.from) : format.monthYear(period.from);
}

function overviewState(coverage: Coverage, search: RawSearch, format: Formatters): OverviewState | undefined {
  const referenceDate = coverage.reference_date ?? coverage.data_end_date;
  if (referenceDate === undefined) return undefined;
  const period = parseMonth(firstValue(search, 'period') ?? '') ?? lastFullMonth(referenceDate);
  const comparison = parseMonth(firstValue(search, 'compare') ?? '') ?? previousPeriod(period);
  const currencies = coverage.currencies.map((item) => item.currency);
  const requested = firstValue(search, 'currency');
  const currency = requested !== undefined && currencies.includes(requested) ? requested : (currencies[0] ?? '');
  return {
    coverage,
    period,
    comparison,
    measure: MEASURES.find((measure) => measure === firstValue(search, 'measure')) ?? 'effective',
    currency,
    names: { current: periodName(period, comparison, format), previous: periodName(comparison, period, format) },
  };
}

export function Overview() {
  const t = useT();
  const format = useFormat();
  const coverage = useCoverage();
  const search = useRawSearch();
  if (coverage.isPending) return <p className="page">{t('common.loading')}</p>;
  if (coverage.isError) {
    return (
      <div className="page">
        <ProblemNote error={coverage.error} />
      </div>
    );
  }
  const state = overviewState(coverage.data, search, format);
  if (state === undefined) {
    return (
      <div className="page">
        <p>{t('overview.noData')}</p>
      </div>
    );
  }
  return <OverviewPage state={state} search={search} />;
}

function OverviewPage({ state, search }: { state: OverviewState; search: RawSearch }) {
  const t = useT();
  const go = useGo();
  const pathname = usePathname();
  const set = (key: string, value: string) => {
    go(href(pathname, withParam(search, key, value)));
  };

  const compareRequest: CompareRequest = {
    period_a: state.comparison,
    period_b: state.period,
    measure: state.measure,
    tag_values: 'as_charged',
    top_n: 10,
  };
  const contributorsRequest: ContributorsRequest = {
    period_a: state.comparison,
    period_b: state.period,
    measure: state.measure,
    tag_values: 'as_charged',
    dimension: BRIDGE_DIMENSION,
    limit: BRIDGE_LIMIT,
  };
  const summaryRequest: SummaryRequest = { period: state.period, measure: state.measure, tag_values: 'as_charged' };
  const compare = useAnalytics('compare', api.compare, compareRequest, true);
  const contributors = useAnalytics('contributors', api.contributors, contributorsRequest, true);
  const summary = useAnalytics('summary', api.summary, summaryRequest, true);
  const findings = useFindings({ status: 'open', currency: state.currency, limit: FINDINGS_LIMIT });
  // The answer sentence reads the comparison and the contributors, so either one loading dims it.
  const answerStale = compare.isPlaceholderData || contributors.isPlaceholderData;
  const bridgeStale = contributors.isPlaceholderData || summary.isPlaceholderData;
  const months = state.coverage.first_date === undefined || state.coverage.data_end_date === undefined ? [] : monthsBetween(state.coverage.first_date, state.coverage.data_end_date);

  return (
    <div className="page">
      <OverviewControls
        state={state}
        months={months}
        onPeriod={(token) => {
          // A new period compares with the month before it again.
          go(href(pathname, withParam(withParam(search, 'period', token), 'compare', undefined)));
        }}
        onCompare={(token) => {
          set('compare', token);
        }}
        onMeasure={(measure) => {
          set('measure', measure);
        }}
      />

      {compare.data === undefined ? <h1 className="sr-only">{t('nav.overview')}</h1> : null}
      {/* While a changed question loads, the previous answer stays, dimmed, so the page keeps its height. */}
      <div className={cx(answerStale && styles.stale)} aria-busy={answerStale}>
        <LoadingSlot query={compare} className={styles.answerLoading} />
        {compare.data === undefined ? null : (
          <OverviewAnswer state={state} compare={compare.data} contributors={contributors.data} />
        )}
      </div>

      <section className={cx(styles.bridge, bridgeStale && styles.stale)} aria-busy={bridgeStale}>
        <LoadingSlot query={contributors} className={styles.bridgeLoading} />
        {/* With no data in the earlier period, a bridge from zero explains nothing. The answer asks for an import. */}
        {contributors.data === undefined || contributors.data.period_a.days_with_data === 0 ? null : (
          <>
            <OverviewBridge state={state} response={contributors.data} findings={findings.isPlaceholderData ? [] : (findings.data?.findings ?? [])} />
            <BridgeTotalsNote state={state} response={contributors.data} />
          </>
        )}
        {summary.isError ? <ProblemNote error={summary.error} /> : null}
        {summary.data === undefined ? null : <CreditsLine state={state} response={summary.data} />}
      </section>

      <WhatNext currency={state.currency} query={findings} />
      <WhereMoneyGoes state={state} />
      <DailyCost state={state} />
      <OtherCurrencies state={state} groups={summary.data?.groups ?? []} queryRef={summary.data?.query_ref ?? null} search={search} />
    </div>
  );
}

interface ControlsProps {
  state: OverviewState;
  months: Period[];
  onPeriod: (token: string) => void;
  onCompare: (token: string) => void;
  onMeasure: (measure: Measure) => void;
}

function monthOptions(months: Period[], selected: Period): Period[] {
  return months.some((month) => month.from === selected.from) ? months : [selected, ...months];
}

function OverviewControls({ state, months, onPeriod, onCompare, onMeasure }: ControlsProps) {
  const t = useT();
  const format = useFormat();
  const periodId = useId();
  const compareId = useId();
  const earlier = months.filter((month) => month.from < state.period.from);
  return (
    <div className={styles.controls}>
      <div className={styles.periods}>
        <label htmlFor={periodId} className="sr-only">
          {t('overview.period')}
        </label>
        <select
          id={periodId}
          className="select"
          value={monthToken(state.period)}
          onChange={(event) => {
            onPeriod(event.target.value);
          }}
        >
          {monthOptions(months, state.period).map((month) => (
            <option key={month.from} value={monthToken(month)}>
              {format.monthYear(month.from)}
            </option>
          ))}
        </select>
        <label htmlFor={compareId}>{t('overview.comparedWith')}</label>
        <select
          id={compareId}
          className="select"
          value={monthToken(state.comparison)}
          onChange={(event) => {
            onCompare(event.target.value);
          }}
        >
          {monthOptions(earlier, state.comparison).map((month) => (
            <option key={month.from} value={monthToken(month)}>
              {format.monthYear(month.from)}
            </option>
          ))}
        </select>
      </div>
      <MeasureSwitch value={state.measure} onChange={onMeasure} effectiveMissing={state.coverage.effective_cost_missing} />
    </div>
  );
}

function OverviewAnswer({ state, compare, contributors }: { state: OverviewState; compare: CompareResponse; contributors: ContributorsResponse | undefined }) {
  const t = useT();
  const format = useFormat();
  const group = pickGroup(compare.groups, state.currency);
  if (group === undefined) return <h1 className={styles.answerSentence}>{t('overview.noCost', { period: state.names.current })}</h1>;
  const changeContext = [t('records.context.change'), t('records.context.minus', { b: format.period(state.period), a: format.period(state.comparison) })];
  return (
    <AnswerSentence
      group={group}
      periodA={compare.period_a}
      periodB={compare.period_b}
      names={state.names}
      currentIsMonth={isWholeMonth(state.period)}
      contributors={contributors === undefined ? undefined : pickGroup(contributors.groups, state.currency)}
      records={{
        total: recordsTarget(state, group.total.b, group.cost_kind, [t('records.context.total'), format.period(state.period)], [state.period], [], compare.query_ref),
        change: recordsTarget(state, group.total.change, group.cost_kind, changeContext, [state.period, state.comparison], [], compare.query_ref),
      }}
    />
  );
}

function bridgeRows(state: OverviewState, response: ContributorsResponse, findings: readonly FindingSummary[], t: Translate, format: Formatters): BridgeRow[] | undefined {
  const group = pickGroup(response.groups, state.currency);
  if (group === undefined) return undefined;
  const both = [state.period, state.comparison];
  const minus = t('records.context.minus', { b: format.period(state.period), a: format.period(state.comparison) });
  const rows: BridgeRow[] = [
    {
      id: 'start',
      type: 'total',
      label: state.names.previous,
      amount: group.total_a,
      costKind: group.cost_kind,
      records: recordsTarget(state, group.total_a, group.cost_kind, [t('records.context.total'), format.period(state.comparison)], [state.comparison], [], response.query_ref),
    },
  ];
  for (const contributor of group.contributors) {
    const name = keyLabel(contributor.dimension, contributor.key, t);
    const label =
      contributor.status === 'new'
        ? t('bridge.new', { name })
        : contributor.status === 'removed'
          ? t('bridge.removed', { name })
          : name;
    const filter = filterForKey(contributor.dimension, contributor.key);
    const filters = filter === undefined ? [] : [filter];
    const finding = filter === undefined ? undefined : explainingFinding(findings, filter, state.period);
    rows.push({
      id: `${contributor.dimension}:${contributor.key.kind}:${contributor.key.value ?? ''}`,
      type: 'change',
      label,
      amount: contributor.change,
      costKind: group.cost_kind,
      href: filter === undefined ? undefined : exploreHref(state, filters),
      records: filter === undefined ? undefined : recordsTarget(state, contributor.change, group.cost_kind, [name, minus], both, filters, response.query_ref),
      split: contributor.split,
      finding: finding === undefined ? undefined : { href: findingHref(finding.key), title: finding.title },
    });
  }
  if (group.rest !== undefined && group.rest.count > 0) {
    rows.push({
      id: 'rest',
      type: 'change',
      label: restLabel(response.dimension ?? BRIDGE_DIMENSION, group.rest.count, t),
      amount: group.rest.change,
      costKind: group.cost_kind,
    });
  }
  rows.push({
    id: 'end',
    type: 'total',
    label: state.names.current,
    amount: group.total_b,
    costKind: group.cost_kind,
    records: recordsTarget(state, group.total_b, group.cost_kind, [t('records.context.total'), format.period(state.period)], [state.period], [], response.query_ref),
  });
  return rows;
}

function OverviewBridge({ state, response, findings }: { state: OverviewState; response: ContributorsResponse; findings: readonly FindingSummary[] }) {
  const t = useT();
  const format = useFormat();
  const [reveal] = useState(isRevealPending);
  useEffect(() => {
    if (reveal) clearReveal();
  }, [reveal]);
  const rows = bridgeRows(state, response, findings, t, format);
  if (rows === undefined) return null;
  const first = rows[0];
  const last = rows[rows.length - 1];
  return (
    <BridgeChart
      caption={t('overview.bridge', state.names)}
      summary={
        first === undefined || last === undefined ? null : (
          <Msg
            id="overview.bridgeSummary"
            values={{
              from: <Amount money={first.amount} kind={first.costKind} />,
              to: <Amount money={last.amount} kind={last.costKind} />,
              count: rows.length - 2,
            }}
          />
        )
      }
      rows={rows}
      reveal={reveal}
    />
  );
}

// The answer compares daily averages when a period has missing days, but the bridge always shows totals.
function BridgeTotalsNote({ state, response }: { state: OverviewState; response: ContributorsResponse }) {
  const t = useT();
  const partial = [
    { name: state.names.previous, status: response.period_a },
    { name: state.names.current, status: response.period_b },
  ].filter(({ status }) => status.days_with_data < status.day_count);
  const sentences = partial.map(({ name, status }) =>
    t('answer.partialPrevious', { previous: name, days: status.days_with_data, total: status.day_count }),
  );
  // The line keeps its place when it is empty, so a new answer does not move the page.
  return <p className={cx('small-note', styles.bridgeNote)}>{partial.length === 0 ? '' : [t('overview.bridgeTotals'), ...sentences].join(' ')}</p>;
}

function CreditsLine({ state, response }: { state: OverviewState; response: SummaryResponse }) {
  const t = useT();
  const format = useFormat();
  const group = pickGroup(response.groups, state.currency);
  if (group === undefined) return null;
  const periodLabel = format.period(state.period);
  const target = (money: Money, label: string, category: string | undefined) =>
    recordsTarget(
      state,
      money,
      group.cost_kind,
      [label, periodLabel],
      [state.period],
      category === undefined ? [] : [{ dimension: 'charge_category', values: [category], missing: false }],
      response.query_ref,
    );
  const credits = decimalSign(group.credits.amount) !== 0;
  const refunds = decimalSign(group.refunds.amount) !== 0;
  // The answer sentence already shows the net cost, so this line only tells what it includes.
  if (!credits && !refunds) return null;
  const values = {
    credits: <Amount money={group.credits} kind={group.cost_kind} records={target(group.credits, t('records.context.credits'), 'credit')} />,
    refunds: <Amount money={group.refunds} kind={group.cost_kind} records={target(group.refunds, t('records.context.refunds'), 'refund')} />,
  };
  let id: MessageId = 'overview.creditsRefunds';
  if (!refunds) id = 'overview.credits';
  else if (!credits) id = 'overview.refunds';
  return (
    <p className={styles.credits}>
      <Msg id={id} values={values} />
    </p>
  );
}
