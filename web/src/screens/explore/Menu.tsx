import { useRef, type KeyboardEvent, type ReactNode } from 'react';
import { useOutsidePress } from '../../components/useOutsidePress.ts';
import styles from './Explore.module.css';

// A small menu that opens below its link. A press outside it or Escape closes it.
export function Menu({ label, children }: { label: ReactNode; children: ReactNode }) {
  const menu = useRef<HTMLDetailsElement>(null);
  const close = () => {
    if (menu.current?.open === true) menu.current.open = false;
  };
  useOutsidePress(menu, close);
  const onKeyDown = (event: KeyboardEvent<HTMLDetailsElement>) => {
    if (event.key !== 'Escape' || menu.current?.open !== true) return;
    event.preventDefault();
    close();
    menu.current.querySelector('summary')?.focus();
  };
  return (
    <details ref={menu} className={styles.filterMenu} onKeyDown={onKeyDown}>
      <summary className="link-button">{label}</summary>
      <div className={styles.filterPanel}>{children}</div>
    </details>
  );
}
