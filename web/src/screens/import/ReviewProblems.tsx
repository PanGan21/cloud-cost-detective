import { useId, useState } from 'react';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { CommitRequest, ConflictChoice, ImportDetail, ValidationProblem } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { partitionName } from '../data/importLabels.ts';
import { DownloadRejected, ProblemLine } from '../data/ProblemList.tsx';
import { problemKey, problemRows, problemSentence } from '../data/problemRows.ts';
import { fieldSpec } from './mappingFields.ts';
import styles from './ImportFlow.module.css';

interface ReviewProblemsProps {
  detail: ImportDetail;
  onCommitting: (jobId: string) => void;
  onBack: () => void;
  // The import changed state elsewhere, for example in another tab.
  onStale: () => void;
}

// The rows of the file, whatever happened to them.
function fileRows(detail: ImportDetail): number {
  return detail.rows_new + detail.rows_duplicate + detail.rows_conflict + detail.rows_rejected;
}

// A problem that is true for the whole file has no rows to show. Examples are a field that the mapping does not
// have, or an optional field that is empty in every row.
function fileNote(problem: ValidationProblem, detail: ImportDetail, t: Translate): string | undefined {
  if (problem.code === 'charge_category_inferred' && !(detail.mapping?.fields ?? []).some((item) => item.field === 'ChargeCategory')) {
    return t('review.chargeTypeNotInFile');
  }
  if (problem.code === 'optional_field_empty' && problem.row_count === fileRows(detail) && problem.field !== undefined) {
    const spec = fieldSpec(problem.field);
    return t('problems.emptyInFile', {
      field: spec === undefined ? problem.field : t(spec.label),
    });
  }
  return undefined;
}

// Step 3: a short summary of what the commit does, and the question about restated charges.
export function ReviewProblems({ detail, onCommitting, onBack, onStale }: ReviewProblemsProps) {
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
  const duplicatesInConflict = conflicted.reduce((sum, partition) => sum + partition.rows_duplicate, 0);
  const replacedDuplicates = choice === 'replace' ? duplicatesInConflict : 0;
  const counts = {
    replace: validation.rows_ready + detail.rows_conflict + duplicatesInConflict,
    skip: validation.rows_ready,
  };
  const rowsToImport = conflicts ? counts[choice === 'replace' ? 'replace' : 'skip'] : validation.rows_ready;
  const kind = detail.kind;
  const importLabel = (count: number) => (count === 0 ? t('review.nothingNew') : t('review.import', { count, kind }));
  const skippedDuplicates = detail.rows_duplicate - replacedDuplicates;
  const replacedRecords = format.list(
    conflicted.map((partition) => t('review.replaceRecords', { count: partition.active_records, partition: partitionName(partition, format, t) })),
  );
  const errors = validation.problems.filter((problem) => problem.level === 'error');
  // The samples that differ from the workspace are a part of the duplicates, so their line follows the duplicates line.
  const differs = validation.problems.find((problem) => problem.code === 'differs_from_workspace');
  const others = validation.problems.filter(
    (problem) => problem.level !== 'error' && problem.code !== 'multiple_currencies' && problem !== differs,
  );
  const sentenceOptions = { zone: detail.source_time_zone, formatDate: format.date };

  const commit = async () => {
    setBusy(true);
    setError(null);
    const request: CommitRequest = conflicts ? { conflict_choice: choice } : {};
    // The button stays off after a success: the flow moves to the import step while the job starts.
    try {
      onCommitting((await api.commitImport(detail.id, request)).job.id);
    } catch (failure) {
      setBusy(false);
      setError(failure);
      // The import can have changed elsewhere, so the flow loads it again. If its state changed, the flow shows
      // where it is now. If not, for example while a job works on it, this step stays with the error.
      if (failure instanceof ApiError && failure.status === 409) onStale();
    }
  };

  return (
    <div className={styles.step}>
      <h2 className="section-heading" tabIndex={-1}>
        {t('review.title')}
      </h2>
      <p className={styles.ready}>{t('review.ready', { count: rowsToImport, kind })}</p>
      {conflicts ? (
        <div className={styles.conflicts}>
          <ul className={styles.problemLines}>
            <ProblemLine
              text={<span className={styles.legendText}>{t('review.changed', { count: detail.rows_conflict, months })}</span>}
              rows={{
                examples: detail.conflict_examples ?? [],
                total: detail.rows_conflict,
                kind: detail.kind,
                valueLabel: 'review.costBefore',
                changedOf: detail.id,
              }}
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
                <span className={cx('small-note', styles.radioHelp)}>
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

      <ul className={styles.problemLines}>
        {detail.rows_rejected > 0 ? <ProblemLine text={t('review.errors', { count: detail.rows_rejected })} /> : null}
        {/* Each reason has its own line, also when all errors have one reason. */}
        {errors.map((problem) => (
          <ProblemLine
            key={problemKey(problem)}
            text={problemSentence(problem, t, sentenceOptions)}
            rows={problemRows(problem, kind)}
          />
        ))}
        {/* The line stays with both choices, so that the page does not move when the choice changes. */}
        {detail.rows_duplicate > 0 ? (
          <ProblemLine
            text={
              skippedDuplicates > 0
                ? t('review.duplicates', { count: skippedDuplicates, kind })
                : t('review.duplicatesReplaced', {
                    count: detail.rows_duplicate,
                  })
            }
          />
        ) : null}
        {differs === undefined ? null : <ProblemLine text={problemSentence(differs, t, sentenceOptions)} />}
        {others.map((problem) => {
          const note = fileNote(problem, detail, t);
          return note === undefined ? (
            <ProblemLine key={problemKey(problem)} text={problemSentence(problem, t, sentenceOptions)} rows={problemRows(problem, kind)} />
          ) : (
            <ProblemLine key={problemKey(problem)} text={note} />
          );
        })}
        {validation.currencies.length > 1 ? (
          <ProblemLine
            text={t('review.currencies', {
              count: validation.currencies.length,
              currencies: format.list(validation.currencies),
            })}
          />
        ) : null}
      </ul>
      {detail.rows_rejected > 0 ? <DownloadRejected importId={detail.id} /> : null}

      {error === null ? null : <ProblemNote error={error} />}
      <div className={styles.footer}>
        <button type="button" className="button" disabled={busy} onClick={onBack}>
          {t('common.back')}
        </button>
        <button type="button" className="button button-primary" disabled={busy || rowsToImport === 0} onClick={() => void commit()}>
          <SameWidth shown={importLabel(rowsToImport)} others={conflicts ? [importLabel(counts.replace), importLabel(counts.skip)] : []} />
        </button>
      </div>
    </div>
  );
}

// The button keeps the width of its widest label, so that it does not move when the choice changes its label.
function SameWidth({ shown, others }: { shown: string; others: string[] }) {
  return (
    <span className={styles.sameWidth}>
      <span>{shown}</span>
      {others.map((other, index) => (
        <span key={index} aria-hidden="true" className={styles.widthCopy}>
          {other}
        </span>
      ))}
    </span>
  );
}
