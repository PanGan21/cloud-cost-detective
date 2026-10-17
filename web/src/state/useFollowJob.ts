import { useEffect } from 'react';
import { useJob, useRefreshData } from '../api/queries.ts';
import { isJobDone, type Job } from '../api/types.ts';

// Polls a job that this screen started and fetches all data on screen again when it ends.
// The top bar can miss a short job, so the screen that started it follows it too.
export function useFollowJob(jobId: string | undefined): Job | undefined {
  const job = useJob(jobId).data;
  const done = job !== undefined && isJobDone(job);
  const refreshData = useRefreshData();
  useEffect(() => {
    if (done) void refreshData();
  }, [done, refreshData]);
  return job;
}
