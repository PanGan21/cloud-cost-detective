import type { ErrorComponentProps } from '@tanstack/react-router';
import { ProblemNote } from '../components/ProblemNote.tsx';
import { useT } from '../i18n/t.ts';

// Shows inside the app shell when a screen fails, so the top bar stays.
export function ScreenError({ error }: ErrorComponentProps) {
  const t = useT();
  return (
    <div className="page">
      <h1 className="screen-title">{t('problem.screen')}</h1>
      <ProblemNote error={error} />
    </div>
  );
}
