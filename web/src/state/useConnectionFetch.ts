import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '../api/endpoints.ts';
import { keys } from '../api/queries.ts';
import { isDoneStatus, isJobDone, type Connection } from '../api/types.ts';
import { useFollowJob } from './useFollowJob.ts';
import { useNow } from './useNow.ts';

export interface ConnectionFetch {
  // True while a fetch of the connection waits or runs, also one that the schedule or the CLI started.
  fetching: boolean;
  // The message of the fetch job, for example "Reading Prometheus: day 12 of 60".
  message: string | undefined;
  error: unknown;
  start: () => Promise<void>;
}

// "Fetch now" of one connection (sections 13.5.9 and 5.9.4). The server returns the fetch that waits or runs, so a
// second press never starts a second fetch.
export function useConnectionFetch(connection: Connection): ConnectionFetch {
  const client = useQueryClient();
  const [startedJob, setStartedJob] = useState<string>();
  const [starting, setStarting] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const last = connection.last_fetch;
  const running = last !== undefined && !isDoneStatus(last.status);
  // A ready connection with a schedule fetches at once after its first passed test (section 5.9.4), so that fetch
  // waits until the list shows it.
  const now = useNow();
  const next = connection.next_fetch_at;
  const firstWaits =
    last === undefined && connection.ready && connection.available && connection.interval_hours > 0 && next !== undefined && new Date(next).getTime() <= now;
  const job = useFollowJob(running ? last.job_id : startedJob);
  const jobRuns = job !== undefined && !isJobDone(job);
  const start = async () => {
    if (starting) return;
    setStarting(true);
    setError(null);
    try {
      const accepted = await api.fetchConnection(connection.id);
      setStartedJob(accepted.job.id);
      void client.invalidateQueries({ queryKey: keys.activeJobs });
      void client.invalidateQueries({ queryKey: keys.connections });
    } catch (failure) {
      setError(failure);
    } finally {
      setStarting(false);
    }
  };
  return {
    fetching: starting || jobRuns || running || firstWaits,
    message: jobRuns && job.message !== '' ? job.message : undefined,
    error,
    start,
  };
}
