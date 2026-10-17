import { useEffect, useMemo, useRef, type ReactNode } from 'react';
import { cx } from '../../components/cx.ts';
import { useOutsidePress } from '../../components/useOutsidePress.ts';
import styles from './Explore.module.css';
import { MenuContext, type MenuControls } from './menuContext.ts';

// A small menu that opens below its link. A press outside it or Escape closes it.
// A menu at the right edge of a wide layout uses align "end", so it opens toward the left. On a narrow layout it
// spans its nearest positioned container, so it never runs past the screen.
export function Menu({ label, children, align = 'start' }: { label: ReactNode; children: ReactNode; align?: 'start' | 'end' }) {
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
    <details ref={menu} className={cx(styles.filterMenu, align === 'end' && styles.menuEnd)}>
      <summary className="link-button">{label}</summary>
      <div className={cx(styles.filterPanel, align === 'end' && styles.panelEnd)}>
        <MenuContext value={controls}>{children}</MenuContext>
      </div>
    </details>
  );
}
