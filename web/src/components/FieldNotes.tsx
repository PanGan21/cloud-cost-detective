import { useLayoutEffect, useRef, useState, type CSSProperties, type RefObject } from 'react';
import { cx } from './cx.ts';
import styles from './FieldNotes.module.css';

// The help text of a field, or its error in the same place. The place keeps the height of the help text, so the fields
// below do not move. A longer error shows as many lines as the help text has, and all its lines while the field has
// the focus.
export function FieldNotes({ id, help, problem }: { id: string; help: string; problem: string | undefined }) {
  const helpRef = useRef<HTMLParagraphElement>(null);
  const lines = useLineCount(helpRef, problem !== undefined);
  return (
    <div className={styles.fieldNote}>
      <p ref={helpRef} id={`${id}-help`} className={cx('small-note', problem !== undefined && styles.hiddenNote)}>
        {help}
      </p>
      {problem === undefined ? null : (
        <p
          id={`${id}-error`}
          className={cx('field-error', lines !== undefined && styles.clampedError)}
          style={lines === undefined ? undefined : ({ '--lines': lines } as CSSProperties)}
        >
          {problem}
        </p>
      )}
    </div>
  );
}

// The number of lines of the help text while an error shows. Undefined with no layout, for example in a test.
function useLineCount(ref: RefObject<HTMLParagraphElement | null>, active: boolean): number | undefined {
  const [lines, setLines] = useState<number>();
  useLayoutEffect(() => {
    const element = ref.current;
    if (!active || element === null) return undefined;
    const measure = () => {
      const lineHeight = Number.parseInt(getComputedStyle(element).lineHeight, 10);
      const height = element.getBoundingClientRect().height;
      setLines(lineHeight > 0 && height > 0 ? Math.max(1, Math.round(height / lineHeight)) : undefined);
    };
    measure();
    if (typeof ResizeObserver === 'undefined') return undefined;
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => {
      observer.disconnect();
    };
  }, [ref, active]);
  return active ? lines : undefined;
}
