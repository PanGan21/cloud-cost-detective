import type { FindingHistoryEntry, FindingRunChange, ReviewEvent, Suppression } from '../../api/types.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import styles from './FindingDetail.module.css';
import { endSentence, hiddenText, latestReview, reasonText } from './findingText.ts';

// The note that the server gives a finding that ended because it no longer passes the limits of the run.
const LIMITS_NOTE = 'It no longer passes the limits you set.';

function runText(change: FindingRunChange, t: Translate, endedByLimits: boolean): string {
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
  return t('finding.history.note', { text, note: change.note });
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
  return event.undone_at === undefined ? text : t('finding.history.undone', { text, date: format.instantDate(event.undone_at) });
}

// The changes of the analysis runs and the review actions, oldest first. The latest review action can be undone here.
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
  const lastEnd = history.findLastIndex((entry) => entry.run?.kind === 'no_longer_detected');
  return (
    <ol className={styles.history}>
      {history.map((entry, index) => (
        <li key={entry.review?.id ?? `${entry.at}:${String(index)}`} className={styles.historyEntry}>
          <span className={styles.historyDate}>{format.instantDate(entry.at)}</span>
          <span>
            {entry.run === undefined ? null : runText(entry.run, t, endedByLimits && index === lastEnd)}
            {entry.review === undefined ? null : reviewText(entry.review, suppressions, t, format)}
            {entry.review !== undefined && entry.review.id === undoable?.id ? (
              <>
                {' '}
                <button
                  type="button"
                  className="link-button"
                  aria-disabled={busy}
                  onClick={() => {
                    if (entry.review !== undefined) onUndo(entry.review.id);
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
