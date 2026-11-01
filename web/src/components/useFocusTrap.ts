import { useEffect, useRef, type RefObject } from 'react';

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

// Open panels, the newest last. Only the newest one answers keys, so Escape closes one panel at a time.
const openPanels: HTMLElement[] = [];

// Keeps Tab inside the container, closes it with Escape, and returns focus to the trigger when it closes.
// The trap reads the keys on the document, so they still work when focus leaves the panel, for example after a button becomes disabled.
// `initial` takes the focus when the container opens. Without it, the first control does.
export function useFocusTrap(container: RefObject<HTMLElement | null>, onClose: () => void, initial?: RefObject<HTMLElement | null>): void {
  const closeRef = useRef(onClose);
  useEffect(() => {
    closeRef.current = onClose;
  }, [onClose]);

  useEffect(() => {
    const element = container.current;
    if (element === null) return;
    const trigger = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const focusables = () => Array.from(element.querySelectorAll<HTMLElement>(FOCUSABLE));
    (initial?.current ?? focusables()[0] ?? element).focus();
    openPanels.push(element);

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || openPanels[openPanels.length - 1] !== element) return;
      if (event.key === 'Escape') {
        event.preventDefault();
        closeRef.current();
        return;
      }
      if (event.key !== 'Tab') return;
      const items = focusables();
      const first = items[0];
      const last = items[items.length - 1];
      if (first === undefined || last === undefined) {
        event.preventDefault();
        element.focus();
        return;
      }
      const active = document.activeElement;
      if (!(active instanceof Node) || !element.contains(active)) {
        event.preventDefault();
        (event.shiftKey ? last : first).focus();
      } else if (event.shiftKey && (active === first || active === element)) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && active === last) {
        event.preventDefault();
        first.focus();
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
      openPanels.splice(openPanels.indexOf(element), 1);
      if (trigger?.isConnected === true) trigger.focus();
    };
  }, [container, initial]);
}
