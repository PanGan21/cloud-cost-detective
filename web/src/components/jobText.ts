import { isJobDone, type Job } from '../api/types.ts';
import type { MessageId } from '../i18n/messages.ts';
import type { Translate } from '../i18n/t.ts';

export const JOB_KIND_LABELS: Record<Job['kind'], MessageId> = {
  import_validate: 'job.kind.import_validate',
  import_commit: 'job.kind.import_commit',
  import_delete: 'job.kind.import_delete',
  sample_import: 'job.kind.sample_import',
  analysis_run: 'job.kind.analysis_run',
  ai_answer: 'job.kind.ai_answer',
  connector_fetch: 'job.kind.connector_fetch',
};

export const JOB_STATUS_LABELS: Record<Job['status'], MessageId> = {
  queued: 'job.status.queued',
  running: 'job.status.running',
  succeeded: 'job.status.succeeded',
  failed: 'job.status.failed',
  cancelled: 'job.status.cancelled',
};

// A running job shows its percent. A finished job shows only its message, because the percent no longer changes.
export function jobText(job: Job, t: Translate): string {
  const message = job.message === '' ? t(JOB_KIND_LABELS[job.kind]) : job.message;
  return isJobDone(job) ? message : t('job.line', { message, progress: job.progress });
}
