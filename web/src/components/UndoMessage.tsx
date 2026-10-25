import { useEffect, useId, useRef } from 'react';
import { useT } from '../i18n/t.ts';
import { useAnnounce } from '../state/announce.ts';
import styles from './UndoMessage.module.css';

const VISIBLE_MS = 10_000;

// The result of a reversible action with an "Undo" button for 10 seconds (section 13.5.6).
// A new `attempt`, such as a failed undo, starts the time again, so the user can try again.
export function UndoMessage({ message, onUndo, onTimeout, attempt = 0 }: { message: string; onUndo: () => void; onTimeout: () => void; attempt?: number }) {
  const t = useT();
  const messageId = useId();
  const undo = useRef<HTMLButtonElement>(null);
  const timeout = useRef(onTimeout);
  const announce = useAnnounce();
  // The action often removes the control that had focus, so focus goes to "Undo". Its description reads the message.
  // This message takes the place of an earlier status message, such as "Undone.", so the two never show together.
  // The message is fixed on the screen, so it is always in view. A plain focus() can still scroll the page.
  useEffect(() => {
    announce('');
    undo.current?.focus({ preventScroll: true });
  }, [announce]);
  useEffect(() => {
    timeout.current = onTimeout;
  }, [onTimeout]);
  useEffect(() => {
    const timer = setTimeout(() => {
      timeout.current();
    }, VISIBLE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [message, attempt]);
  return (
    // Escape ends the message as the timeout does. A press outside does not, so the chance to undo stays.
    <div
      className={styles.message}
      role="status"
      onKeyDown={(event) => {
        if (event.key !== 'Escape') return;
        event.preventDefault();
        timeout.current();
      }}
    >
      <span id={messageId}>{message}</span>
      <button ref={undo} type="button" className={styles.undo} aria-describedby={messageId} onClick={onUndo}>
        {t('common.undo')}
      </button>
    </div>
  );
}
