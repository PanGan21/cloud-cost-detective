import { useId, useState, type SyntheticEvent } from 'react';
import type { DismissReason, ReviewRequest, SuppressionDuration } from '../../api/types.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT } from '../../i18n/t.ts';
import { Menu } from '../explore/Menu.tsx';
import { useMenu } from '../explore/menuContext.ts';
import styles from './FindingDetail.module.css';

const REASONS: readonly DismissReason[] = ['expected', 'not_relevant', 'false_positive', 'other'];
const DURATIONS: readonly { value: SuppressionDuration; label: MessageId; days: number | undefined }[] = [
  { value: '30_days', label: 'dismiss.duration.30', days: 30 },
  { value: '90_days', label: 'dismiss.duration.90', days: 90 },
  { value: 'no_expiry', label: 'dismiss.duration.none', days: undefined },
];
const MAX_NOTE = 500;

// The reasons of section 13.5.6. "Expected cost" also asks how long to hide future findings of this rule and scope.
export function DismissMenu({ disabled, onDismiss }: { disabled: boolean; onDismiss: (request: ReviewRequest) => void }) {
  const t = useT();
  return (
    <Menu label={t('finding.dismiss')} align="end">
      <DismissForm disabled={disabled} onDismiss={onDismiss} />
    </Menu>
  );
}

function dismissRequest(reason: DismissReason, note: string, duration: SuppressionDuration): ReviewRequest {
  if (reason === 'expected') return { action: 'dismiss', reason, suppress: duration };
  if (reason === 'other') return { action: 'dismiss', reason, note: note.trim() };
  return { action: 'dismiss', reason };
}

function DismissForm({ disabled, onDismiss }: { disabled: boolean; onDismiss: (request: ReviewRequest) => void }) {
  const t = useT();
  const menu = useMenu();
  const name = useId();
  const noteId = useId();
  const [reason, setReason] = useState<DismissReason>();
  const [note, setNote] = useState('');
  const [duration, setDuration] = useState<SuppressionDuration>('90_days');
  const [noteMissing, setNoteMissing] = useState(false);
  const noteInvalid = reason === 'other' && (note.trim() === '' || note.length > MAX_NOTE);
  const blocked = disabled || reason === undefined || noteInvalid;
  const days = DURATIONS.find((item) => item.value === duration)?.days;

  const submit = (event: SyntheticEvent) => {
    event.preventDefault();
    if (noteInvalid) {
      setNoteMissing(true);
      document.getElementById(noteId)?.focus();
    }
    if (blocked) return;
    menu.close();
    onDismiss(dismissRequest(reason, note, duration));
  };

  return (
    <form className={styles.dismissForm} onSubmit={submit} noValidate>
      <fieldset className={styles.fieldset}>
        <legend>{t('dismiss.reason')}</legend>
        {REASONS.map((item) => (
          <label key={item} className={styles.choice}>
            <input
              type="radio"
              name={`${name}-reason`}
              checked={reason === item}
              onChange={() => {
                setReason(item);
              }}
            />
            {t('dismiss.reason.option', { reason: item })}
          </label>
        ))}
      </fieldset>
      {/* The area keeps the height of its tallest content, so the button below never moves. */}
      <div className={styles.dismissDetail}>
        {reason === 'expected' ? (
          <fieldset className={styles.fieldset}>
            <legend>{t('dismiss.duration')}</legend>
            <div className={styles.durations}>
              {DURATIONS.map((item) => (
                <label key={item.value} className={styles.choice}>
                  <input
                    type="radio"
                    name={`${name}-duration`}
                    checked={duration === item.value}
                    onChange={() => {
                      setDuration(item.value);
                    }}
                  />
                  {t(item.label)}
                </label>
              ))}
            </div>
            <p className="small-note">{days === undefined ? t('dismiss.effectNoExpiry') : t('dismiss.effect', { days })}</p>
          </fieldset>
        ) : null}
        {reason === 'other' ? (
          <div className={styles.noteField}>
            <label htmlFor={noteId}>{t('dismiss.note')}</label>
            <textarea
              id={noteId}
              className="input"
              rows={3}
              maxLength={MAX_NOTE}
              value={note}
              aria-describedby={`${noteId}-help`}
              aria-invalid={noteMissing && noteInvalid}
              onChange={(event) => {
                setNote(event.target.value);
              }}
            />
            {/* The message takes the place of the help, so the button below stays in place. */}
            {noteMissing && noteInvalid ? (
              <p id={`${noteId}-help`} className="field-error">
                {t('dismiss.noteMissing')}
              </p>
            ) : (
              <p id={`${noteId}-help`} className="small-note">
                {t('dismiss.noteHelp')}
              </p>
            )}
          </div>
        ) : null}
      </div>
      <div>
        <button type="submit" className="button" aria-disabled={blocked}>
          {t('dismiss.submit')}
        </button>
      </div>
    </form>
  );
}
