import { Outlet } from '@tanstack/react-router';
import { useCallback, useState, type DragEvent } from 'react';
import { useWorkspace } from '../api/queries.ts';
import { useT } from '../i18n/t.ts';
import { useShortcuts } from '../state/shortcuts.ts';
import { firstValue, usePathname, useRawSearch } from '../state/url.ts';
import { useStartImport } from '../state/useStartImport.ts';
import styles from './AppShell.module.css';
import { hasFiles } from './dragFiles.ts';
import { StartStatus } from './ImportStart.tsx';
import { JobDetails, JobLine } from './JobProgress.tsx';
import { RecordsDrawer } from './RecordsDrawer.tsx';
import { ShortcutsDialog } from './ShortcutsDialog.tsx';
import { TopBar } from './TopBar.tsx';
import { cx } from './cx.ts';

export function AppShell() {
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
