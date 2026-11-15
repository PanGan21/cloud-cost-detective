import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useActiveJobs, useImport, useJob, useRefreshData, useWorkspace } from '../../api/queries.ts';
import { isJobDone, type AnalysisRun, type ImportDetail, type Job } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { FileDrop, PathForm, StartStatus } from '../../components/ImportStart.tsx';
import { jobText } from '../../components/jobText.ts';
import { JobErrorNote, ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { ProgressBar } from '../../components/ProgressBar.tsx';
import { useFocusAfterChange } from '../../components/useFocusAfterChange.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT, type Translate } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { requestReveal } from '../../state/reveal.ts';
import { firstValue, href, useGo, useRawSearch } from '../../state/url.ts';
import { useFollowJob } from '../../state/useFollowJob.ts';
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

// committing is true from the click on "Import N rows": the import stays validated until the job starts to write.
function stepOf(detail: ImportDetail, rematch: boolean, committing: boolean): Step {
  switch (detail.state) {
    case 'received':
    case 'mapped':
      return 2;
    case 'validated':
      if (committing) return 4;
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
            <span className={styles.stepNumber}>{item.step}</span>
            <span className={styles.stepLabel} data-label={t(item.label)}>
              {t(item.label)}
            </span>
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
      {/* Nothing has started yet, so there is nothing to cancel. The header keeps the space of the action. */}
      <StepHeader current={1} />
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

// The workspace already has the same file, or the file waits in an unfinished import. The text names the step where it waits.
const WAITING_TEXT: Partial<Record<ImportDetail['state'], MessageId>> = {
  received: 'flow.waitingMatch',
  mapped: 'flow.waitingMatch',
  validated: 'flow.waitingReview',
  committing: 'flow.waitingCommit',
};

// The rows of the file, whatever happened to them, so that the count matches the file the user chose. A metrics or
// inventory import counts the samples or the records that it imported, like its import detail.
function fileRows(detail: ImportDetail): number {
  if (detail.kind !== 'billing') return detail.record_count;
  return detail.rows_new + detail.rows_duplicate + detail.rows_conflict + detail.rows_rejected;
}

function DuplicateStop({ importId }: { importId: string }) {
  const earlier = useImport(importId);
  return (
    <>
      <StepHeader current={1} />
      <QueryStatus query={earlier} />
      <AlreadyImported importId={importId} earlier={earlier.data} />
    </>
  );
}

// The workspace already has the file, or the file waits in an unfinished import, so the flow stops and says where.
function AlreadyImported({ importId, earlier }: { importId: string; earlier: ImportDetail | undefined }) {
  const t = useT();
  const format = useFormat();
  const waiting = earlier === undefined ? undefined : WAITING_TEXT[earlier.state];
  return (
    <div className={styles.step}>
      {earlier === undefined ? null : (
        <p className={styles.ready}>
          {waiting === undefined
            ? t('flow.duplicate', {
                date: format.instantDate(earlier.created_at),
                rows: fileRows(earlier),
                kind: earlier.kind,
              })
            : t(waiting, { date: format.instantDate(earlier.created_at) })}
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
  );
}

function ImportSteps({ importId, rematch }: { importId: string; rematch: boolean }) {
  const t = useT();
  const go = useGo();
  const client = useQueryClient();
  const announce = useAnnounce();
  const active = useActiveJobs();
  const [started, setStarted] = useState<{ id: string; kind: Job['kind'] }>();
  const [savedProfile, setSavedProfile] = useState<SavedProfile>();
  const [kindChanged, setKindChanged] = useState(false);
  const [cancelError, setCancelError] = useState<unknown>(null);
  const [tooLate, setTooLate] = useState(false);
  const stepRef = useRef<HTMLDivElement>(null);
  // After a reload, the flow finds the running job of this import in the job list.
  const runningJob = active.data?.jobs.find((job) => job.import_id === importId);
  const jobId = started?.id ?? runningJob?.id;
  const job = useJob(jobId);
  const jobKind = job.data?.kind ?? started?.kind ?? runningJob?.kind;
  const running = job.data !== undefined && !isJobDone(job.data) ? job.data : undefined;
  // A job that this page just started has no data until its first poll, but it already runs.
  const pending = jobId !== undefined && !job.isError && (job.data === undefined || running !== undefined);
  // Another tab can import or cancel the same import. When this window gets the focus again, it shows the real state.
  const detail = useImport(importId, {
    refetchOnWindowFocus: pending ? false : 'always',
  });
  // The state in which this page first saw the import. A commit that this page did not start happened elsewhere.
  const [firstState, setFirstState] = useState<ImportDetail['state']>();
  if (firstState === undefined && detail.data !== undefined) setFirstState(detail.data.state);
  // A commit job can end before the page has the committed import. The page stays at the import step meanwhile.
  const committing = jobKind === 'import_commit' && (pending || job.data?.status === 'succeeded');
  const step = detail.data === undefined ? undefined : stepOf(detail.data, rematch, committing);
  const focusAfterChange = useFocusAfterChange(step);
  // After each step change, focus moves to the new step heading if the old step took the focus with it.
  useEffect(() => {
    focusAfterChange(() => stepRef.current?.querySelector('h2'));
  }, [step, focusAfterChange]);
  // The flow comes here from step 1, whose file control is gone, so the first step heading gets the focus too.
  const shown = step !== undefined;
  useEffect(() => {
    const active = document.activeElement;
    if (shown && (active === null || active === document.body)) stepRef.current?.querySelector('h2')?.focus();
  }, [shown]);

  if (detail.isError) return <ProblemNote error={detail.error} />;
  if (detail.data === undefined || step === undefined) return <p>{t('common.loading')}</p>;
  const data = detail.data;

  // The server cancels the job of the import too, so no step writes anything.
  const cancel = async () => {
    setCancelError(null);
    try {
      const after = await api.cancelImport(importId);
      client.setQueryData(keys.import(importId), after);
      void client.invalidateQueries({ queryKey: keys.imports });
      void client.invalidateQueries({ queryKey: keys.activeJobs });
      // A commit can end in the moment before the cancellation reaches it. Then the rows stay.
      if (after.state === 'committed') {
        setTooLate(true);
        announce(t('flow.cancelTooLate'));
        return;
      }
      announce(t('flow.cancelled'));
      // Step 1 comes at once, so the page does not first show a short cancelled step that moves the content.
      go('/import');
    } catch (error) {
      setCancelError(error);
    }
  };
  const canCancel = CANCELLABLE.includes(data.state) || (data.state === 'committing' && running !== undefined);
  const failedJob = job.data?.error === undefined ? undefined : job.data;

  const reload = () => {
    void client.invalidateQueries({ queryKey: keys.import(importId) });
    void client.invalidateQueries({ queryKey: keys.imports });
  };
  // A row check that this page started leaves started set, so only a commit of this page counts.
  const committedElsewhere =
    data.state === 'committed' &&
    started?.kind !== 'import_commit' &&
    firstState !== undefined &&
    firstState !== 'committed' &&
    firstState !== 'committing';

  let body;
  if (committedElsewhere) {
    body = <AlreadyImported importId={importId} earlier={data} />;
  } else if (data.state === 'cancelled' || data.state === 'deleted') {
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
        <div className={styles.step}>
          <JobProgressLines job={running} />
        </div>
      )
    ) : (
      <>
        {failedJob?.kind === 'import_validate' && failedJob.error !== undefined ? <JobErrorNote error={failedJob.error} /> : null}
        <MatchColumns
          // A new file type gives a new proposal, so the form starts again with it.
          key={`${data.kind}:${data.mapping === undefined ? 'proposal' : 'mapping'}`}
          detail={data}
          savedProfile={savedProfile}
          onSaved={setSavedProfile}
          focusKind={kindChanged}
          onKindChanged={() => {
            setKindChanged(true);
          }}
          onValidating={(id) => {
            setStarted({ id, kind: 'import_validate' });
            // The address names the match step, so that the browser returns to it from the review step.
            if (!rematch) go(href('/import', { id: importId, step: 'match' }), { replace: true });
          }}
          onBack={() => {
            go('/import');
          }}
        />
      </>
    );
  } else if (step === 3) {
    body = (
      <>
        {failedJob?.kind === 'import_commit' && failedJob.error !== undefined ? <JobErrorNote error={failedJob.error} /> : null}
        <ReviewProblems
          detail={data}
          onCommitting={(id) => {
            setStarted({ id, kind: 'import_commit' });
          }}
          onBack={() => {
            go(href('/import', { id: importId, step: 'match' }));
          }}
          onStale={reload}
        />
      </>
    );
  } else {
    body = <CommitStep detail={data} job={jobKind === 'import_commit' ? job.data : undefined} />;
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
      {tooLate ? <p>{t('flow.cancelTooLate')}</p> : null}
      {job.isError ? <ProblemNote error={job.error} /> : null}
      <div ref={stepRef} className={styles.stepFrame}>
        {body}
      </div>
      <ValidationWatcher job={job.data} importId={importId} rematch={rematch} />
    </>
  );
}

// When a validation job ends, the import has its summary. The flow fetches it and leaves "step=match" with a new
// history entry. Then the browser Back button returns from the review step to the match step.
function ValidationWatcher({ job, importId, rematch }: { job: Job | undefined; importId: string; rematch: boolean }) {
  const go = useGo();
  const client = useQueryClient();
  const done = job !== undefined && isJobDone(job) ? job : undefined;
  const doneId = done?.id;
  const doneKind = done?.kind;
  const doneStatus = done?.status;
  // Each job ends once. A later "Back" to the match step must not count the same job again.
  const handled = useRef<string>(undefined);
  useEffect(() => {
    if (doneId === undefined || handled.current === doneId) return;
    handled.current = doneId;
    void client.invalidateQueries({ queryKey: keys.import(importId) });
    if (doneKind === 'import_validate' && doneStatus === 'succeeded' && rematch) go(href('/import', { id: importId }));
  }, [doneId, doneKind, doneStatus, importId, rematch, client, go]);
  return null;
}

function JobProgressLines({ job }: { job: Job }) {
  const t = useT();
  return (
    <>
      <ProgressBar percent={job.progress} label={jobText(job, t)} />
      <p>{jobText(job, t)}</p>
      <p className="small-note">{t('flow.canLeave')}</p>
    </>
  );
}

// Follows the analysis job that the commit job started and gives its count of new findings, once the run ends.
interface FindingCounts {
  count: number | undefined;
  // Findings that ended and that the run detected again.
  back: number;
  looking: boolean;
}

function useNewFindings(commitJob: Job | undefined, detail: ImportDetail): FindingCounts {
  const nextId = commitJob?.status === 'succeeded' ? commitJob.next_job_id : undefined;
  const analysis = useFollowJob(nextId);
  const runs = useQuery({
    queryKey: ['analysis-runs', 'job', nextId ?? ''],
    queryFn: () => api.analysisRuns(5),
    enabled: analysis?.status === 'succeeded',
  });
  const afterReload = useRunAfterCommit(commitJob === undefined ? detail : undefined);
  if (commitJob === undefined) return afterReload;
  const run = runs.data?.runs.find((item) => item.job_id === nextId);
  const count = run?.new_findings;
  const failed = runs.isError || (analysis !== undefined && isJobDone(analysis) && analysis.status !== 'succeeded');
  return {
    count,
    back: run?.findings_back ?? 0,
    looking: nextId !== undefined && count === undefined && !failed,
  };
}

// The fallback after a reload. While the page knows the commit job, useNewFindings matches the run by the
// next_job_id of that job. After a reload, the page no longer knows the job, and a run does not name its
// import. So the fallback takes the first run that started after the commit. That is the run of the commit,
// unless another import started a run in the same moment.
function useRunAfterCommit(detail: ImportDetail | undefined): FindingCounts {
  const committedAt = detail?.state === 'committed' ? detail.events.find((event) => event.to_state === 'committed')?.at : undefined;
  const runs = useQuery({
    queryKey: ['analysis-runs', 'after', committedAt ?? ''],
    queryFn: () => api.analysisRuns(20),
    enabled: committedAt !== undefined,
    refetchInterval: (query) => (awaitsRun(query.state.data?.runs ?? [], committedAt) ? 2000 : false),
  });
  const run = runAfter(runs.data?.runs ?? [], committedAt);
  if (run?.finished_at !== undefined) return { count: run.new_findings ?? 0, back: run.findings_back ?? 0, looking: false };
  return {
    count: undefined,
    back: 0,
    looking: !runs.isError && awaitsRun(runs.data?.runs ?? [], committedAt),
  };
}

// An analysis starts right after its commit. An old commit with no finished run after it gets no count.
const ANALYSIS_WAIT_MS = 5 * 60_000;

function awaitsRun(runs: readonly AnalysisRun[], at: string | undefined): boolean {
  if (at === undefined || runAfter(runs, at)?.finished_at !== undefined) return false;
  return Date.now() - Date.parse(at) < ANALYSIS_WAIT_MS;
}

function runAfter(runs: readonly AnalysisRun[], at: string | undefined): AnalysisRun | undefined {
  if (at === undefined) return undefined;
  const after = runs.filter((run) => Date.parse(run.started_at) >= Date.parse(at));
  return after.sort((a, b) => Date.parse(a.started_at) - Date.parse(b.started_at))[0];
}

// Step 4: the commit job, and the result.
// What the commit did with the months of billing connections, for example "Kept the data of the connection AWS billing
// for September 2026." The choice applies to all months of the file (section 13.5.2).
function connectionMonths(detail: ImportDetail, format: Formatters, t: Translate): string[] {
  const choice = detail.conflict_choice;
  if (choice !== 'skip' && choice !== 'replace') return [];
  const byName = new Map<string, string[]>();
  for (const partition of detail.partitions) {
    if (partition.connection_kind !== 'billing_connection') continue;
    const name = partition.connection_name ?? '';
    const month = format.monthYear(partition.billing_period_start);
    const months = byName.get(name) ?? [];
    if (!months.includes(month)) months.push(month);
    byName.set(name, months);
  }
  return [...byName].map(([name, months]) =>
    t(choice === 'skip' ? 'flow.keptConnection' : 'flow.replacedConnection', { name, months: format.list(months) }),
  );
}

function CommitStep({ detail, job }: { detail: ImportDetail; job: Job | undefined }) {
  const t = useT();
  const go = useGo();
  const refreshData = useRefreshData();
  const committed = detail.state === 'committed';
  const rows = detail.record_count;
  const findings = useNewFindings(job, detail);
  const format = useFormat();

  useEffect(() => {
    if (!committed) return;
    void refreshData();
  }, [committed, refreshData]);

  // The result is a live region of the page, so a screen reader reads it, and no status message repeats it.
  const result = committed ? (
    <p className={styles.ready}>
      {t('flow.imported', { count: rows, kind: detail.kind })}{' '}
      {connectionMonths(detail, format, t).map((line) => `${line} `)}
      {findings.count !== undefined ? (
        <>
          {t('flow.newFindings', { count: findings.count })}
          {findings.back > 0 ? ` ${t('flow.findingsBack', { count: findings.back })}` : ''}
        </>
      ) : findings.looking ? (
        <span className={styles.looking}>{t('flow.findingsPending')}</span>
      ) : null}
    </p>
  ) : null;

  let content;
  if (committed) {
    content = (
      <>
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
          <AppLink href="/findings">{t('flow.seeFindings')}</AppLink>
          {/* Metrics and inventory need a link to the bill before the rules can use them (section 5.1.10). */}
          {(detail.unlinked_aliases ?? 0) > 0 ? <AppLink href="/data/resources">{t('flow.matchResources')}</AppLink> : null}
        </div>
      </>
    );
  } else if (detail.state === 'failed') {
    content = (
      <>
        {job?.error === undefined ? <p>{t('flow.failed')}</p> : <JobErrorNote error={job.error} />}
        <AppLink href="/import" className="button">
          {t('flow.chooseAnother')}
        </AppLink>
      </>
    );
  } else {
    content = job === undefined ? <p>{t('flow.importing')}</p> : <JobProgressLines job={job} />;
  }
  return (
    <div className={styles.step}>
      {/* The live region stays in the page from the start, so that a screen reader reads the result when it comes. */}
      <div>
        <h2 className="section-heading" tabIndex={-1}>
          {t('flow.step.import')}
        </h2>
        <div role="status" className={styles.result}>
          {result}
        </div>
      </div>
      {content}
    </div>
  );
}
