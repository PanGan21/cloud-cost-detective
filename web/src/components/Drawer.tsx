import { useId, useRef, type ReactNode } from 'react';
import { useT } from '../i18n/t.ts';
import styles from './Drawer.module.css';
import { useFocusTrap } from './useFocusTrap.ts';
import { useOutsidePress } from './useOutsidePress.ts';

interface DrawerProps {
  title: ReactNode;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
}

export function Drawer({ title, onClose, children, footer }: DrawerProps) {
  const t = useT();
  const titleId = useId();
  const panel = useRef<HTMLElement>(null);
  useFocusTrap(panel, onClose);
  useOutsidePress(panel, onClose, true, 'click');
  return (
    <aside ref={panel} className={styles.drawer} role="dialog" aria-modal="true" aria-labelledby={titleId} tabIndex={-1}>
      <header className={styles.header}>
        <h2 id={titleId} className="section-heading">
          {title}
        </h2>
        <button type="button" className="button" onClick={onClose}>
          {t('common.close')}
        </button>
      </header>
      <div className={styles.body}>{children}</div>
      {footer === undefined ? null : <footer className={styles.footer}>{footer}</footer>}
    </aside>
  );
}
