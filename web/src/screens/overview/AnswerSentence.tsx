import type { CompareGroup, ContributorsGroup, PeriodStatus } from '../../api/types.ts';
import { Amount } from '../../components/Amount.tsx';
import { absDecimal, addRatios, compareDecimals, decimalSign, type Sign } from '../../format/decimal.ts';
import { useFormat } from '../../format/useFormat.ts';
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
  contributors: ContributorsGroup | undefined;
  records: { total: RecordsTarget; change: RecordsTarget };
}

// The shares of the largest changes in the direction of the total change.
function explainingShares(contributors: ContributorsGroup | undefined, direction: Sign): string[] {
  if (contributors === undefined) return [];
  return contributors.contributors
    .filter((item) => decimalSign(item.change.amount) === direction && item.share_of_change !== undefined)
    .slice(0, EXPLAINING_CHANGES)
    .map((item) => item.share_of_change ?? '0');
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
export function AnswerSentence({ group, periodA, periodB, names, currentIsMonth, contributors, records }: AnswerSentenceProps) {
  const t = useT();
  const format = useFormat();
  const { total } = group;
  const direction = decimalSign(total.change.amount);
  const relative = total.relative_change;
  const aboutSame = relative !== undefined && compareDecimals(absDecimal(relative), SAME_LIMIT) < 0;
  // The API divides by calendar days, so a period with days that have no data yet would give a false daily change.
  const complete = periodA.days_with_data === periodA.day_count && periodB.days_with_data === periodB.day_count;
  const showDaily = complete && periodA.day_count !== periodB.day_count;

  const amount = <Amount money={total.b} kind={group.cost_kind} records={records.total} />;
  const change = <Amount money={total.change} kind={group.cost_kind} magnitude records={records.change} />;
  const daily = <Amount money={total.daily_average_change} kind={group.cost_kind} magnitude records={records.change} />;

  let comparison = null;
  if (relative === undefined) {
    if (direction !== 0) comparison = <Msg id="answer.noEarlierCost" values={{ previous: names.previous }} />;
  } else if (aboutSame) {
    comparison = <Msg id="answer.same" values={{ previous: names.previous }} />;
  } else {
    const percent = format.percent(relative, true);
    const id = comparisonId(direction, showDaily ? decimalSign(total.daily_average_change.amount) : undefined);
    comparison = <Msg id={id} values={{ change, previous: names.previous, percent, daily }} />;
  }

  let explanation = null;
  const shares = aboutSame || direction === 0 ? [] : explainingShares(contributors, direction);
  if (shares.length > 0) {
    const explained = addRatios(shares);
    const values = { count: shares.length, direction: direction > 0 ? 'increase' : 'decrease' };
    explanation =
      compareDecimals(explained, '1') >= 0
        ? t('answer.explainAll', values)
        : t('answer.explain', { ...values, percent: format.percent(explained) });
  }

  const notes: string[] = [];
  if (periodB.days_with_data < periodB.day_count) {
    const values = { days: periodB.days_with_data, total: periodB.day_count };
    notes.push(currentIsMonth ? t('answer.partialMonth', values) : t('answer.partialPeriod', values));
  }
  if (periodB.provisional_days > 0) notes.push(t('answer.provisional', { count: periodB.provisional_days }));
  if (periodA.days_with_data < periodA.day_count) {
    notes.push(t('answer.partialPrevious', { previous: names.previous, days: periodA.days_with_data, total: periodA.day_count }));
  }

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
