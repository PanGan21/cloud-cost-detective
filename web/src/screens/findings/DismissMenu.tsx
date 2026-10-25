import { useEffect, useId, useRef, useState, type ReactNode, type SyntheticEvent } from 'react';
import type { DismissReason, ReviewRequest, SuppressionDuration } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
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
  const noteError = noteMissing && noteInvalid;
  const blocked = disabled || reason === undefined || noteInvalid;
  const days = DURATIONS.find((item) => item.value === duration)?.days;
  const form = useRef<HTMLFormElement>(null);
  // On a short screen the menu can open past the bottom edge, so an open menu scrolls into view with its Dismiss button.
  useEffect(() => {
    const menuElement = form.current?.closest('details');
    if (menuElement === null || menuElement === undefined) return;
    const onToggle = () => {
      if (menuElement.open) form.current?.scrollIntoView({ block: 'nearest' });
    };
    menuElement.addEventListener('toggle', onToggle);
    return () => {
      menuElement.removeEventListener('toggle', onToggle);
    };
  }, []);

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
    <form ref={form} className={styles.dismissForm} onSubmit={submit} noValidate>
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
      {/* Each reason has its block in one grid cell, and only the block of the chosen reason shows. The cell keeps the
          height of the tallest block, so the button below never moves. */}
      <div className={styles.dismissDetail}>
        <Block shown={reason === undefined}>
          <p className="small-note">{t('dismiss.chooseHelp')}</p>
        </Block>
        <Block shown={reason === 'not_relevant' || reason === 'false_positive'}>
          <p className="small-note">{t('dismiss.plainHelp')}</p>
        </Block>
        <Block shown={reason === 'expected'}>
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
            <div className={styles.dismissDetail}>
              <Block shown={days !== undefined}>
                <p className="small-note">{t('dismiss.effect', { days: days ?? 0 })}</p>
              </Block>
              <Block shown={days === undefined}>
                <p className="small-note">{t('dismiss.effectNoExpiry')}</p>
              </Block>
            </div>
          </fieldset>
        </Block>
        <Block shown={reason === 'other'}>
          <div className={styles.noteField}>
            <label htmlFor={noteId}>{t('dismiss.note')}</label>
            <textarea
              id={noteId}
              className="input"
              rows={2}
              maxLength={MAX_NOTE}
              value={note}
              aria-describedby={noteError ? `${noteId}-error` : `${noteId}-help`}
              aria-invalid={noteError}
              onChange={(event) => {
                setNote(event.target.value);
              }}
            />
            {/* The message takes the place of the help, so the button below stays in place. */}
            <div className={styles.dismissDetail}>
              <Block shown={!noteError}>
                <p id={`${noteId}-help`} className="small-note">
                  {t('dismiss.noteHelp')}
                </p>
              </Block>
              <Block shown={noteError}>
                <p id={`${noteId}-error`} className="field-error">
                  {t('dismiss.noteMissing')}
                </p>
              </Block>
            </div>
          </div>
        </Block>
      </div>
      <div>
        <button type="submit" className="button" aria-disabled={blocked}>
          {t('dismiss.submit')}
        </button>
      </div>
    </form>
  );
}

// A block that keeps its place in the grid cell when it is not the chosen one. A hidden block is out of the tab order
// and out of the accessibility tree.
function Block({ shown, children }: { shown: boolean; children: ReactNode }) {
  return (
    <div className={cx(styles.detailBlock, !shown && styles.detailHidden)} aria-hidden={!shown} inert={!shown}>
      {children}
    </div>
  );
}
