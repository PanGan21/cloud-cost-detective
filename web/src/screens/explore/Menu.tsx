import { useEffect, useMemo, useRef, type ReactNode } from 'react';
import { useOutsidePress } from '../../components/useOutsidePress.ts';
import styles from './Explore.module.css';
import { MenuContext, type MenuControls } from './menuContext.ts';

// A small menu that opens below its link. A press outside it or Escape closes it.
export function Menu({ label, children }: { label: ReactNode; children: ReactNode }) {
  const menu = useRef<HTMLDetailsElement>(null);
  const controls = useMemo<MenuControls>(() => {
    const focusLabel = () => {
      menu.current?.querySelector('summary')?.focus();
    };
    return {
      focusLabel,
      close: () => {
        if (menu.current !== null) menu.current.open = false;
        focusLabel();
      },
    };
  }, []);
  useOutsidePress(menu, () => {
    if (menu.current?.open === true) menu.current.open = false;
  });

  // The listener is on the document, so Escape also works when focus left the menu, for example to the body.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || menu.current?.open !== true) return;
      event.preventDefault();
      controls.close();
    };
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [controls]);

  return (
    <details ref={menu} className={styles.filterMenu}>
      <summary className="link-button">{label}</summary>
      <div className={styles.filterPanel}>
        <MenuContext value={controls}>{children}</MenuContext>
      </div>
    </details>
  );
}
