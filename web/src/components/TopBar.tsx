import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useFindings } from '../api/queries.ts';
import { useFormat } from '../format/useFormat.ts';
import { useT } from '../i18n/t.ts';
import { useAskOverlay, useAskRunning } from '../state/ask.ts';
import { usePathname } from '../state/url.ts';
import { AppLink } from './AppLink.tsx';
import { CoverageLine } from './CoverageLine.tsx';
import styles from './TopBar.module.css';
import { cx } from './cx.ts';
import { useOutsidePress } from './useOutsidePress.ts';

const SECTIONS = [
  { href: '/', label: 'nav.overview' },
  { href: '/explore', label: 'nav.explore' },
  { href: '/findings', label: 'nav.findings' },
  { href: '/reports', label: 'nav.reports' },
  { href: '/data', label: 'nav.data' },
] as const;

function isCurrent(pathname: string, sectionHref: string): boolean {
  return sectionHref === '/' ? pathname === '/' : pathname === sectionHref || pathname.startsWith(`${sectionHref}/`);
}

// On the first-start screen the bar shows the product name only. The children, such as the job line, are part of the banner landmark.
export function TopBar({ minimal, children }: { minimal: boolean; children?: ReactNode }) {
  const t = useT();
  const pathname = usePathname();
  // The menu remembers the page where it opened, so it closes after a navigation.
  const [menuOpenOn, setMenuOpenOn] = useState<string | null>(null);
  const menuOpen = menuOpenOn === pathname;
  const bar = useRef<HTMLElement>(null);
  useOutsidePress(
    bar,
    () => {
      setMenuOpenOn(null);
    },
    menuOpen,
    'click',
  );
  const menuButton = useRef<HTMLButtonElement>(null);
  const nav = useRef<HTMLElement>(null);
  const status = useRef<HTMLDivElement>(null);
  const inMenu = (target: Node) =>
    [menuButton.current, nav.current, status.current].some((part) => part?.contains(target) === true);
  useEffect(() => {
    if (!menuOpen) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) return;
      event.preventDefault();
      setMenuOpenOn(null);
      menuButton.current?.focus();
    };
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [menuOpen]);
  return (
    <header
      ref={bar}
      className={styles.bar}
      onBlur={(event) => {
        // Focus that leaves the menu and its button closes the menu, as a press outside does. The brand link is outside.
        if (menuOpen && event.relatedTarget !== null && !inMenu(event.relatedTarget)) setMenuOpenOn(null);
      }}
    >
      <div className={styles.row}>
        {/* The narrowest bar has room for the short name only. The full name stays the name of the link. */}
        <AppLink href="/" className={styles.brand} data-short={t('app.shortName')}>
          <span className={styles.brandFull}>{t('app.name')}</span>
        </AppLink>
        {minimal ? null : (
          <>
            <button
              ref={menuButton}
              type="button"
              className={cx('button', styles.menuButton)}
              aria-expanded={menuOpen}
              aria-controls="main-navigation"
              onClick={() => {
                setMenuOpenOn(menuOpen ? null : pathname);
              }}
            >
              {t('nav.menu')}
            </button>
            <nav ref={nav} id="main-navigation" aria-label={t('nav.label')} className={cx(styles.nav, menuOpen && styles.open)}>
              {SECTIONS.map((section) => (
                <AppLink
                  key={section.href}
                  href={section.href}
                  className={styles.navLink}
                  aria-current={isCurrent(pathname, section.href) ? 'page' : undefined}
                >
                  <span className={styles.label} data-label={t(section.label)}>
                    {t(section.label)}
                  </span>
                  {/* The count keeps its room also in an empty workspace, so the first import does not move the links. */}
                  {section.href === '/findings' ? (
                    <>
                      {' '}
                      <OpenCount />
                    </>
                  ) : null}
                </AppLink>
              ))}
              <AppLink
                href="/settings"
                className={cx(styles.navLink, styles.settings)}
                aria-current={isCurrent(pathname, '/settings') ? 'page' : undefined}
              >
                <span className={styles.label} data-label={t('nav.settings')}>
                  {t('nav.settings')}
                </span>
              </AppLink>
            </nav>
            <div ref={status} className={cx(styles.status, menuOpen && styles.open)} data-testid="coverage-status">
              <CoverageLine />
            </div>
            <AskButton />
          </>
        )}
      </div>
      {children}
    </header>
  );
}

// Opens the Ask panel. It shows also when the AI assistant is off, and the panel then explains how to configure it.
function AskButton() {
  const t = useT();
  const ask = useAskOverlay();
  const running = useAskRunning() && !ask.isOpen;
  return (
    <button
      type="button"
      className={cx('button', styles.ask)}
      aria-haspopup="dialog"
      aria-expanded={ask.isOpen}
      aria-keyshortcuts="a"
      onClick={ask.open}
    >
      {t('ask.button')}
      {/* A question runs while the panel is closed. The dot sits inside the fixed width, so nothing moves. */}
      {running ? (
        <>
          <span className={styles.askDot} aria-hidden="true" />
          <span className="sr-only">{t('ask.buttonRunning')}</span>
        </>
      ) : null}
    </button>
  );
}

// A larger count shows as "99+", so the count keeps a fixed width.
const MAX_SHOWN_COUNT = 99;

// The open count next to Findings. It keeps its space while it loads, so the links after it do not move.
function OpenCount() {
  const t = useT();
  const format = useFormat();
  const open = useFindings({ status: 'open', limit: 1 }).data?.counts.open;
  return (
    <span className={styles.count}>
      {open === undefined || open === 0 ? null : (
        <>
          <span aria-hidden="true">({open > MAX_SHOWN_COUNT ? `${format.count(MAX_SHOWN_COUNT)}+` : format.count(open)})</span>
          <span className="sr-only">{t('nav.openFindings', { count: open })}</span>
        </>
      )}
    </span>
  );
}
