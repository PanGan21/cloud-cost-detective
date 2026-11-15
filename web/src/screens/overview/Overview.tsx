import { useEffect, useId, useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { useAnalytics, useCoverage, useFindings } from '../../api/queries.ts';
import type {
  CompareRequest,
  CompareResponse,
  ContributorsRequest,
  Contributor,
  ContributorsResponse,
  Coverage,
  FindingSummary,
  Measure,
  Money,
  Period,
  PeriodStatus,
  SummaryRequest,
  SummaryResponse,
} from '../../api/types.ts';
import { BridgeChart, type BridgeRow } from '../../charts/BridgeChart.tsx';
import { Amount } from '../../components/Amount.tsx';
import { MeasureSwitch } from '../../components/MeasureSwitch.tsx';
import { MonthSelect } from '../../components/MonthSelect.tsx';
import { listCostNote } from '../../components/listCostNote.ts';
import { accountTotalsNote, totalsNote } from '../../components/totalsNote.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { decimalSign } from '../../format/decimal.ts';
import { isWholeMonth, monthsBetween, parseIsoDate } from '../../format/dates.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { keyLabel, restLabel } from '../../i18n/labels.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT, type Translate } from '../../i18n/t.ts';
import { filterForKey, MEASURES, otherFilter } from '../../state/exploreQuery.ts';
import { defaultMonth, isFuturePeriod, parseMonth, previousPeriod } from '../../state/periods.ts';
import { clearReveal, isRevealPending } from '../../state/reveal.ts';
import { firstValue, href, useGo, usePathname, useRawSearch, withParam, type RawSearch } from '../../state/url.ts';
import { findingHref } from '../findings/findingText.ts';
import { AnswerSentence } from './AnswerSentence.tsx';
import { DailyCost } from './DailyCost.tsx';
import { LoadingSlot } from './LoadingSlot.tsx';
import { useKeptHeight } from './useKeptHeight.ts';
import { accountGaps, bridgePeriods, explainingFinding, exploreHref, isCompletePeriod, minusAll, pickGroup, recordsTarget, type OverviewState } from './model.ts';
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
  const end = coverage.data_end_date ?? referenceDate;
  const requested = parseMonth(firstValue(search, 'period') ?? '');
  // A month after the data end date has no data yet, so such a link opens the default month.
  const period = requested !== undefined && !isFuturePeriod(requested, end) ? requested : defaultMonth(coverage.first_date ?? referenceDate, referenceDate);
  const requestedComparison = parseMonth(firstValue(search, 'compare') ?? '');
  // The comparison is an earlier month. A link that compares a month with itself or with a later month compares with the month before.
  const comparison = requestedComparison !== undefined && requestedComparison.from < period.from ? requestedComparison : previousPeriod(period);
  const currencies = coverage.currencies.map((item) => item.currency);
  const requestedCurrency = firstValue(search, 'currency');
  const matchedCurrency = currencies.find((item) => item.toUpperCase() === requestedCurrency?.toUpperCase());
  const currency = matchedCurrency ?? currencies[0] ?? '';
  return {
    coverage,
    period,
    comparison,
    measure: MEASURES.find((measure) => measure === firstValue(search, 'measure')) ?? 'effective',
    currency,
    names: { current: periodName(period, comparison, format), previous: periodName(comparison, period, format) },
  };
}

// The parts of the address that the Overview does not use, so a link never shows another currency or month without a word.
function addressNotes(state: OverviewState, search: RawSearch, t: Translate): string[] {
  const currency = firstValue(search, 'currency');
  const comparison = parseMonth(firstValue(search, 'compare') ?? '');
  const notes: string[] = [];
  if (currency !== undefined && currency.toUpperCase() !== state.currency) {
    notes.push(t('overview.badCurrency', { currency, shown: state.currency }));
  }
  if (comparison !== undefined && comparison.from >= state.period.from) {
    notes.push(t('overview.badCompare', { period: state.names.current, previous: state.names.previous }));
  }
  return notes;
}

// The state of an answer on screen. While a new answer loads, the old one keeps the names of its own periods.
// So its words do not change and move before the new answer takes its place.
function shownState(state: OverviewState, comparison: Period, period: Period, format: Formatters): OverviewState {
  return { ...state, period, comparison, names: { current: periodName(period, comparison, format), previous: periodName(comparison, period, format) } };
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
  const format = useFormat();
  // The answer and the bridge keep their room when a new answer is shorter, so nothing below them moves.
  const keepAnswer = useKeptHeight();
  const keepBridge = useKeptHeight();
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
  const bridge = bridgePeriods(state);
  const contributorsRequest: ContributorsRequest = {
    period_a: bridge.a,
    period_b: bridge.b,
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
  const notes = addressNotes(state, search, t);
  // The room of the bridge note stays closed when the question cannot have one, so no empty line opens a gap. A question
  // that can have a note opens its room at once, when the user changes the question, before the answer comes.
  const bothComplete = isCompletePeriod(state.coverage, state.period) && isCompletePeriod(state.coverage, state.comparison);
  const bridgeNote =
    bridge.sameDays ||
    !bothComplete ||
    accountGaps(state.coverage, state.currency, bridge.a).length > 0 ||
    accountGaps(state.coverage, state.currency, bridge.b).length > 0;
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
      {notes.length === 0 ? null : <p className="small-note">{notes.join(' ')}</p>}

      {compare.data === undefined ? <h1 className="sr-only">{t('nav.overview')}</h1> : null}
      {/* While a changed question loads, the previous answer stays, dimmed, so the page keeps its height. */}
      <div ref={keepAnswer} className={cx(answerStale && styles.stale)} aria-busy={answerStale}>
        {/* The room of the longest answer, also before the first answer comes. The list cost adds room for its note. */}
        <div className={cx(styles.answerRoom, state.measure === 'list' && styles.listNotesRoom)}>
          {compare.isPending ? (
            <div className={styles.answer}>
              <p className={styles.answerSentence}>{t('common.loading')}</p>
            </div>
          ) : null}
          {compare.isError ? <ProblemNote error={compare.error} /> : null}
          {/* A new answer is new text, so it takes the place of the old one and does not move it word by word. */}
          {compare.data === undefined ? null : (
            <OverviewAnswer
              key={JSON.stringify(compare.data.query_ref)}
              state={shownState(state, compare.data.period_a.period, compare.data.period_b.period, format)}
              compare={compare.data}
              contributors={contributors.data}
            />
          )}
        </div>
      </div>

      {/* The bridge keeps its room from its first answer on, not from the taller "Loading…" box. */}
      <section
        ref={contributors.data === undefined ? undefined : keepBridge}
        className={cx(styles.bridge, bridgeStale && styles.stale, !bridgeNote && styles.noNotes)}
        aria-busy={bridgeStale}
      >
        <LoadingSlot query={contributors} className={styles.bridgeLoading} />
        {/* With no data in the earlier period, a bridge from zero explains nothing. The answer asks for an import. */}
        {contributors.data === undefined || contributors.data.period_a.days_with_data === 0 ? null : (
          <OverviewBridge
            state={shownState(state, contributors.data.period_a.period, contributors.data.period_b.period, format)}
            // The names of the whole months, for the note of a bridge that compares the same days of both.
            months={bridge.sameDays ? state.names : undefined}
            response={contributors.data}
            findings={findings.isPlaceholderData ? [] : (findings.data?.findings ?? [])}
          />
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

function OverviewControls({ state, months, onPeriod, onCompare, onMeasure }: ControlsProps) {
  const t = useT();
  const periodId = useId();
  const compareId = useId();
  const earlier = months.filter((month) => month.from < state.period.from);
  return (
    <div className={styles.controls}>
      <div className={styles.periods}>
        <label htmlFor={periodId} className="sr-only">
          {t('overview.period')}
        </label>
        <MonthSelect id={periodId} months={months} value={state.period} onChange={onPeriod} />
        <label htmlFor={compareId}>{t('overview.comparedWith')}</label>
        <MonthSelect id={compareId} months={earlier} value={state.comparison} onChange={onCompare} />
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
      currentEnded={state.coverage.data_end_date !== undefined && state.period.to <= state.coverage.data_end_date}
      // The note of the accounts that show only their account total says more, so it takes the place of the general note.
      totalsNote={
        accountTotalsNote(compare.totals_accounts, { earlier: state.names.previous, later: state.names.current }, t) ??
        totalsNote(state.coverage, [state.period, state.comparison], t)
      }
      contributors={contributors === undefined ? undefined : pickGroup(contributors.groups, state.currency)}
      records={{
        total: recordsTarget(state, group.total.b, group.cost_kind, [t('records.context.total'), format.period(state.period)], [state.period], [], compare.query_ref),
        change: {
          ...recordsTarget(state, group.total.change, group.cost_kind, changeContext, [state.period, state.comparison], [], compare.query_ref),
          periodAmounts: [group.total.b, group.total.a],
        },
      }}
      // The notes of the list cost come with the other notes of the answer, so the measure switch keeps its size.
      listNote={listCostNote(
        [
          { missing: group.missing_list_cost_b, period: state.names.current },
          { missing: group.missing_list_cost_a, period: state.names.previous },
        ],
        t,
        format,
      )}
    />
  );
}

// Both periods have data on the same share of their days, so their totals compare.
function sameCoverage(a: PeriodStatus, b: PeriodStatus): boolean {
  return a.days_with_data * b.day_count === b.days_with_data * a.day_count;
}

function contributorLabel(contributor: Contributor, name: string, response: ContributorsResponse, state: OverviewState, t: Translate): string {
  // A value with no cost in a period can have its cost on the days with no data, so it is not "new".
  // Those days can be in the workspace or in one account of the currency.
  const complete = (status: PeriodStatus) =>
    status.days_with_data === status.day_count && accountGaps(state.coverage, state.currency, status.period).length === 0;
  if (contributor.status === 'new' && complete(response.period_a)) return t('bridge.new', { name });
  if (contributor.status === 'removed' && complete(response.period_b)) return t('bridge.removed', { name });
  return name;
}

function bridgeRows(state: OverviewState, response: ContributorsResponse, findings: readonly FindingSummary[], t: Translate, format: Formatters): BridgeRow[] | undefined {
  const group = pickGroup(response.groups, state.currency);
  if (group === undefined) return undefined;
  const both = [state.period, state.comparison];
  const minus = t('records.context.minus', { b: format.period(state.period), a: format.period(state.comparison) });
  const dimension = response.dimension ?? BRIDGE_DIMENSION;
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
  // A change of zero explains nothing, so it has no row.
  for (const contributor of group.contributors.filter((item) => decimalSign(item.change.amount) !== 0)) {
    const name = keyLabel(contributor.dimension, contributor.key, t);
    const filter = filterForKey(contributor.dimension, contributor.key);
    const filters = filter === undefined ? [] : [filter];
    const finding = filter === undefined ? undefined : explainingFinding(findings, filter, both);
    const records = filter === undefined ? undefined : recordsTarget(state, contributor.change, group.cost_kind, [name, minus], both, filters, response.query_ref);
    rows.push({
      id: `${contributor.dimension}:${contributor.key.kind}:${contributor.key.value ?? ''}`,
      type: 'change',
      label: contributorLabel(contributor, name, response, state, t),
      amount: contributor.change,
      costKind: group.cost_kind,
      href: filter === undefined ? undefined : exploreHref(state, filters),
      records: records === undefined ? undefined : { ...records, periodAmounts: [contributor.b, contributor.a] },
      split: contributor.split,
      finding: finding === undefined ? undefined : { href: findingHref(finding.key), title: format.serverText(finding.title) },
    });
  }
  if (group.rest !== undefined && group.rest.count > 0 && decimalSign(group.rest.change.amount) !== 0) {
    const label = restLabel(dimension, group.rest.count, t);
    // The rest is every value of the dimension that is not a contributor row.
    const rest = otherFilter(dimension, group.contributors.map((item) => item.key), group.contributors.some((item) => item.key.kind === 'missing'));
    // The rest holds all other values, so its totals are the group totals minus the rows.
    const periodAmounts = [
      { amount: minusAll(group.total_b.amount, group.contributors.map((item) => item.b.amount)), currency: group.total_b.currency },
      { amount: minusAll(group.total_a.amount, group.contributors.map((item) => item.a.amount)), currency: group.total_a.currency },
    ];
    rows.push({
      id: 'rest',
      type: 'change',
      label,
      amount: group.rest.change,
      costKind: group.cost_kind,
      records: { ...recordsTarget(state, group.rest.change, group.cost_kind, [label, minus], both, [rest], response.query_ref), periodAmounts },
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

interface OverviewBridgeProps {
  state: OverviewState;
  months: OverviewState['names'] | undefined;
  response: ContributorsResponse;
  findings: readonly FindingSummary[];
}

function OverviewBridge({ state, months, response, findings }: OverviewBridgeProps) {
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
      muted={!sameCoverage(response.period_a, response.period_b)}
      currentName={state.names.current}
      note={<BridgeTotalsNote state={state} months={months} response={response} />}
    />
  );
}

// The answer compares daily averages when a period has missing days, but the bridge always shows totals.
// The note comes before the bars, so nobody reads a missing day as a fall in cost.
function BridgeTotalsNote({ state, months, response }: { state: OverviewState; months: OverviewState['names'] | undefined; response: ContributorsResponse }) {
  const t = useT();
  const periods = [
    { name: state.names.previous, status: response.period_a },
    { name: state.names.current, status: response.period_b },
  ];
  const partial = periods.filter(({ status }) => status.days_with_data < status.day_count);
  const sentences = partial.map(({ name, status }) =>
    t('answer.partialPrevious', { previous: name, days: status.days_with_data, total: status.day_count }),
  );
  // With data on all days of the workspace, one account can still miss days. Its values are then not "new".
  const gaps = periods
    .filter(({ status }) => status.days_with_data === status.day_count)
    .flatMap(({ name, status }) => accountGaps(state.coverage, state.currency, status.period).map((gap) => ({ name, ...gap })))
    .map((gap) =>
      gap.days === 0
        ? t('overview.accountNoData', { account: gap.account, period: gap.name })
        : t('overview.accountPartial', { account: gap.account, period: gap.name, days: gap.days, total: gap.total }),
    );
  const sameDays = months === undefined ? [] : [t('overview.bridgeSameDays', { current: months.current, previous: months.previous, count: response.period_b.day_count })];
  const totals = partial.length === 0 ? [] : [t('overview.bridgeTotals')];
  const muted = sameCoverage(response.period_a, response.period_b) ? [] : [t('overview.bridgeMuted')];
  // The line keeps its place when it is empty, so a new answer does not move the bars.
  return <p className={cx('small-note', styles.bridgeNote)}>{[...sameDays, ...totals, ...sentences, ...gaps, ...muted].join(' ')}</p>;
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
