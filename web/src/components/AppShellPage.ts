import { createContext, useContext, useEffect, useRef } from 'react';
import type { MessageId } from '../i18n/messages.ts';
import type { Translate } from '../i18n/t.ts';

// The first part of the path names the screen, for example "findings" in /findings/key.
const PAGE_NAMES: Record<string, MessageId> = {
  '': 'nav.overview',
  explore: 'nav.explore',
  findings: 'nav.findings',
  reports: 'nav.reports',
  data: 'nav.data',
  import: 'app.import',
  settings: 'nav.settings',
};

export function pageTitle(t: Translate, pathname: string, expired: boolean): string {
  const name = expired ? 'problem.expiredTitle' : (PAGE_NAMES[pathname.split('/')[1] ?? ''] ?? 'notFound.title');
  return t('app.title', { page: t(name) });
}

// The shell owns the title of the tab. A screen can name its page more precisely with useScreenTitle.
export const ScreenTitleContext = createContext<(page: string | undefined) => void>(() => undefined);

// Names the page in the tab while the screen shows, for example with the title of a finding. The app name follows it.
// The shell sets the title, so the title of the route never replaces it.
export function useScreenTitle(page: string | undefined) {
  const setPage = useContext(ScreenTitleContext);
  useEffect(() => {
    setPage(page);
    return () => {
      setPage(undefined);
    };
  }, [setPage, page]);
}

// Names the page in the browser tab. After a change of screen, focus moves to the content,
// unless the new screen already put it there, so that the next Tab starts in the new screen.
export function usePageChange(title: string, pathname: string) {
  useEffect(() => {
    document.title = title;
  }, [title]);
  const previous = useRef(pathname);
  useEffect(() => {
    if (previous.current === pathname) return;
    previous.current = pathname;
    // The old screen can still show while the new one loads, so focus goes to the content, not to a heading.
    const main = document.getElementById('main');
    if (main === null || main.contains(document.activeElement)) return;
    main.focus({ preventScroll: true });
  }, [pathname]);
}
