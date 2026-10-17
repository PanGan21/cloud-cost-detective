import { useEffect, useRef, useState } from 'react';
import { useFindings } from '../api/queries.ts';
import { useFormat } from '../format/useFormat.ts';
import { useT } from '../i18n/t.ts';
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
  { href: '/data', label: 'nav.data' },
] as const;

function isCurrent(pathname: string, sectionHref: string): boolean {
  return sectionHref === '/' ? pathname === '/' : pathname === sectionHref || pathname.startsWith(`${sectionHref}/`);
}

// On the first-start screen the bar shows the product name only.
export function TopBar({ minimal }: { minimal: boolean }) {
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
    <header ref={bar} className={styles.bar}>
      <div className={styles.row}>
        <AppLink href="/" className={styles.brand}>
          {t('app.name')}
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
            <nav id="main-navigation" aria-label={t('nav.label')} className={cx(styles.nav, menuOpen && styles.open)}>
              {SECTIONS.map((section) => (
                <AppLink
                  key={section.href}
                  href={section.href}
                  className={styles.navLink}
                  aria-current={isCurrent(pathname, section.href) ? 'page' : undefined}
                >
                  {t(section.label)}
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
                {t('nav.settings')}
              </AppLink>
            </nav>
            <div className={cx(styles.status, menuOpen && styles.open)} data-testid="coverage-status">
              <CoverageLine />
            </div>
          </>
        )}
      </div>
    </header>
  );
}

// The open count next to Findings. Its space is kept while it loads, so the links after it do not move.
function OpenCount() {
  const t = useT();
  const format = useFormat();
  const open = useFindings({ status: 'open', limit: 1 }).data?.counts.open;
  return (
    <span className={styles.count}>
      {open === undefined ? null : (
        <>
          <span aria-hidden="true">({format.count(open)})</span>
          <span className="sr-only">{t('nav.openFindings', { count: open })}</span>
        </>
      )}
    </span>
  );
}
