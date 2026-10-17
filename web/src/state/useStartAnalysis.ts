import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '../api/endpoints.ts';
import { keys, useActiveJobs } from '../api/queries.ts';
import { useT } from '../i18n/t.ts';
import { useAnnounce } from './announce.ts';
import { useFollowJob } from './useFollowJob.ts';

// Starts an analysis run. The top bar shows its progress, and its end fetches all data on screen again.
export function useStartAnalysis(): { start: () => Promise<void>; running: boolean; error: unknown } {
  const t = useT();
  const client = useQueryClient();
  const announce = useAnnounce();
  const active = useActiveJobs();
  const [starting, setStarting] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [jobId, setJobId] = useState<string>();
  useFollowJob(jobId);
  const running = starting || active.data?.jobs.some((job) => job.kind === 'analysis_run') === true;

  const start = async () => {
    if (running) return;
    setStarting(true);
    setError(null);
    try {
      const accepted = await api.startAnalysisRun();
      setJobId(accepted.job.id);
      await client.invalidateQueries({ queryKey: keys.activeJobs });
      announce(t('findings.runStarted'));
    } catch (failure) {
      setError(failure);
    } finally {
      setStarting(false);
    }
  };
  return { start, running, error };
}
