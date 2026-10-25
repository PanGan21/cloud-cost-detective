import { useEffect, useRef, type RefObject } from 'react';

// Calls onOutside when the user presses anywhere outside the container, so open menus, drawers, and dialogs close.
// A container whose closing moves the page uses 'click'. The click then still reaches the element under the pointer,
// because the capture phase closes the container before the target reacts. A floating menu can use 'pointerdown'.
export function useOutsidePress(
  container: RefObject<HTMLElement | null>,
  onOutside: () => void,
  enabled = true,
  on: 'pointerdown' | 'click' = 'pointerdown',
): void {
  const callback = useRef(onOutside);
  useEffect(() => {
    callback.current = onOutside;
  }, [onOutside]);

  useEffect(() => {
    if (!enabled) return;
    const onPress = (event: Event) => {
      const element = container.current;
      const target = event.target;
      if (element === null || !(target instanceof Node) || !target.isConnected) return;
      if (!element.contains(target)) callback.current();
    };
    document.addEventListener(on, onPress, true);
    return () => {
      document.removeEventListener(on, onPress, true);
    };
  }, [container, enabled, on]);
}
