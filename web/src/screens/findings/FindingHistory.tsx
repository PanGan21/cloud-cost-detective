import type { FindingHistoryEntry, FindingRunChange, ReviewEvent, Suppression } from '../../api/types.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import styles from './FindingDetail.module.css';
import { endSentence, hiddenText, latestReview, reasonText } from './findingText.ts';

// The note that the server gives a finding that ended because it no longer passes the limits of the run.
const LIMITS_NOTE = 'It no longer passes the limits you set.';

function runText(change: FindingRunChange, t: Translate, format: Formatters, endedByLimits: boolean): string {
  const text =
    change.kind === 'no_longer_detected' && (endedByLimits || change.note === LIMITS_NOTE)
      ? t('finding.history.endedByLimits', { run: change.run_id })
      : t('finding.history.run', {
          kind: change.kind,
          run: change.run_id,
          from: change.from_version ?? '',
          to: change.to_version ?? '',
        });
  // The text of a suppressed change already says what its note says.
  if (change.kind === 'suppressed' || change.note === undefined || change.note === '') return text;
  return t('finding.history.note', { text, note: format.serverText(change.note) });
}

function reviewText(event: ReviewEvent, suppressions: readonly Suppression[], t: Translate, format: Formatters): string {
  let text = t('finding.history.review', { action: event.action });
  const reason = event.action === 'dismiss' ? reasonText(event, t) : undefined;
  if (reason !== undefined) text = t('finding.history.dismissed', { reason });
  // Only a suppression that still exists hides future findings.
  const suppression = suppressions.find((item) => item.id === event.suppression_id);
  if (event.undone_at === undefined && suppression !== undefined) {
    text = t('finding.history.hidden', {
      text: endSentence(text),
      hidden: hiddenText(suppression, t, format),
    });
  }
  return text;
}

interface Row {
  entry: FindingHistoryEntry;
  index: number;
  text: string;
  // The review actions on this row that the user undid: one, or more in a row with the same text.
  undone: number;
}

// Review actions that the user undid are noise when they repeat. So undone actions in a row with the same text
// become one line with a count, for example "Acknowledged (2 times, each undone, last on Oct 12)".
function historyRows(
  history: readonly FindingHistoryEntry[],
  suppressions: readonly Suppression[],
  endedByLimits: boolean,
  t: Translate,
  format: Formatters,
): Row[] {
  const lastEnd = history.findLastIndex((entry) => entry.run?.kind === 'no_longer_detected');
  const rows: Row[] = [];
  history.forEach((entry, index) => {
    const { run, review, assumption } = entry;
    let text = '';
    if (run !== undefined) text = runText(run, t, format, endedByLimits && index === lastEnd);
    // A changed assumption is an action of the user. Its note says the whole change, for example
    // "Changed "Keep logs for" from 90 to 30 days." (section 5.5).
    if (assumption !== undefined) text = format.serverText(assumption.note);
    if (review !== undefined) text = reviewText(review, suppressions, t, format);
    const undone = review?.undone_at === undefined ? 0 : 1;
    const last = rows.at(-1);
    if (undone === 1 && last !== undefined && last.undone > 0 && last.text === text) {
      rows[rows.length - 1] = { entry, index, text, undone: last.undone + 1 };
      return;
    }
    rows.push({ entry, index, text, undone });
  });
  return rows;
}

function rowText(row: Row, t: Translate, format: Formatters): string {
  const undoneAt = row.entry.review?.undone_at;
  if (row.undone === 0 || undoneAt === undefined) return row.text;
  const date = format.instantDate(undoneAt);
  if (row.undone === 1) return t('finding.history.undone', { text: row.text, date });
  return t('finding.history.undoneRepeated', { text: row.text, count: row.undone, date });
}

// The changes of the analysis runs and the review actions, oldest first. The user can undo the latest review action here.
interface FindingHistoryProps {
  history: readonly FindingHistoryEntry[];
  suppressions: readonly Suppression[];
  // The finding ended because it no longer passes the limits. Its latest "no longer detected" entry says so.
  endedByLimits: boolean;
  busy: boolean;
  onUndo: (eventId: string) => void;
}

export function FindingHistory({ history, suppressions, endedByLimits, busy, onUndo }: FindingHistoryProps) {
  const t = useT();
  const format = useFormat();
  const undoable = latestReview(history);
  return (
    <ol className={styles.history}>
      {historyRows(history, suppressions, endedByLimits, t, format).map((row) => (
        <li key={row.entry.review?.id ?? `${row.entry.at}:${String(row.index)}`} className={styles.historyEntry}>
          <span className={styles.historyDate}>{format.instantDate(row.entry.at)}</span>
          <span>
            {rowText(row, t, format)}
            {row.entry.review !== undefined && row.entry.review.id === undoable?.id ? (
              <>
                {' '}
                <button
                  type="button"
                  className="link-button"
                  aria-disabled={busy}
                  onClick={() => {
                    if (row.entry.review !== undefined) onUndo(row.entry.review.id);
                  }}
                >
                  {t('common.undo')}
                </button>
              </>
            ) : null}
          </span>
        </li>
      ))}
    </ol>
  );
}
