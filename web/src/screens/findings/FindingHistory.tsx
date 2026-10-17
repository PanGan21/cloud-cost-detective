import type { FindingHistoryEntry, FindingRunChange, ReviewEvent, Suppression } from '../../api/types.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import styles from './FindingDetail.module.css';
import { hiddenText, latestReview, reasonText } from './findingText.ts';

function runText(change: FindingRunChange, t: Translate): string {
  const text = t('finding.history.run', { kind: change.kind, run: change.run_id, from: change.from_version ?? '', to: change.to_version ?? '' });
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
    text = t('finding.history.hidden', { text, hidden: hiddenText(suppression, t, format) });
  }
  return event.undone_at === undefined ? text : t('finding.history.undone', { text, date: format.instantDate(event.undone_at) });
}

// The changes of the analysis runs and the review actions, oldest first. The latest review action can be undone here.
interface FindingHistoryProps {
  history: readonly FindingHistoryEntry[];
  suppressions: readonly Suppression[];
  busy: boolean;
  onUndo: (eventId: string) => void;
}

export function FindingHistory({ history, suppressions, busy, onUndo }: FindingHistoryProps) {
  const t = useT();
  const format = useFormat();
  const undoable = latestReview(history);
  return (
    <ol className={styles.history}>
      {history.map((entry, index) => (
        <li key={entry.review?.id ?? `${entry.at}:${String(index)}`} className={styles.historyEntry}>
          <span className={styles.historyDate}>{format.instantDate(entry.at)}</span>
          <span>
            {entry.run === undefined ? null : runText(entry.run, t)}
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
