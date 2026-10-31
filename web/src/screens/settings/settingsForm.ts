import { useEffect } from 'react';

export type MarkUnsaved = (part: string, changed: boolean) => void;

// Tells the screen whether a part has unsaved changes. A part that disappears has none.
export function useUnsavedMark(onUnsaved: MarkUnsaved, part: string, changed: boolean) {
  useEffect(() => {
    onUnsaved(part, changed);
    return () => {
      onUnsaved(part, false);
    };
  }, [onUnsaved, part, changed]);
}
