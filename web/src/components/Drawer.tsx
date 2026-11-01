import { useId, useRef, type ReactNode, type RefObject } from 'react';
import { useT } from '../i18n/t.ts';
import styles from './Drawer.module.css';
import { useFocusTrap } from './useFocusTrap.ts';
import { useOutsidePress } from './useOutsidePress.ts';
import { cx } from './cx.ts';

interface DrawerProps {
  title: ReactNode;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  // A line under the title, such as where the Ask panel sends a question. It keeps its height while it loads.
  meta?: ReactNode;
  className?: string | undefined;
  // False while another drawer is open above this one, so a press in that drawer does not close this one.
  closeOnOutsidePress?: boolean;
  // The control that takes the focus when the drawer opens, for example the first field of a form. Else the first control does.
  initialFocus?: RefObject<HTMLElement | null>;
}

export function Drawer({ title, onClose, children, footer, meta, className, closeOnOutsidePress = true, initialFocus }: DrawerProps) {
  const t = useT();
  const titleId = useId();
  const panel = useRef<HTMLDivElement>(null);
  useFocusTrap(panel, onClose, initialFocus);
  useOutsidePress(panel, onClose, closeOnOutsidePress, 'click');
  return (
    <div
      ref={panel}
      className={cx(styles.drawer, className)}
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      tabIndex={-1}
    >
      <div className={styles.header}>
        <div className={styles.titles}>
          <h2 id={titleId} className="section-heading">
            {title}
          </h2>
          {meta === undefined ? null : <div className={styles.meta}>{meta}</div>}
        </div>
        <button type="button" className="button" onClick={onClose}>
          {t('common.close')}
        </button>
      </div>
      <div className={styles.body}>{children}</div>
      {footer === undefined ? null : <div className={styles.footer}>{footer}</div>}
    </div>
  );
}
