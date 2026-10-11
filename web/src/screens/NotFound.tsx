import { AppLink } from '../components/AppLink.tsx';
import { useT } from '../i18n/t.ts';

export function NotFound() {
  const t = useT();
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
