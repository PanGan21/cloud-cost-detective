import { useEffect } from 'react';
import type { MessageId } from '../../i18n/messages.ts';

export type MarkUnsaved = (part: string, changed: boolean) => void;

// Tells the screen whether a part has changes that are not saved. A part that goes away has none.
export function useUnsavedMark(onUnsaved: MarkUnsaved, part: string, changed: boolean) {
  useEffect(() => {
    onUnsaved(part, changed);
    return () => {
      onUnsaved(part, false);
    };
  }, [onUnsaved, part, changed]);
}

// For aria-describedby: the help text of a field, or its error in the same place (FieldNotes).
export function describedBy(id: string, problem: MessageId | undefined): string {
  return problem === undefined ? `${id}-help` : `${id}-error`;
}
