import { useCallback, useEffect, useRef } from 'react';

type Target = () => HTMLElement | null | undefined;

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
    if (active === null || active === document.body) target()?.focus();
  }, [change]);
  return useCallback((target: Target) => {
    pending.current = target;
  }, []);
}
