import { useQueryClient } from '@tanstack/react-query';
import { useId, useRef, useState, type SyntheticEvent } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys } from '../../api/queries.ts';
import type { Period } from '../../api/types.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { exploreSearch, toScope, type ExploreQuery } from '../../state/exploreQuery.ts';
import styles from './Explore.module.css';

const NAME_LIMIT = 100;

// "Save view" and "Download records" under the table. The download holds the cost records behind the table.
// The row always shows, so the page does not move. With no records, the download is off.
export function ExploreActions({ query, period, hasRecords }: { query: ExploreQuery; period: Period; hasRecords: boolean }) {
  const t = useT();
  const announce = useAnnounce();
  const client = useQueryClient();
  const nameId = useId();
  const [saving, setSaving] = useState(false);
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  // The save form replaces the "Save view" button, so focus goes back to the button when the form closes.
  const returnFocus = useRef(false);
  const closeForm = () => {
    returnFocus.current = true;
    setSaving(false);
  };

  const save = async (event: SyntheticEvent) => {
    event.preventDefault();
    const trimmed = name.trim();
    if (trimmed === '' || busy) return;
    setBusy(true);
    setError(null);
    try {
      await api.createView({ name: trimmed, query: exploreSearch(query) });
      await client.invalidateQueries({ queryKey: keys.views });
      announce(t('explore.viewSaved', { name: trimmed }));
      closeForm();
      setName('');
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(false);
    }
  };

  const downloadRecords = async () => {
    if (busy || !hasRecords) return;
    setBusy(true);
    setError(null);
    try {
      const file = await api.downloadRecords({ scope: toScope(query.filters, query.costKinds), tag_values: query.tagValues, period });
      announce(t('explore.downloaded', { name: file }));
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className={styles.actions}>
      {saving ? (
        <form className={styles.saveForm} onSubmit={(event) => void save(event)}>
          <label htmlFor={nameId}>{t('explore.viewName')}</label>
          <input
            id={nameId}
            className="input"
            value={name}
            maxLength={NAME_LIMIT}
            autoFocus
            onChange={(event) => {
              setName(event.target.value);
            }}
          />
          {/* aria-disabled keeps focus on the buttons while they are busy, where disabled would drop it to the body. */}
          <button type="submit" className="button" aria-disabled={busy || name.trim() === ''}>
            {t('explore.saveViewSubmit')}
          </button>
          <button
            type="button"
            className="link-button"
            onClick={closeForm}
          >
            {t('common.cancel')}
          </button>
        </form>
      ) : (
        <button
          ref={(button) => {
            if (button !== null && returnFocus.current) {
              returnFocus.current = false;
              button.focus();
            }
          }}
          type="button"
          className="button"
          onClick={() => {
            setSaving(true);
          }}
        >
          {t('explore.saveView')}
        </button>
      )}
      <button type="button" className="button" aria-disabled={busy || !hasRecords} onClick={() => void downloadRecords()}>
        {t('explore.downloadRecords')}
      </button>
      {error === null ? null : <ProblemNote error={error} />}
    </div>
  );
}
