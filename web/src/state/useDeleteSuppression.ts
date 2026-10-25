import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '../api/endpoints.ts';
import { keys } from '../api/queries.ts';
import type { Suppression } from '../api/types.ts';
import { useFocusAfterChange } from '../components/useFocusAfterChange.ts';
import { useT } from '../i18n/t.ts';
import { useAnnounce } from './announce.ts';

export interface DeletedSuppression {
  id: string;
  // The findings that the suppression hid. They are open again.
  count: number;
}

export interface SuppressionDeletion {
  remove: (suppression: Suppression) => Promise<void>;
  // Brings back the deleted suppression, so it hides the same findings again.
  restore: () => Promise<void>;
  // Ends the undo message.
  end: () => void;
  deleting: string | undefined;
  deleted: DeletedSuppression | null;
  // Counts the failed restores. Each one gives the undo message its full time again.
  failedRestores: number;
  error: unknown;
}

// Deletes a suppression, so its findings show again, and offers to undo the delete (section 13.1 rule 6).
// The delete and the end of the undo message remove the control that had focus, so focus then goes to `focusTarget`.
// `onDeleted` lets a screen remove another undo message, so only one shows at a time.
export function useDeleteSuppression(focusTarget: () => HTMLElement | null | undefined, onDeleted?: () => void): SuppressionDeletion {
  const t = useT();
  const client = useQueryClient();
  const announce = useAnnounce();
  const [deleting, setDeleting] = useState<string>();
  const [deleted, setDeleted] = useState<DeletedSuppression | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [failedRestores, setFailedRestores] = useState(0);
  const focusAfterChange = useFocusAfterChange(deleted);

  const refresh = () =>
    Promise.all([client.invalidateQueries({ queryKey: keys.allFindings }), client.invalidateQueries({ queryKey: keys.suppressions })]);

  const remove = async (suppression: Suppression) => {
    if (deleting !== undefined) return;
    setDeleting(suppression.id);
    setError(null);
    try {
      await api.deleteSuppression(suppression.id);
      await refresh();
      onDeleted?.();
      setDeleted({ id: suppression.id, count: suppression.hidden_count });
    } catch (failure) {
      setError(failure);
    } finally {
      setDeleting(undefined);
    }
  };

  const end = () => {
    focusAfterChange(focusTarget);
    setDeleted(null);
  };

  const restore = async () => {
    if (deleted === null || deleting !== undefined) return;
    setDeleting(deleted.id);
    setError(null);
    try {
      const restored = await api.restoreSuppression(deleted.id);
      await refresh();
      end();
      announce(t('suppression.restored', { count: restored.hidden_count }));
    } catch (failure) {
      // The undo message stays, so the user can try again.
      setError(failure);
      setFailedRestores((count) => count + 1);
    } finally {
      setDeleting(undefined);
    }
  };
  return { remove, restore, end, deleting, deleted, failedRestores, error };
}
