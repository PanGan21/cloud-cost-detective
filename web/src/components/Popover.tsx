import { createContext, useContext, useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from 'react';
import { cx } from './cx.ts';
import styles from './Popover.module.css';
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
  // The panel takes its full height when it opens, so content that changes while it is open does not move it.
  fixedHeight?: boolean;
  children: ReactNode;
}

// Closes the open popover and gives the focus back to its button.
const PopoverClose = createContext<() => void>(() => undefined);

const PANEL_WIDTH = 416;
const PANEL_HEIGHT = 352;
const PANEL_GAP = 4;
const PAGE_GUTTER = 16;

// The panel takes `top` below its button, or `bottom` above it. Its height stays inside the screen.
interface Place {
  top?: number;
  bottom?: number;
  left: number;
  width: number;
  maxHeight: number;
}

// The panel is fixed to the screen, so a table frame that scrolls never cuts it. It ends at the right edge of the button
// and stays inside the screen. It opens above the button when the room below is too small and the room above is larger.
function panelPlace(button: HTMLElement): Place {
  const rect = button.getBoundingClientRect();
  const width = Math.min(PANEL_WIDTH, window.innerWidth - 2 * PAGE_GUTTER);
  const left = Math.max(PAGE_GUTTER, Math.min(rect.right - width, window.innerWidth - PAGE_GUTTER - width));
  const height = Math.min(PANEL_HEIGHT, window.innerHeight * 0.6);
  // The sticky top bar covers the scroll padding at the top of the page (base.css).
  const barHeight = parseInt(getComputedStyle(document.documentElement).scrollPaddingTop, 10) || 0;
  const below = window.innerHeight - rect.bottom - PANEL_GAP - PAGE_GUTTER;
  const above = rect.top - PANEL_GAP - barHeight;
  if (below < height && above > below) {
    return { bottom: window.innerHeight - rect.top + PANEL_GAP, left, width, maxHeight: Math.min(height, above) };
  }
  return { top: rect.bottom + PANEL_GAP, left, width, maxHeight: Math.min(height, Math.max(below, 0)) };
}

// The items that a key can reach. Items of an inert list, such as the results of an earlier search, do not count.
function panelItems(panel: HTMLElement): HTMLElement[] {
  return Array.from(panel.querySelectorAll<HTMLElement>('input, [data-option]')).filter((item) => item.closest('[inert]') === null);
}

// ArrowUp and ArrowDown move between the field and the items of a panel, as in a list box.
function moveInPanel(event: ReactKeyboardEvent<HTMLElement>) {
  if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
  const items = panelItems(event.currentTarget);
  const at = items.findIndex((item) => item === document.activeElement);
  const next = items[Math.min(Math.max(at + (event.key === 'ArrowDown' ? 1 : -1), 0), items.length - 1)];
  if (next === undefined) return;
  event.preventDefault();
  next.focus();
}

// A panel that opens next to its button and covers the rows near it, so the table does not move. Escape and a press
// outside close it, and the focus goes back to the button.
export function Popover({ label, labelClassName, labelAria, onToggle, fixedHeight = false, children }: PopoverProps) {
  const [place, setPlace] = useState<Place>();
  const open = place !== undefined;
  const container = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const toggle = (next: boolean) => {
    setPlace(next && button.current !== null ? panelPlace(button.current) : undefined);
    onToggle?.(next);
  };
  const close = () => {
    toggle(false);
    button.current?.focus();
  };
  // A press outside closes the panel. Focus goes back to the button, unless the press moved it to another control.
  // A press on text gives the focus to the body or to a container with tabIndex -1, such as the main element.
  useOutsidePress(container, () => {
    toggle(false);
    const active = document.activeElement;
    if (!(active instanceof HTMLElement) || active === document.body || active.tabIndex < 0) button.current?.focus({ preventScroll: true });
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
        // ArrowDown goes from the button into the open panel, for a panel with no search field.
        onKeyDown={(event) => {
          if (event.key !== 'ArrowDown' || panel.current === null) return;
          const first = panelItems(panel.current)[0];
          if (first === undefined) return;
          event.preventDefault();
          first.focus();
        }}
      >
        <span className={styles.label}>{label}</span>
      </button>
      {place === undefined ? null : (
        <div
          ref={panel}
          className={styles.panel}
          onKeyDown={moveInPanel}
          style={{
            top: place.top === undefined ? undefined : `${String(place.top)}px`,
            bottom: place.bottom === undefined ? undefined : `${String(place.bottom)}px`,
            left: `${String(place.left)}px`,
            width: `${String(place.width)}px`,
            height: fixedHeight ? `${String(place.maxHeight)}px` : undefined,
            maxHeight: fixedHeight ? undefined : `${String(place.maxHeight)}px`,
          }}
        >
          <PopoverClose value={close}>{children}</PopoverClose>
        </div>
      )}
    </div>
  );
}
