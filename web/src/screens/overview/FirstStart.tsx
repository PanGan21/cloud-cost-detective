import { useEffect, useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { useJob, useRefreshData } from '../../api/queries.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { FileDrop, PathForm, StartStatus } from '../../components/ImportStart.tsx';
import { jobText } from '../../components/jobText.ts';
import { JobErrorNote, ProblemNote } from '../../components/ProblemNote.tsx';
import { ProgressBar } from '../../components/ProgressBar.tsx';
import { useT } from '../../i18n/t.ts';
import { requestReveal } from '../../state/reveal.ts';
import { useStartImport } from '../../state/useStartImport.ts';
import styles from './FirstStart.module.css';
import { cx } from '../../components/cx.ts';

const GUIDES = [
  { provider: 'start.guide.aws.name', text: 'start.guide.aws.text' },
  { provider: 'start.guide.azure.name', text: 'start.guide.azure.text' },
  { provider: 'start.guide.gcp.name', text: 'start.guide.gcp.text' },
] as const;

// One job: show value with no setup. The sample import is the primary action.
export function FirstStart({ localPathImports }: { localPathImports: boolean }) {
  const t = useT();
  const start = useStartImport();
  const [sampleJobId, setSampleJobId] = useState<string>();
  const [sampleError, setSampleError] = useState<unknown>(null);

  const trySample = async () => {
    setSampleError(null);
    try {
      const accepted = await api.importSample();
      setSampleJobId(accepted.job.id);
    } catch (error) {
      setSampleError(error);
    }
  };

  return (
    <div className={cx('page', styles.page)}>
      <div className={styles.intro}>
        <h1 className="screen-title">{t('start.title')}</h1>
        <p>{t('start.local')}</p>
      </div>
      <div className="actions">
        <button type="button" className="button button-primary" onClick={() => void trySample()} disabled={sampleJobId !== undefined}>
          {t('start.trySample')}
        </button>
        <AppLink href="/import">{t('start.importFile')}</AppLink>
      </div>
      <p className="text-block">{t('start.sampleText')}</p>
      {sampleError === null ? null : <ProblemNote error={sampleError} />}
      {sampleJobId === undefined ? null : (
        <SampleProgress
          jobId={sampleJobId}
          onRetry={() => {
            setSampleJobId(undefined);
          }}
        />
      )}
      <FileDrop onFile={(file) => void start.upload(file)} />
      {localPathImports ? <PathForm onPath={(path) => void start.fromPath(path)} /> : null}
      <StartStatus state={start.state} />
      <details className={styles.guides}>
        <summary>{t('start.whichFile')}</summary>
        <dl>
          {GUIDES.map((guide) => (
            <div key={guide.provider} className={styles.guide}>
              <dt>{t(guide.provider)}</dt>
              <dd>{t(guide.text)}</dd>
            </div>
          ))}
        </dl>
      </details>
    </div>
  );
}

// Follows the sample job. When it succeeds, the workspace is no longer empty and the Overview opens.
function SampleProgress({ jobId, onRetry }: { jobId: string; onRetry: () => void }) {
  const t = useT();
  const job = useJob(jobId);
  const refreshData = useRefreshData();
  const status = job.data?.status;

  useEffect(() => {
    if (status !== 'succeeded') return;
    requestReveal();
    void refreshData();
  }, [status, refreshData]);

  if (job.isError) return <ProblemNote error={job.error} />;
  if (job.data === undefined) return <p>{t('common.loading')}</p>;
  const data = job.data;
  if (data.status === 'failed' || data.status === 'cancelled') {
    return (
      <div className={styles.progress}>
        {data.error === undefined ? <p>{t('start.sampleStopped')}</p> : <JobErrorNote error={data.error} />}
        <button type="button" className="button" onClick={onRetry}>
          {t('start.tryAgain')}
        </button>
      </div>
    );
  }
  return (
    <div className={styles.progress}>
      <ProgressBar percent={data.progress} label={jobText(data, t)} />
      <p>{jobText(data, t)}</p>
    </div>
  );
}
