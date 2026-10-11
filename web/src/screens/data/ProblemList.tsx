import { useId, useState, type ReactNode } from 'react';
import { api } from '../../api/endpoints.ts';
import type { ValidationProblem } from '../../api/types.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import styles from './ProblemList.module.css';

// One line of a validation summary. "Show rows" expands the example rows.
export function ProblemLine({ text, problem }: { text: ReactNode; problem: ValidationProblem | undefined }) {
  const t = useT();
  const format = useFormat();
  const rowsId = useId();
  const [open, setOpen] = useState(false);
  const examples = problem?.examples ?? [];
  return (
    <li className={styles.line}>
      <div className={styles.lineHead}>
        <span>{text}</span>
        {examples.length === 0 ? null : (
          <button
            type="button"
            className="link-button"
            aria-expanded={open}
            aria-controls={rowsId}
            onClick={() => {
              setOpen(!open);
            }}
          >
            {open ? t('problems.hideRows') : t('problems.showRows')}
          </button>
        )}
      </div>
      {open ? (
        <ul id={rowsId} className={styles.examples}>
          {examples.map((example) => (
            <li key={example.source_row}>
              {t('problems.row', { row: format.count(example.source_row) })}
              {example.value === undefined ? '' : ': '}
              {example.value === undefined ? null : <span className="mono">{example.value}</span>}
            </li>
          ))}
        </ul>
      ) : null}
    </li>
  );
}

export function DownloadRejected({ importId }: { importId: string }) {
  const t = useT();
  const announce = useAnnounce();
  const [error, setError] = useState<unknown>(null);
  const download = async () => {
    setError(null);
    try {
      const name = await api.downloadRejectedRows(importId);
      announce(t('problems.downloaded', { name }));
    } catch (failure) {
      setError(failure);
    }
  };
  return (
    <div>
      <button type="button" className="button" onClick={() => void download()}>
        {t('problems.downloadRejected')}
      </button>
      {error === null ? null : <ProblemNote error={error} />}
    </div>
  );
}

// The rejected rows of an import, with the reason for each kind of problem.
export function ProblemList({ importId, problems, rejected }: { importId: string; problems: ValidationProblem[]; rejected: number }) {
  const t = useT();
  return (
    <>
      <ul className={styles.list}>
        {problems.map((problem) => (
          <ProblemLine
            key={`${problem.code}:${problem.field ?? ''}`}
            problem={problem}
            text={t('problems.generic', { count: problem.row_count, message: problem.message })}
          />
        ))}
      </ul>
      {rejected > 0 ? <DownloadRejected importId={importId} /> : null}
    </>
  );
}
