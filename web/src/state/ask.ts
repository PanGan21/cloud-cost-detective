import { useCallback, useSyncExternalStore } from 'react';
import { useOverlayParam } from './url.ts';

export const ASK_FIELD_ID = 'ask-question';

// The Ask panel lives in ?ask=1, so the browser back button closes it (section 13.9.2).
// When the panel is already open, "open" puts focus in the question field instead of a second history entry.
export function useAskOverlay(): { isOpen: boolean; open: () => void; close: () => void } {
  const overlay = useOverlayParam('ask');
  const isOpen = overlay.value !== undefined;
  const { open: openOverlay, close } = overlay;
  const open = useCallback(() => {
    if (isOpen) {
      document.getElementById(ASK_FIELD_ID)?.focus();
      return;
    }
    openOverlay('1');
  }, [isOpen, openOverlay]);
  return { isOpen, open, close };
}

// Whether a question runs, for the Ask button in the top bar. The Ask panel owns the question and sets it.
let askRunning = false;
const runningListeners = new Set<() => void>();

export function setAskRunning(value: boolean): void {
  if (askRunning === value) return;
  askRunning = value;
  for (const listener of runningListeners) listener();
}

function subscribeRunning(listener: () => void): () => void {
  runningListeners.add(listener);
  return () => {
    runningListeners.delete(listener);
  };
}

export function useAskRunning(): boolean {
  return useSyncExternalStore(subscribeRunning, () => askRunning);
}
