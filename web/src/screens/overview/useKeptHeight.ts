import { useCallback, useRef } from 'react';

// The element keeps the largest height that it had at the current width. A shorter answer, or a bridge with fewer
// rows, then leaves its room in place, so the parts below it never move when a control changes. A new width starts again.
export function useKeptHeight(): (element: HTMLElement | null) => void {
  const observer = useRef<ResizeObserver | null>(null);
  return useCallback((element: HTMLElement | null) => {
    observer.current?.disconnect();
    observer.current = null;
    // Without ResizeObserver, for example in a test, the element simply has its own height.
    if (element === null || typeof ResizeObserver === 'undefined') return;
    let width = 0;
    let kept = 0;
    const resize = new ResizeObserver(([entry]) => {
      if (entry === undefined) return;
      const box = entry.borderBoxSize[0];
      if (box === undefined) return;
      if (box.inlineSize !== width) {
        width = box.inlineSize;
        element.style.minHeight = '';
        kept = element.offsetHeight;
      }
      kept = Math.max(kept, element.offsetHeight);
      element.style.minHeight = `${String(kept)}px`;
    });
    resize.observe(element);
    observer.current = resize;
  }, []);
}
