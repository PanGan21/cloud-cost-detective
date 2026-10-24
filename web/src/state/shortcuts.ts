import { useEffect, useRef } from 'react';
import { firstValue, useGo, usePathname, useRawSearch } from './url.ts';

export const SENTENCE_START_ID = 'query-sentence-start';

let sentenceFocusPending = false;

// Explore calls this when it mounts, so that "/" from another screen lands in the query sentence.
export function takeSentenceFocusRequest(): boolean {
  const pending = sentenceFocusPending;
  sentenceFocusPending = false;
  return pending;
}

const GO_TARGETS: Record<string, string> = { o: '/', e: '/explore', f: '/findings', r: '/reports', d: '/data' };
const SEQUENCE_MS = 1500;

function isTyping(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return target.isContentEditable || ['INPUT', 'SELECT', 'TEXTAREA'].includes(target.tagName);
}

function moveRowFocus(step: 1 | -1): void {
  const rows = Array.from(document.querySelectorAll<HTMLElement>('[data-nav-row]'));
  if (rows.length === 0) return;
  const current = rows.findIndex((row) => row === document.activeElement);
  const next = current === -1 ? (step === 1 ? 0 : rows.length - 1) : Math.min(rows.length - 1, Math.max(0, current + step));
  const row = rows[next];
  row?.focus();
  row?.scrollIntoView({ block: 'nearest' });
}

// The keyboard shortcuts of section 13.4.3 that apply to the screens of this release.
// `openAsk` is undefined where the Ask button does not show, as on the first-start screen.
export function useShortcuts(showHelp: () => void, openAsk: (() => void) | undefined): void {
  const go = useGo();
  const pathname = usePathname();
  const search = useRawSearch();
  const overlayOpen = firstValue(search, 'records') !== undefined || firstValue(search, 'job') !== undefined;
  const goPending = useRef(0);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.altKey || isTyping(event.target)) return;
      if (Date.now() < goPending.current) {
        goPending.current = 0;
        const target = GO_TARGETS[event.key];
        if (target !== undefined) {
          event.preventDefault();
          go(target);
        }
        return;
      }
      switch (event.key) {
        case 'g':
          goPending.current = Date.now() + SEQUENCE_MS;
          break;
        case '/':
          event.preventDefault();
          if (pathname === '/explore') {
            document.getElementById(SENTENCE_START_ID)?.focus();
          } else {
            sentenceFocusPending = true;
            go('/explore');
          }
          break;
        case 'j':
          moveRowFocus(1);
          break;
        case 'k':
          moveRowFocus(-1);
          break;
        case 'a':
          // The records drawer and the job details open above the Ask panel, so the panel would open hidden under them.
          if (openAsk === undefined || overlayOpen) break;
          event.preventDefault();
          openAsk();
          break;
        case '?':
          event.preventDefault();
          showHelp();
          break;
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [go, pathname, showHelp, openAsk, overlayOpen]);
}
