import { useId, useRef, type ReactNode } from 'react';
import styles from './Dialog.module.css';
import { useFocusTrap } from './useFocusTrap.ts';
import { useOutsidePress } from './useOutsidePress.ts';

interface DialogProps {
  title: ReactNode;
  onClose: () => void;
  children: ReactNode;
  actions: ReactNode;
}

export function Dialog({ title, onClose, children, actions }: DialogProps) {
  const titleId = useId();
  const panel = useRef<HTMLDivElement>(null);
  useFocusTrap(panel, onClose);
  useOutsidePress(panel, onClose, true, 'click');
  return (
    <div className={styles.backdrop}>
      <div ref={panel} className={styles.dialog} role="dialog" aria-modal="true" aria-labelledby={titleId} tabIndex={-1}>
        <h2 id={titleId} className="section-heading">
          {title}
        </h2>
        <div className={styles.body}>{children}</div>
        <div className={styles.actions}>{actions}</div>
      </div>
    </div>
  );
}
