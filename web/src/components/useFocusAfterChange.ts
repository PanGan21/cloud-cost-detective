import { useCallback, useEffect, useRef } from 'react';

type Target = () => HTMLElement | null | undefined;

// A plain focus() scrolls a sticky element to its place in the page flow, so the page jumps although the element is
// in view. Focus moves without a scroll, and the page scrolls only to a target that is out of view.
// The sticky top bar covers the scroll padding at the top of the page (base.css), so a target there is out of view.
function focusInView(element: HTMLElement): void {
  element.focus({ preventScroll: true });
  const box = element.getBoundingClientRect();
  const top = parseInt(getComputedStyle(document.documentElement).scrollPaddingTop, 10) || 0;
  if (box.top < top || box.bottom > window.innerHeight) element.scrollIntoView({ block: 'nearest' });
}

// An action can remove the control that has focus, and then focus falls to the page body.
// The returned function asks to move focus to the target after the next change of `change`.
// Focus moves only when it fell to the body, so a control that the user went to keeps it.
export function useFocusAfterChange(change: unknown): (target: Target) => void {
  const pending = useRef<Target | null>(null);
  useEffect(() => {
    const target = pending.current;
    if (target === null) return;
    pending.current = null;
    const active = document.activeElement;
    if (active !== null && active !== document.body) return;
    const element = target();
    if (element !== null && element !== undefined) focusInView(element);
  }, [change]);
  return useCallback((target: Target) => {
    pending.current = target;
  }, []);
}
