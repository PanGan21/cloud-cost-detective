import { Outlet, useLocation, useRouterState } from '@tanstack/react-router';
import { useCallback, useEffect, useRef, useState, type DragEvent } from 'react';
import { useConnectionProblem, useWorkspace } from '../api/queries.ts';
import { useT } from '../i18n/t.ts';
import { useShortcuts } from '../state/shortcuts.ts';
import { firstValue, usePathname, useRawSearch } from '../state/url.ts';
import { useStartImport } from '../state/useStartImport.ts';
import styles from './AppShell.module.css';
import { pageTitle, ScreenTitleContext, usePageChange } from './AppShellPage.ts';
import { rememberReturnPath } from './returnPath.ts';
import { hasFiles } from './dragFiles.ts';
import { StartStatus } from './ImportStart.tsx';
import { JobDetails, JobLine } from './JobProgress.tsx';
import { RecordsDrawer } from './RecordsDrawer.tsx';
import { ShortcutsDialog } from './ShortcutsDialog.tsx';
import { TopBar } from './TopBar.tsx';
import { cx } from './cx.ts';

export function AppShell() {
  const t = useT();
  const problem = useConnectionProblem();
  // The failed queries can leave the cache after the shell closes, but the token stays expired.
  const [expiredSeen, setExpiredSeen] = useState(false);
  if (problem === 'expired' && !expiredSeen) setExpiredSeen(true);
  const expired = expiredSeen || problem === 'expired';
  const pathname = usePathname();
  // Focus moves after the new screen shows. While a lazy screen loads, the old one stays, and its removal would drop focus to the body.
  const shown = useRouterState({
    select: (state) => state.resolvedLocation?.pathname ?? state.location.pathname,
  });
  const [screenTitle, setScreenTitle] = useState<string | undefined>(undefined);
  const title = screenTitle === undefined || expired ? pageTitle(t, pathname, expired) : t('app.title', { page: screenTitle });
  usePageChange(title, shown);
  if (expired) return <ExpiredLink />;
  return (
    <ScreenTitleContext value={setScreenTitle}>
      <Shell network={problem === 'network'} />
    </ScreenTitleContext>
  );
}

// The server makes a new access token at each start, so this page can only send the user back to the terminal.
// The tab remembers the link, so the app opens it again after the user opens the new address.
function ExpiredLink() {
  const t = useT();
  const href = useLocation({ select: (location) => location.href });
  useEffect(() => {
    rememberReturnPath(href);
  }, [href]);
  return (
    <div className={styles.shell}>
      <TopBar minimal />
      <main id="main" tabIndex={-1} className={styles.main}>
        <div className="page">
          <h1 className="screen-title">{t('problem.expiredTitle')}</h1>
          <p>{t('problem.expiredFix')}</p>
        </div>
      </main>
    </div>
  );
}

function Shell({ network }: { network: boolean }) {
  const t = useT();
  const workspace = useWorkspace();
  const pathname = usePathname();
  const search = useRawSearch();
  const start = useStartImport();
  const [helpOpen, setHelpOpen] = useState(false);
  const [dragging, setDragging] = useState(false);
  const showHelp = useCallback(() => {
    setHelpOpen(true);
  }, []);
  useShortcuts(showHelp);

  const drawerOpen = firstValue(search, 'records') !== undefined || firstValue(search, 'job') !== undefined;
  const minimal = workspace.data?.empty === true && pathname === '/';

  // A file dropped anywhere on the page starts the import flow.
  const onDragOver = (event: DragEvent) => {
    if (!hasFiles(event)) return;
    event.preventDefault();
    setDragging(true);
  };
  const onDragLeave = (event: DragEvent) => {
    if (event.relatedTarget === null) setDragging(false);
  };
  const onDrop = (event: DragEvent) => {
    if (!hasFiles(event)) return;
    event.preventDefault();
    setDragging(false);
    const file = event.dataTransfer.files[0];
    if (file !== undefined) void start.upload(file);
  };

  return (
    <div
      className={styles.shell}
      onDragOver={onDragOver}
      onDragLeave={onDragLeave}
      onDrop={onDrop}
      onDropCapture={() => {
        setDragging(false);
      }}
    >
      <a href="#main" className={styles.skip}>
        {t('app.skip')}
      </a>
      <TopBar minimal={minimal} />
      {network ? <ConnectionMessage /> : null}
      <JobLine />
      {start.state.status === 'idle' ? null : (
        <div className={styles.banner}>
          <StartStatus state={start.state} />
        </div>
      )}
      <main id="main" tabIndex={-1} className={cx(styles.main, drawerOpen && styles.withDrawer)}>
        <Outlet />
      </main>
      <RecordsDrawer />
      <JobDetails />
      {helpOpen ? (
        <ShortcutsDialog
          onClose={() => {
            setHelpOpen(false);
          }}
        />
      ) : null}
      {dragging ? (
        <div className={styles.dropOverlay} aria-hidden="true">
          <p>{t('start.dropAnywhere')}</p>
        </div>
      ) : null}
    </div>
  );
}

// The message sits in the page flow under the top bar, so it covers nothing at the top of the page.
// It stays while the page scrolls, so the page keeps its height in --connection-height, and the
// scroll padding keeps a focused control below it.
function ConnectionMessage() {
  const t = useT();
  const message = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const element = message.current;
    if (element === null) return;
    const root = document.documentElement;
    const update = () => {
      root.style.setProperty('--connection-height', `${String(element.offsetHeight)}px`);
    };
    update();
    const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(update);
    observer?.observe(element);
    return () => {
      observer?.disconnect();
      root.style.removeProperty('--connection-height');
    };
  }, []);
  return (
    <div ref={message} className={styles.connection} role="alert">
      <p>
        <strong className={styles.connectionDetail}>{t('problem.network')}</strong> {t('problem.networkFix')}
      </p>
    </div>
  );
}
