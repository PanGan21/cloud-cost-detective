import { connectionProblemOf, useConnectionProblem } from '../api/queries.ts';
import type { JobError } from '../api/types.ts';
import { useT } from '../i18n/t.ts';
import { explainError } from './explainError.ts';
import styles from './ProblemNote.module.css';

function Note({ title, detail, fix }: { title: string | undefined; detail: string; fix: string | undefined }) {
  return (
    <div className={styles.note} role="alert">
      {title === undefined ? null : <p className={styles.title}>{title}</p>}
      <p>{detail}</p>
      {fix === undefined || fix === '' ? null : <p className={styles.fix}>{fix}</p>}
    </div>
  );
}

// Says what went wrong and how to fix it. Every failed request uses it.
// The app shell shows a connection problem once, so the note does not repeat it.
export function ProblemNote({ error, title }: { error: unknown; title?: string }) {
  const t = useT();
  const connection = useConnectionProblem();
  const { detail, fix } = explainError(error, t);
  if (connection !== undefined && connectionProblemOf(error) !== undefined) return null;
  return <Note title={title} detail={detail} fix={fix} />;
}

export function JobErrorNote({ error }: { error: JobError }) {
  return <Note title={error.title} detail={error.detail} fix={error.fix} />;
}

export function QueryStatus({ query }: { query: { isPending: boolean; isError: boolean; error: unknown } }) {
  const t = useT();
  if (query.isPending) return <p>{t('common.loading')}</p>;
  if (query.isError) return <ProblemNote error={query.error} />;
  return null;
}
