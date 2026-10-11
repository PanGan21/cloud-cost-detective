import { useState } from 'react';
import { useT } from '../i18n/t.ts';
import { usePathname } from '../state/url.ts';
import { AppLink } from './AppLink.tsx';
import { CoverageLine } from './CoverageLine.tsx';
import styles from './TopBar.module.css';
import { cx } from './cx.ts';

const SECTIONS = [
  { href: '/', label: 'nav.overview' },
  { href: '/explore', label: 'nav.explore' },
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
  return (
    <header className={styles.bar}>
      <div className={styles.row}>
        <AppLink href="/" className={styles.brand}>
          {t('app.name')}
        </AppLink>
        {minimal ? null : (
          <>
            <button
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
                </AppLink>
              ))}
            </nav>
          </>
        )}
      </div>
      {minimal ? null : (
        <div className={styles.secondRow}>
          <CoverageLine />
          <AppLink
            href="/settings"
            className={styles.settings}
            title={t('nav.settings')}
            aria-current={isCurrent(pathname, '/settings') ? 'page' : undefined}
          >
            <span aria-hidden="true">⚙</span>
            <span className="sr-only">{t('nav.settings')}</span>
          </AppLink>
        </div>
      )}
    </header>
  );
}
