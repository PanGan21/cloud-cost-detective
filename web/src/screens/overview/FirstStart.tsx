import { useEffect, useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { useImports, useJob, useRefreshData } from '../../api/queries.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { FileDrop, PathForm, StartStatus } from '../../components/ImportStart.tsx';
import { jobText } from '../../components/jobText.ts';
import { JobErrorNote, ProblemNote } from '../../components/ProblemNote.tsx';
import { ProgressBar } from '../../components/ProgressBar.tsx';
import { useT } from '../../i18n/t.ts';
import { requestReveal } from '../../state/reveal.ts';
import { useStartImport } from '../../state/useStartImport.ts';
import { UNFINISHED } from '../data/importLabels.ts';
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
  const imports = useImports();
  const unfinished = (imports.data?.imports ?? []).filter((item) => UNFINISHED.includes(item.state)).length;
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
      <section className={styles.sample}>
        <h1 className={styles.title}>{t('start.title')}</h1>
        <p className={styles.local}>{t('start.local')}</p>
        <p className={styles.sampleText}>{t('start.sampleText')}</p>
        <div>
          <button
            type="button"
            className={cx('button', 'button-primary', styles.sampleButton)}
            onClick={() => void trySample()}
            disabled={sampleJobId !== undefined}
          >
            {t('start.trySample')}
          </button>
        </div>
        {sampleError === null ? null : <ProblemNote error={sampleError} />}
        {sampleJobId === undefined ? null : (
          <SampleProgress
            jobId={sampleJobId}
            onRetry={() => {
              setSampleJobId(undefined);
            }}
          />
        )}
      </section>
      <section className={styles.import} aria-labelledby="import-own">
        <h2 id="import-own" className="section-heading">
          {t('start.importFile')}
        </h2>
        <FileDrop onFile={(file) => void start.upload(file)} />
        {localPathImports ? <PathForm onPath={(path) => void start.fromPath(path)} /> : null}
        <StartStatus state={start.state} />
        {unfinished > 0 ? (
          <p>
            {t('start.unfinished', { count: unfinished })} <AppLink href="/data">{t('start.openData')}</AppLink>
          </p>
        ) : null}
        {/* A text link, so that the sample stays the one primary action (section 13.5.1). */}
        <p>
          <AppLink href="/settings#connections">{t('start.fetchDaily')}</AppLink>
        </p>
        <details className={styles.guides}>
          <summary>{t('start.whichFile')}</summary>
          <dl>
            {GUIDES.map((guide) => (
              <div key={guide.provider} className={styles.guide}>
                <dt>{t(guide.provider)}</dt>
                <dd>
                  {t(guide.text)} {t('start.guide.fetch')} <AppLink href="/settings#connections">{t('start.guide.fetchLink')}</AppLink>
                </dd>
              </div>
            ))}
          </dl>
        </details>
      </section>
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
