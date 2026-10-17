import { useId, useState } from 'react';
import { api } from '../../api/endpoints.ts';
import type { CommitRequest, ConflictChoice, ImportDetail, ValidationProblem } from '../../api/types.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { partitionName } from '../data/importLabels.ts';
import { DownloadRejected, ProblemLine } from '../data/ProblemList.tsx';
import { problemRows, problemSentence } from '../data/problemRows.ts';
import styles from './ImportFlow.module.css';

interface ReviewProblemsProps {
  detail: ImportDetail;
  onCommitting: (jobId: string) => void;
  onBack: () => void;
}

// A problem of a field that the mapping does not have is true for the whole file, so it has no rows to show.
function isFileNote(problem: ValidationProblem, detail: ImportDetail): boolean {
  return problem.code === 'charge_category_inferred' && !(detail.mapping?.fields ?? []).some((item) => item.field === 'ChargeCategory');
}

function problemText(problem: ValidationProblem, t: Translate): string {
  if (problem.code === 'optional_field_empty' && problem.field === 'ResourceId') {
    return t('review.noResourceId', { count: problem.row_count });
  }
  return problemSentence(problem, t);
}

// Step 3: a short summary of what the commit does, and the question about restated charges.
export function ReviewProblems({ detail, onCommitting, onBack }: ReviewProblemsProps) {
  const t = useT();
  const format = useFormat();
  const choiceName = useId();
  const [choice, setChoice] = useState<ConflictChoice>('replace');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const validation = detail.validation;
  if (validation === undefined) return <p>{t('review.notChecked')}</p>;

  const conflicts = detail.rows_conflict > 0;
  const conflicted = detail.partitions.filter((partition) => partition.rows_conflict > 0);
  const months = format.list(
    [...new Set(conflicted.map((partition) => format.month(partition.billing_period_start)))],
  );
  const partitions = format.list(
    conflicted.map((partition) => partitionName(partition, format, t)),
  );
  // rows_ready counts new rows only. A replacement also writes the conflict and duplicate rows of the replaced partitions.
  const replacedDuplicates = choice === 'replace' ? conflicted.reduce((sum, partition) => sum + partition.rows_duplicate, 0) : 0;
  const replacedConflicts = choice === 'replace' ? detail.rows_conflict : 0;
  const rowsToImport = validation.rows_ready + replacedConflicts + replacedDuplicates;
  const skippedDuplicates = detail.rows_duplicate - replacedDuplicates;
  const replacedRecords = format.list(
    conflicted.map((partition) => t('review.replaceRecords', { count: partition.active_records, partition: partitionName(partition, format, t) })),
  );
  const errors = validation.problems.filter((problem) => problem.level === 'error');
  const others = validation.problems.filter((problem) => problem.level !== 'error' && problem.code !== 'multiple_currencies');

  const commit = async () => {
    setBusy(true);
    setError(null);
    const request: CommitRequest = conflicts ? { conflict_choice: choice } : {};
    // The button stays off after a success: the flow moves to the import step while the job starts.
    try {
      onCommitting((await api.commitImport(detail.id, request)).job.id);
    } catch (failure) {
      setError(failure);
      setBusy(false);
    }
  };

  return (
    <div className={styles.step}>
      <h2 className="section-heading" tabIndex={-1}>
        {t('review.title')}
      </h2>
      <p className={styles.ready}>{t('review.ready', { count: rowsToImport })}</p>
      <ul className={styles.problemLines}>
        {detail.rows_rejected > 0 ? <ProblemLine text={t('review.errors', { count: detail.rows_rejected })} /> : null}
        {/* Each reason has its own line, also when all errors have one reason. */}
        {errors.map((problem) => (
          <ProblemLine key={`${problem.code}:${problem.field ?? ''}`} text={problemText(problem, t)} rows={problemRows(problem, detail.id)} />
        ))}
        {/* The line stays with both choices, so that the page does not move when the choice changes. */}
        {detail.rows_duplicate > 0 ? (
          <ProblemLine
            text={
              skippedDuplicates > 0
                ? t('review.duplicates', { count: skippedDuplicates })
                : t('review.duplicatesReplaced', { count: detail.rows_duplicate })
            }
          />
        ) : null}
        {others.map((problem) =>
          isFileNote(problem, detail) ? (
            <ProblemLine key={`${problem.code}:${problem.field ?? ''}`} text={t('review.chargeTypeNotInFile')} />
          ) : (
            <ProblemLine key={`${problem.code}:${problem.field ?? ''}`} text={problemText(problem, t)} rows={problemRows(problem, detail.id)} />
          ),
        )}
        {validation.currencies.length > 1 ? (
          <ProblemLine
            text={t('review.currencies', { count: validation.currencies.length, currencies: format.list(validation.currencies) })}
          />
        ) : null}
      </ul>
      {detail.rows_rejected > 0 ? <DownloadRejected importId={detail.id} /> : null}

      {conflicts ? (
        <div className={styles.conflicts}>
          <ul className={styles.problemLines}>
            <ProblemLine
              text={<span className={styles.legendText}>{t('review.changed', { count: detail.rows_conflict, months })}</span>}
              rows={{ examples: detail.conflict_examples ?? [], total: detail.rows_conflict, valueLabel: 'review.costBefore' }}
            />
          </ul>
          <fieldset className={styles.choices}>
            <legend>{t('review.restateQuestion')}</legend>
            <label className={styles.radio}>
              <input
                type="radio"
                name={choiceName}
                checked={choice === 'replace'}
                onChange={() => {
                  setChoice('replace');
                }}
              />
              <span>
                {t('review.replace', { partitions })}
                <span className="small-note">
                  {' '}
                  {t('review.replaceWarning', { records: replacedRecords })} {t('review.replaceHelp')}
                </span>
              </span>
            </label>
            <label className={styles.radio}>
              <input
                type="radio"
                name={choiceName}
                checked={choice === 'skip'}
                onChange={() => {
                  setChoice('skip');
                }}
              />
              <span>{t('review.skip', { count: detail.rows_conflict })}</span>
            </label>
          </fieldset>
        </div>
      ) : null}

      {error === null ? null : <ProblemNote error={error} />}
      <div className={styles.footer}>
        <button type="button" className="button" disabled={busy} onClick={onBack}>
          {t('common.back')}
        </button>
        <button type="button" className="button button-primary" disabled={busy || rowsToImport === 0} onClick={() => void commit()}>
          {t('review.import', { count: rowsToImport })}
        </button>
      </div>
    </div>
  );
}

