import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { cx } from './cx.ts';

interface TableFrameProps {
  // The name of the table for screen readers, for example "Records table".
  label: string;
  className?: string | undefined;
  style?: CSSProperties | undefined;
  children: ReactNode;
}

// The frame of a table that scrolls inside its own box (section 13.7). When the table is wider or taller than the frame,
// the frame takes focus and has a name, so that keyboard users can scroll it. A frame that does not scroll adds no tab stop.
export function TableFrame({ label, className, style, children }: TableFrameProps) {
  const frame = useRef<HTMLDivElement>(null);
  const [scrolls, setScrolls] = useState(false);
  useEffect(() => {
    const element = frame.current;
    if (element === null || typeof ResizeObserver === 'undefined') return;
    // The observer reports each size at once when it starts, so it also gives the first state.
    const observer = new ResizeObserver(() => {
      setScrolls(element.scrollWidth > element.clientWidth || element.scrollHeight > element.clientHeight);
    });
    observer.observe(element);
    if (element.firstElementChild !== null) observer.observe(element.firstElementChild);
    return () => {
      observer.disconnect();
    };
  }, []);
  return (
    <div
      ref={frame}
      className={cx('table-frame', className)}
      style={style}
      tabIndex={scrolls ? 0 : undefined}
      role={scrolls ? 'region' : undefined}
      aria-label={scrolls ? label : undefined}
    >
      {children}
    </div>
  );
}
