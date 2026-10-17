import type { MouseEvent } from 'react';

// A left click without a modifier key. Other clicks keep browser behavior, for example "open in new tab".
export function isPlainClick(event: MouseEvent): boolean {
  return event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey;
}
