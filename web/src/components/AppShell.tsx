import { Outlet } from '@tanstack/react-router';
import { useCallback, useState, type DragEvent } from 'react';
import { useConnectionProblem, useWorkspace } from '../api/queries.ts';
import { useT } from '../i18n/t.ts';
import { useShortcuts } from '../state/shortcuts.ts';
import { firstValue, usePathname, useRawSearch } from '../state/url.ts';
import { useStartImport } from '../state/useStartImport.ts';
import styles from './AppShell.module.css';
import { pageTitle, usePageChange } from './AppShellPage.ts';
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
  usePageChange(pageTitle(t, pathname, expired), pathname);
  if (expired) return <ExpiredLink />;
  return <Shell network={problem === 'network'} />;
}

// The server makes a new access token at each start, so this page can only send the user back to the terminal.
function ExpiredLink() {
  const t = useT();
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
      {network ? (
        <div className={styles.connection} role="alert">
          <p className={styles.connectionDetail}>{t('problem.network')}</p>
          <p>{t('problem.networkFix')}</p>
        </div>
      ) : null}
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
