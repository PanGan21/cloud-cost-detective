import { cleanup, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { api } from '../api/endpoints.ts';
import type { Job } from '../api/types.ts';
import { renderWithApp } from '../test/render.tsx';
import { JobLine } from './JobProgress.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const running: Job = {
  id: 'job-1',
  kind: 'import_validate',
  status: 'running',
  message: 'Checking rows',
  progress: 71,
  created_at: '2026-10-11T10:00:00Z',
};

describe('JobLine', () => {
  test('shows a running job', async () => {
    vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [running] });
    vi.spyOn(api, 'job').mockResolvedValue(running);
    renderWithApp(<JobLine />);

    expect(await screen.findByRole('link', { name: 'Checking rows, 71 %' })).toBeDefined();
  });

  test('ends when the job ends, before the job list knows it', async () => {
    const jobs = vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [running] });
    vi.spyOn(api, 'job').mockResolvedValue({ ...running, status: 'succeeded', progress: 100 });
    renderWithApp(<JobLine />);

    await waitFor(() => {
      expect(jobs).toHaveBeenCalledTimes(2);
    });
    expect(screen.queryByText(/Checking rows/)).toBeNull();
  });
});
