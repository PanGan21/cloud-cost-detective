import { useEffect, useRef, type RefObject } from 'react';

// Calls onOutside when the user presses anywhere outside the container, so open menus, drawers, and dialogs close.
export function useOutsidePress(container: RefObject<HTMLElement | null>, onOutside: () => void, enabled = true): void {
  const callback = useRef(onOutside);
  useEffect(() => {
    callback.current = onOutside;
  }, [onOutside]);

  useEffect(() => {
    if (!enabled) return;
    const onPointerDown = (event: PointerEvent) => {
      const element = container.current;
      if (element !== null && event.target instanceof Node && !element.contains(event.target)) callback.current();
    };
    document.addEventListener('pointerdown', onPointerDown, true);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true);
    };
  }, [container, enabled]);
}
