import { createContext, useContext, useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from 'react';
import { cx } from './cx.ts';
import styles from './Popover.module.css';
import { useFocusAfterChange } from './useFocusAfterChange.ts';
import { useOutsidePress } from './useOutsidePress.ts';

// An item of a popover. A choice closes the popover.
export function Option({ className, onChoose, children }: { className?: string; onChoose: () => void; children: ReactNode }) {
  const close = useContext(PopoverClose);
  return (
    <button
      type="button"
      className={cx(styles.option, className)}
      data-option
      onClick={() => {
        onChoose();
        close();
      }}
    >
      {children}
    </button>
  );
}

interface PopoverProps {
  label: string;
  labelClassName: string;
  labelAria?: string;
  onToggle?: (open: boolean) => void;
  children: ReactNode;
}

// Closes the open popover and gives the focus back to its button.
const PopoverClose = createContext<() => void>(() => undefined);

const PANEL_WIDTH = 416;
const PANEL_GAP = 4;
const PAGE_GUTTER = 16;

// The panel is fixed to the screen below its button, so a table frame that scrolls never cuts it. It ends at the right
// edge of the button and stays inside the screen.
function panelPlace(button: HTMLElement): { top: number; left: number; width: number } {
  const rect = button.getBoundingClientRect();
  const width = Math.min(PANEL_WIDTH, window.innerWidth - 2 * PAGE_GUTTER);
  const left = Math.max(PAGE_GUTTER, Math.min(rect.right - width, window.innerWidth - PAGE_GUTTER - width));
  return { top: rect.bottom + PANEL_GAP, left, width };
}

// ArrowUp and ArrowDown move between the field and the items of a panel, as in a list box.
function moveInPanel(event: ReactKeyboardEvent<HTMLElement>) {
  if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
  const items = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('input, [data-option]'));
  const at = items.findIndex((item) => item === document.activeElement);
  const next = items[Math.min(Math.max(at + (event.key === 'ArrowDown' ? 1 : -1), 0), items.length - 1)];
  if (next === undefined) return;
  event.preventDefault();
  next.focus();
}

// A panel that opens below its button and covers the rows below it, so the table does not move. Escape and a press
// outside close it, and the focus goes back to the button.
export function Popover({ label, labelClassName, labelAria, onToggle, children }: PopoverProps) {
  const [place, setPlace] = useState<{ top: number; left: number; width: number }>();
  const open = place !== undefined;
  const container = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const toggle = (next: boolean) => {
    setPlace(next && button.current !== null ? panelPlace(button.current) : undefined);
    onToggle?.(next);
  };
  const close = () => {
    toggle(false);
    button.current?.focus();
  };
  // A press outside closes the panel. Focus that was in the panel goes back to the button, unless the press moved it.
  const focusAfterClose = useFocusAfterChange(place);
  useOutsidePress(container, () => {
    focusAfterClose(() => button.current);
    toggle(false);
    // On click, the press already moved the focus, so the check above sees where it went.
  }, open, 'click');
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      setPlace(undefined);
      onToggle?.(false);
      button.current?.focus();
    };
    // A fixed panel follows its button when the page scrolls or the screen changes size, for example for a phone keyboard.
    const onMove = (event: Event) => {
      if (event.target instanceof Node && container.current?.contains(event.target) === true) return;
      if (button.current !== null) setPlace(panelPlace(button.current));
    };
    document.addEventListener('keydown', onKeyDown);
    window.addEventListener('scroll', onMove, true);
    window.addEventListener('resize', onMove);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('scroll', onMove, true);
      window.removeEventListener('resize', onMove);
    };
  }, [open, onToggle]);
  return (
    <div ref={container}>
      <button
        ref={button}
        type="button"
        className={labelClassName}
        aria-expanded={open}
        aria-label={labelAria === undefined ? undefined : `${labelAria}: ${label}`}
        onClick={() => {
          toggle(!open);
        }}
      >
        <span className={styles.label}>{label}</span>
      </button>
      {place === undefined ? null : (
        <div className={styles.panel} onKeyDown={moveInPanel} style={{ top: `${String(place.top)}px`, left: `${String(place.left)}px`, width: `${String(place.width)}px` }}>
          <PopoverClose value={close}>{children}</PopoverClose>
        </div>
      )}
    </div>
  );
}
