import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useMemo, useRef, useState, type MouseEvent } from 'react';
import { api } from '../api/endpoints.ts';
import { keys, useActiveJobs, useJob, useRefreshData } from '../api/queries.ts';
import { isJobDone } from '../api/types.ts';
import { useFormat } from '../format/useFormat.ts';
import { useT } from '../i18n/t.ts';
import { useOverlayParam } from '../state/url.ts';
import { Drawer } from './Drawer.tsx';
import { JOB_KIND_LABELS, JOB_STATUS_LABELS, jobText } from './jobText.ts';
import styles from './JobProgress.module.css';
import { JobErrorNote, ProblemNote } from './ProblemNote.tsx';
import { ProgressBar } from './ProgressBar.tsx';

// The thin line on the bottom edge of the top bar while a job runs. When a job ends, the app fetches all data on screen again.
export function JobLine() {
  const t = useT();
  const client = useQueryClient();
  const overlay = useOverlayParam('job');
  const active = useActiveJobs();
  const refreshData = useRefreshData();
  const seen = useRef(new Set<string>());
  // The Ask panel shows the progress of a question, and a question changes no data (section 13.4.1).
  const allJobs = active.data?.jobs;
  const jobs = useMemo(() => allJobs?.filter((item) => item.kind !== 'ai_answer'), [allJobs]);
  const list = jobs ?? [];
  const listed = list.find((item) => item.status === 'running') ?? list[0];
  // The app polls the job itself more often than the list, so the line shows its latest state and ends with it.
  const latest = useJob(listed?.id).data;
  const job = latest !== undefined && latest.id === listed?.id ? latest : listed;
  const done = job !== undefined && isJobDone(job);

  useEffect(() => {
    const current = new Set((jobs ?? []).map((item) => item.id));
    const ended = [...seen.current].some((jobId) => !current.has(jobId));
    // A fetch that the schedule or the CLI starts shows at once as "Fetching" on the Data screen.
    const fetchStarted = (jobs ?? []).some((item) => item.kind === 'connector_fetch' && !seen.current.has(item.id));
    seen.current = current;
    if (ended) void refreshData();
    else if (fetchStarted) void client.invalidateQueries({ queryKey: keys.connections });
  }, [jobs, refreshData, client]);

  useEffect(() => {
    if (done) void client.invalidateQueries({ queryKey: keys.activeJobs });
  }, [done, client]);

  if (job === undefined || done) return null;
  const text = jobText(job, t);
  const open = (event: MouseEvent<HTMLAnchorElement>) => {
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    overlay.open(job.id);
  };
  return (
    <div className={styles.line}>
      <ProgressBar percent={job.progress} label={text} thin />
      <a className={styles.text} href={overlay.hrefFor(job.id)} onClick={open}>
        {text}
        {list.length > 1 ? ` ${t('job.more', { count: list.length - 1 })}` : ''}
      </a>
    </div>
  );
}

export function JobDetails() {
  const overlay = useOverlayParam('job');
  if (overlay.value === undefined) return null;
  return <JobPanel key={overlay.value} jobId={overlay.value} onClose={overlay.close} />;
}

function JobPanel({ jobId, onClose }: { jobId: string; onClose: () => void }) {
  const t = useT();
  const format = useFormat();
  const client = useQueryClient();
  const job = useJob(jobId);
  const [cancelError, setCancelError] = useState<unknown>(null);

  const cancel = async () => {
    setCancelError(null);
    try {
      client.setQueryData(keys.job(jobId), await api.cancelJob(jobId));
      await client.invalidateQueries({ queryKey: keys.activeJobs });
    } catch (error) {
      setCancelError(error);
    }
  };

  if (job.isPending) {
    return (
      <Drawer title={t('job.title')} onClose={onClose}>
        <p>{t('common.loading')}</p>
      </Drawer>
    );
  }
  if (job.isError) {
    return (
      <Drawer title={t('job.title')} onClose={onClose}>
        <ProblemNote error={job.error} />
      </Drawer>
    );
  }
  const data = job.data;
  return (
    <Drawer
      title={t(JOB_KIND_LABELS[data.kind])}
      onClose={onClose}
      footer={
        isJobDone(data) ? undefined : (
          <button type="button" className="button" onClick={() => void cancel()}>
            {t('job.cancel')}
          </button>
        )
      }
    >
      <p>{t(JOB_STATUS_LABELS[data.status])}</p>
      <ProgressBar percent={data.progress} label={jobText(data, t)} />
      <p>{jobText(data, t)}</p>
      <dl className={styles.facts}>
        <dt>{t('job.created')}</dt>
        <dd>{format.instant(data.created_at)}</dd>
        {data.started_at === undefined ? null : (
          <>
            <dt>{t('job.started')}</dt>
            <dd>{format.instant(data.started_at)}</dd>
          </>
        )}
        {data.finished_at === undefined ? null : (
          <>
            <dt>{t('job.finished')}</dt>
            <dd>{format.instant(data.finished_at)}</dd>
          </>
        )}
      </dl>
      {data.error === undefined ? null : <JobErrorNote error={data.error} />}
      {cancelError === null ? null : <ProblemNote error={cancelError} />}
    </Drawer>
  );
}
