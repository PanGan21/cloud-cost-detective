import { useRouter, type ErrorComponentProps } from '@tanstack/react-router';
import { connectionProblemOf } from '../api/queries.ts';
import { ProblemNote } from '../components/ProblemNote.tsx';
import { useT } from '../i18n/t.ts';

// Shows inside the app shell when a screen fails, so the top bar stays.
// "Try again" loads the screen again. If the server did not answer, the router loads the route again.
// Else the screen file is gone, for example after an update of ccd, so only a reload of the page can help.
export function ScreenError({ error, reset }: ErrorComponentProps) {
  const t = useT();
  const router = useRouter();
  const tryAgain = () => {
    if (connectionProblemOf(error) !== 'network') {
      window.location.reload();
      return;
    }
    reset();
    void router.invalidate();
  };
  return (
    <div className="page">
      <h1 className="screen-title">{t('problem.screen')}</h1>
      <ProblemNote error={error} />
      <p>
        <button type="button" className="button" onClick={tryAgain}>
          {t('problem.tryAgain')}
        </button>
      </p>
    </div>
  );
}
