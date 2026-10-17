import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useState, type ReactNode } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useActiveJobs, useImport, useJob, useRefreshData, useWorkspace } from '../../api/queries.ts';
import { isJobDone, type ImportDetail, type Job } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { FileDrop, PathForm, StartStatus } from '../../components/ImportStart.tsx';
import { jobText } from '../../components/jobText.ts';
import { JobErrorNote, ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { ProgressBar } from '../../components/ProgressBar.tsx';
import { useFormat } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { requestReveal } from '../../state/reveal.ts';
import { firstValue, href, useGo, useRawSearch } from '../../state/url.ts';
import { useStartImport } from '../../state/useStartImport.ts';
import styles from './ImportFlow.module.css';
import { MatchColumns, type SavedProfile } from './MatchColumns.tsx';
import { ReviewProblems } from './ReviewProblems.tsx';

type Step = 1 | 2 | 3 | 4;

const STEPS: readonly { step: Step; label: MessageId }[] = [
  { step: 1, label: 'flow.step.choose' },
  { step: 2, label: 'flow.step.match' },
  { step: 3, label: 'flow.step.review' },
  { step: 4, label: 'flow.step.import' },
];

const CANCELLABLE = ['received', 'mapped', 'validated'];

function stepOf(detail: ImportDetail, rematch: boolean): Step {
  switch (detail.state) {
    case 'received':
    case 'mapped':
      return 2;
    case 'validated':
      return rematch ? 2 : 3;
    default:
      return 4;
  }
}

// The import flow is a real sequence, so it shows numbered steps (section 13.5.2).
export function ImportFlowScreen() {
  const t = useT();
  const search = useRawSearch();
  const importId = firstValue(search, 'id');
  const duplicateId = firstValue(search, 'duplicate');
  let body;
  if (duplicateId !== undefined) body = <DuplicateStop importId={duplicateId} />;
  else if (importId === undefined) body = <ChooseFile />;
  else body = <ImportSteps key={importId} importId={importId} rematch={firstValue(search, 'step') === 'match'} />;
  return (
    <div className="page">
      <h1 className="screen-title">{t('flow.title')}</h1>
      {body}
    </div>
  );
}

function StepHeader({ current, actions }: { current: Step; actions?: ReactNode }) {
  const t = useT();
  return (
    <div className={styles.header}>
      <ol className={styles.steps} aria-label={t('flow.stepsLabel')}>
        {STEPS.map((item) => (
          <li
            key={item.step}
            className={item.step === current ? styles.currentStep : undefined}
            aria-current={item.step === current ? 'step' : undefined}
          >
            <span className={styles.stepNumber}>{item.step}</span> {t(item.label)}
          </li>
        ))}
      </ol>
      {actions}
    </div>
  );
}

function ChooseFile() {
  const t = useT();
  const workspace = useWorkspace();
  const start = useStartImport();
  return (
    <>
      <StepHeader
        current={1}
        actions={
          <AppLink href="/" className="button">
            {t('flow.cancel')}
          </AppLink>
        }
      />
      <div className={styles.step}>
        <h2 className="section-heading">{t('flow.step.choose')}</h2>
        <p className="text-block">{t('flow.formats')}</p>
        <FileDrop onFile={(file) => void start.upload(file)} />
        {workspace.data?.local_path_imports === true ? <PathForm onPath={(path) => void start.fromPath(path)} /> : null}
        <StartStatus state={start.state} />
      </div>
    </>
  );
}

// The same file is imported, or waits in an unfinished import. The text names the step where it waits.
const WAITING_TEXT: Partial<Record<ImportDetail['state'], MessageId>> = {
  received: 'flow.waitingMatch',
  mapped: 'flow.waitingMatch',
  validated: 'flow.waitingReview',
  committing: 'flow.waitingCommit',
};

function DuplicateStop({ importId }: { importId: string }) {
  const t = useT();
  const format = useFormat();
  const earlier = useImport(importId);
  const waiting = earlier.data === undefined ? undefined : WAITING_TEXT[earlier.data.state];
  return (
    <>
      <StepHeader current={1} />
      <div className={styles.step}>
        <QueryStatus query={earlier} />
        {earlier.data === undefined ? null : (
          <p className={styles.ready}>
            {waiting === undefined
              ? t('flow.duplicate', { date: format.instantDate(earlier.data.created_at), rows: earlier.data.record_count })
              : t(waiting, { date: format.instantDate(earlier.data.created_at) })}
          </p>
        )}
        <div className="actions">
          {waiting === undefined ? (
            <AppLink href={`/data/imports/${encodeURIComponent(importId)}`} className="button button-primary">
              {t('flow.openImport')}
            </AppLink>
          ) : (
            <AppLink href={href('/import', { id: importId })} className="button button-primary">
              {t('importDetail.continue')}
            </AppLink>
          )}
          <AppLink href="/import" className="button">
            {t('flow.chooseAnother')}
          </AppLink>
        </div>
      </div>
    </>
  );
}

function ImportSteps({ importId, rematch }: { importId: string; rematch: boolean }) {
  const t = useT();
  const go = useGo();
  const client = useQueryClient();
  const announce = useAnnounce();
  const detail = useImport(importId);
  const active = useActiveJobs();
  const [startedJobId, setStartedJobId] = useState<string>();
  const [savedProfile, setSavedProfile] = useState<SavedProfile>();
  const [cancelError, setCancelError] = useState<unknown>(null);
  // After a reload, the flow finds the running job of this import in the job list.
  const runningJob = active.data?.jobs.find((job) => job.import_id === importId);
  const jobId = startedJobId ?? runningJob?.id;
  const job = useJob(jobId);

  if (detail.isPending) return <p>{t('common.loading')}</p>;
  if (detail.isError) return <ProblemNote error={detail.error} />;
  const data = detail.data;
  const step = stepOf(data, rematch);
  const running = job.data !== undefined && !isJobDone(job.data) ? job.data : undefined;
  // A job that this page just started has no data until its first poll, but it already runs.
  const pending = jobId !== undefined && !job.isError && (job.data === undefined || running !== undefined);

  const cancel = async () => {
    setCancelError(null);
    try {
      if (running !== undefined) {
        await api.cancelJob(running.id);
      } else {
        client.setQueryData(keys.import(importId), await api.cancelImport(importId));
      }
      announce(t('flow.cancelled'));
    } catch (error) {
      setCancelError(error);
    }
  };
  const canCancel = CANCELLABLE.includes(data.state) || (data.state === 'committing' && running !== undefined);

  let body;
  if (data.state === 'cancelled' || data.state === 'deleted') {
    body = (
      <div className={styles.step}>
        <p>{data.state === 'cancelled' ? t('flow.stateCancelled') : t('flow.stateDeleted')}</p>
        <AppLink href="/import" className="button">
          {t('flow.chooseAnother')}
        </AppLink>
      </div>
    );
  } else if (step === 2) {
    body = pending ? (
      running === undefined ? (
        <p>{t('common.loading')}</p>
      ) : (
        <JobStatusLine job={running} />
      )
    ) : (
      <>
        {job.data?.kind === 'import_validate' && job.data.error !== undefined ? <JobErrorNote error={job.data.error} /> : null}
        <MatchColumns
          key={data.mapping === undefined ? 'proposal' : 'mapping'}
          detail={data}
          savedProfile={savedProfile}
          onSaved={setSavedProfile}
          onValidating={setStartedJobId}
          onBack={() => {
            go('/import');
          }}
        />
      </>
    );
  } else if (step === 3) {
    body = (
      <ReviewProblems
        detail={data}
        onCommitting={setStartedJobId}
        onBack={() => {
          go(href('/import', { id: importId, step: 'match' }));
        }}
      />
    );
  } else {
    body = <CommitStep detail={data} job={job.data} />;
  }

  return (
    <>
      <StepHeader
        current={step}
        actions={
          canCancel ? (
            <button type="button" className="button" onClick={() => void cancel()}>
              {t('flow.cancel')}
            </button>
          ) : undefined
        }
      />
      {cancelError === null ? null : <ProblemNote error={cancelError} />}
      {job.isError ? <ProblemNote error={job.error} /> : null}
      {body}
      <ValidationWatcher job={job.data} importId={importId} rematch={rematch} />
    </>
  );
}

// When a validation job ends, the import has its summary. The flow fetches it and leaves "step=match".
function ValidationWatcher({ job, importId, rematch }: { job: Job | undefined; importId: string; rematch: boolean }) {
  const go = useGo();
  const client = useQueryClient();
  const done = job !== undefined && isJobDone(job) ? job : undefined;
  const doneId = done?.id;
  const doneKind = done?.kind;
  useEffect(() => {
    if (doneId === undefined) return;
    void client.invalidateQueries({ queryKey: keys.import(importId) });
    if (doneKind === 'import_validate' && rematch) go(href('/import', { id: importId }), { replace: true });
  }, [doneId, doneKind, importId, rematch, client, go]);
  return null;
}

function JobStatusLine({ job }: { job: Job }) {
  const t = useT();
  return (
    <div className={styles.step}>
      <ProgressBar percent={job.progress} label={jobText(job, t)} />
      <p>{jobText(job, t)}</p>
      <p className="small-note">{t('flow.canLeave')}</p>
    </div>
  );
}

// Step 4: the commit job, and the result.
function CommitStep({ detail, job }: { detail: ImportDetail; job: Job | undefined }) {
  const t = useT();
  const go = useGo();
  const announce = useAnnounce();
  const refreshData = useRefreshData();
  const committed = detail.state === 'committed';
  const rows = detail.record_count;

  useEffect(() => {
    if (!committed) return;
    void refreshData();
  }, [committed, refreshData]);
  useEffect(() => {
    if (committed && job?.status === 'succeeded') announce(t('flow.imported', { count: rows }));
  }, [committed, job?.status, announce, t, rows]);

  if (committed) {
    return (
      <div className={styles.step}>
        <p className={styles.ready}>{t('flow.imported', { count: rows })}</p>
        <div className="actions">
          <button
            type="button"
            className="button button-primary"
            onClick={() => {
              requestReveal();
              go('/');
            }}
          >
            {t('flow.openOverview')}
          </button>
          <AppLink href={`/data/imports/${encodeURIComponent(detail.id)}`}>{t('flow.seeImport')}</AppLink>
        </div>
      </div>
    );
  }
  if (detail.state === 'failed') {
    return (
      <div className={styles.step}>
        {job?.error === undefined ? <p>{t('flow.failed')}</p> : <JobErrorNote error={job.error} />}
        <AppLink href="/import" className="button">
          {t('flow.chooseAnother')}
        </AppLink>
      </div>
    );
  }
  return job === undefined ? <p>{t('flow.importing')}</p> : <JobStatusLine job={job} />;
}
