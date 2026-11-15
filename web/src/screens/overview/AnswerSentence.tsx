import type { CompareGroup, ContributorsGroup, PeriodStatus } from '../../api/types.ts';
import { Amount } from '../../components/Amount.tsx';
import { absDecimal, addRatios, compareDecimals, decimalSign, type Sign } from '../../format/decimal.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT } from '../../i18n/t.ts';
import type { RecordsTarget } from '../../state/records.ts';
import styles from './Overview.module.css';

// Below this relative change, the sentence says "about the same".
const SAME_LIMIT = '0.02';
const EXPLAINING_CHANGES = 3;

export interface AnswerSentenceProps {
  group: CompareGroup;
  periodA: PeriodStatus;
  periodB: PeriodStatus;
  names: { current: string; previous: string };
  currentIsMonth: boolean;
  // True when the current period ends on or before the last day with data. Its missing days are then gaps, not days to come.
  currentEnded: boolean;
  contributors: ContributorsGroup | undefined;
  records: { total: RecordsTarget; change: RecordsTarget };
  // What the list cost omits, for example "150.00 USD of costs in September have no list cost and are not in the totals."
  listNote?: string | undefined;
  // "Service names of quick-start totals differ from the names in the bill."
  totalsNote?: string | undefined;
}

// The shares of the largest changes in the direction of the total change.
function explainingShares(contributors: ContributorsGroup | undefined, direction: Sign): string[] {
  if (contributors === undefined) return [];
  return contributors.contributors
    .filter((item) => decimalSign(item.change.amount) === direction && item.share_of_change !== undefined)
    .slice(0, EXPLAINING_CHANGES)
    .map((item) => item.share_of_change ?? '0');
}

// A percent of a zero or negative amount, such as a period of net credits, has a misleading sign, so the sentence omits it.
// The reports follow the same rule.
const NO_PERCENT = 'none';

function percentOf(earlier: string, relative: string, format: Formatters): string {
  return decimalSign(earlier) > 0 ? format.percent(relative, true) : NO_PERCENT;
}

function isAboutSame(relative: string | undefined): boolean {
  return relative !== undefined && compareDecimals(absDecimal(relative), SAME_LIMIT) < 0;
}

// The comparison clause. The daily clause has its own direction, because periods with
// different day counts can change in opposite directions in total and per day.
function comparisonId(direction: Sign, dailyDirection: Sign | undefined): MessageId {
  if (direction > 0) {
    if (dailyDirection === undefined || dailyDirection === 0) return 'answer.more';
    return dailyDirection > 0 ? 'answer.moreDaily' : 'answer.moreButLessDaily';
  }
  if (dailyDirection === undefined || dailyDirection === 0) return 'answer.less';
  return dailyDirection < 0 ? 'answer.lessDaily' : 'answer.lessButMoreDaily';
}

// The headline of the Overview. A fixed template fills it from analytics results. It is not AI text.
export function AnswerSentence({ group, periodA, periodB, names, currentIsMonth, currentEnded, contributors, records, listNote, totalsNote }: AnswerSentenceProps) {
  const t = useT();
  const format = useFormat();
  const { total } = group;
  const amount = <Amount money={total.b} kind={group.cost_kind} records={records.total} />;
  // With missing days the totals do not compare, so the sentence compares the daily averages over the days with data.
  const partial = periodA.days_with_data < periodA.day_count || periodB.days_with_data < periodB.day_count;

  let comparison = null;
  let direction = decimalSign(total.change.amount);
  let aboutSame = false;
  if (periodA.days_with_data === 0) {
    comparison = <Msg id="answer.noPreviousData" values={{ previous: names.previous }} />;
  } else if (periodB.days_with_data === 0) {
    comparison = <Msg id="answer.noCurrentData" values={{ current: names.current }} />;
  } else if (partial) {
    // Both periods have days with data, so the API sends the averages. The totals never stand in for them.
    const byDataDays = group.data_day_averages;
    direction = byDataDays === undefined ? 0 : decimalSign(byDataDays.change.amount);
    const relative = byDataDays?.relative_change;
    aboutSame = isAboutSame(relative);
    if (byDataDays === undefined) {
      comparison = null;
    } else if (relative === undefined) {
      if (direction !== 0) comparison = <Msg id="answer.noEarlierCost" values={{ previous: names.previous }} />;
    } else if (aboutSame) {
      comparison = <Msg id="answer.dataDaysSame" values={{ previous: names.previous }} />;
    } else {
      const daily = <Amount money={byDataDays.change} kind={group.cost_kind} magnitude />;
      const id = direction > 0 ? 'answer.dataDaysMore' : 'answer.dataDaysLess';
      comparison = <Msg id={id} values={{ daily, previous: names.previous, percent: percentOf(byDataDays.a.amount, relative, format) }} />;
    }
  } else {
    const relative = total.relative_change;
    aboutSame = isAboutSame(relative);
    // With different day counts, the total and the daily average can tell different stories, so the sentence tells both.
    const showDaily = periodA.day_count !== periodB.day_count;
    const dailyRelative = total.daily_average_relative_change;
    const dailySame = !showDaily || isAboutSame(dailyRelative);
    const dailyDirection = decimalSign(total.daily_average_change.amount);
    const change = <Amount money={total.change} kind={group.cost_kind} magnitude records={records.change} />;
    // The sum of the records is the total change, not a daily average, so the daily amount is plain text.
    const daily = <Amount money={total.daily_average_change} kind={group.cost_kind} magnitude />;
    const values = {
      change,
      daily,
      previous: names.previous,
      percent: NO_PERCENT,
      dailyPercent: dailyRelative === undefined ? NO_PERCENT : percentOf(total.daily_average_a.amount, dailyRelative, format),
    };
    if (relative === undefined) {
      if (direction !== 0) comparison = <Msg id="answer.noEarlierCost" values={{ previous: names.previous }} />;
    } else if (aboutSame && dailySame) {
      comparison = <Msg id="answer.same" values={{ previous: names.previous }} />;
    } else if (aboutSame) {
      comparison = <Msg id={dailyDirection > 0 ? 'answer.sameButMoreDaily' : 'answer.sameButLessDaily'} values={values} />;
    } else {
      values.percent = percentOf(total.a.amount, relative, format);
      const sameDaily = direction > 0 ? 'answer.moreSameDaily' : 'answer.lessSameDaily';
      const id = showDaily && dailySame ? sameDaily : comparisonId(direction, showDaily ? dailyDirection : undefined);
      comparison = <Msg id={id} values={values} />;
    }
  }

  let explanation = null;
  // The contributors explain the change of the totals, so they say nothing when the totals do not compare.
  const shares = partial || aboutSame || direction === 0 ? [] : explainingShares(contributors, direction);
  if (shares.length > 0) {
    const explained = addRatios(shares);
    const values = { count: shares.length, direction: direction > 0 ? 'increase' : 'decrease' };
    explanation =
      compareDecimals(explained, '1') >= 0
        ? t('answer.explainAll', values)
        : t('answer.explain', { ...values, percent: format.percent(explained) });
  }

  const notes: string[] = [];
  if (periodB.days_with_data > 0 && periodB.days_with_data < periodB.day_count) {
    const values = { days: periodB.days_with_data, total: periodB.day_count };
    if (currentEnded) notes.push(t('answer.partialPast', { current: names.current, ...values }));
    else notes.push(currentIsMonth ? t('answer.partialMonth', values) : t('answer.partialPeriod', values));
  }
  // The averages over the days with data omit the provisional days, which often have only part of their cost.
  const leftOut = partial && group.data_day_averages !== undefined;
  if (periodB.provisional_days > 0) {
    notes.push(t(leftOut ? 'answer.provisionalLeftOut' : 'answer.provisional', { count: periodB.provisional_days }));
  }
  if (periodA.days_with_data > 0 && periodA.days_with_data < periodA.day_count) {
    notes.push(t('answer.partialPrevious', { previous: names.previous, days: periodA.days_with_data, total: periodA.day_count }));
  }
  if (totalsNote !== undefined) notes.push(totalsNote);
  if (listNote !== undefined) notes.push(listNote);

  return (
    <div className={styles.answer}>
      <h1 className={styles.answerSentence}>
        <span>
          <Msg id="answer.spent" values={{ amount, period: names.current }} />
        </span>{' '}
        {comparison === null ? null : <span>{comparison}</span>} {explanation === null ? null : <span>{explanation}</span>}
      </h1>
      {notes.length === 0 ? null : <p className={styles.answerNotes}>{notes.join(' ')}</p>}
    </div>
  );
}
