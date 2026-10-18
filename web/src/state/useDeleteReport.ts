import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { ApiError } from '../api/client.ts';
import { api } from '../api/endpoints.ts';
import { keys } from '../api/queries.ts';
import type { Report } from '../api/types.ts';
import { useFocusAfterChange } from '../components/useFocusAfterChange.ts';
import { useT } from '../i18n/t.ts';
import { useAnnounce } from './announce.ts';

// A report that another window deleted answers 404.
export function isGone(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404;
}

export interface ReportDeletion {
  remove: (report: Report) => Promise<void>;
  // Brings back the deleted report.
  restore: () => Promise<void>;
  // Ends the undo message.
  end: () => void;
  busy: boolean;
  deleted: Report | null;
  // Counts the failed restores. Each one gives the undo message its full time again.
  failedRestores: number;
  error: unknown;
}

// Deletes a report and offers to undo the delete, like the delete of a suppression.
// The delete and the end of the undo message remove the control that had focus, so focus then goes to `focusTarget`.
export function useDeleteReport(focusTarget: () => HTMLElement | null | undefined): ReportDeletion {
  const t = useT();
  const client = useQueryClient();
  const announce = useAnnounce();
  const [busy, setBusy] = useState(false);
  const [deleted, setDeleted] = useState<Report | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [failedRestores, setFailedRestores] = useState(0);
  const focusAfterChange = useFocusAfterChange(deleted);

  const remove = async (report: Report) => {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      await api.deleteReport(report.id);
      await client.invalidateQueries({ queryKey: keys.reports });
      setDeleted(report);
    } catch (failure) {
      if (isGone(failure)) {
        // The row of the report leaves the list, so focus goes to the target.
        await client.invalidateQueries({ queryKey: keys.reports });
        focusTarget()?.focus();
        announce(t('reports.goneElsewhere'));
      } else {
        setError(failure);
      }
    } finally {
      setBusy(false);
    }
  };

  const end = () => {
    focusAfterChange(focusTarget);
    setDeleted(null);
  };

  const restore = async () => {
    if (deleted === null || busy) return;
    setBusy(true);
    setError(null);
    try {
      await api.restoreReport(deleted.id);
      await client.invalidateQueries({ queryKey: keys.reports });
      end();
      announce(t('reports.restored', { name: deleted.file_name }));
    } catch (failure) {
      // The undo message stays, so the user can try again.
      setError(failure);
      setFailedRestores((count) => count + 1);
    } finally {
      setBusy(false);
    }
  };
  return { remove, restore, end, busy, deleted, failedRestores, error };
}
