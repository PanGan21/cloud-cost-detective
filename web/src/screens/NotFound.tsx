import { AppLink } from '../components/AppLink.tsx';
import { useScreenTitle } from '../components/AppShellPage.ts';
import { useT } from '../i18n/t.ts';

export function NotFound() {
  const t = useT();
  // The first part of the path can name a screen, as in /data/resources, so the screen names the page itself.
  useScreenTitle(t('notFound.title'));
  return (
    <div className="page">
      <h1 className="screen-title">{t('notFound.title')}</h1>
      <p>{t('notFound.text')}</p>
      <p>
        <AppLink href="/">{t('notFound.action')}</AppLink>
      </p>
    </div>
  );
}
