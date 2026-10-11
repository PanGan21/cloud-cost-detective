import { useQueryClient } from '@tanstack/react-query';
import { useId, useState, type SyntheticEvent } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys } from '../../api/queries.ts';
import type { Period } from '../../api/types.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { exploreSearch, toScope, type ExploreQuery } from '../../state/exploreQuery.ts';
import styles from './Explore.module.css';

const NAME_LIMIT = 100;

// "Save view" and "Export CSV" under the table.
export function ExploreActions({ query, period }: { query: ExploreQuery; period: Period }) {
  const t = useT();
  const announce = useAnnounce();
  const client = useQueryClient();
  const nameId = useId();
  const [saving, setSaving] = useState(false);
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const save = async (event: SyntheticEvent) => {
    event.preventDefault();
    const trimmed = name.trim();
    if (trimmed === '') return;
    setBusy(true);
    setError(null);
    try {
      await api.createView({ name: trimmed, query: exploreSearch(query) });
      await client.invalidateQueries({ queryKey: keys.views });
      announce(t('explore.viewSaved', { name: trimmed }));
      setSaving(false);
      setName('');
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(false);
    }
  };

  const exportCsv = async () => {
    setBusy(true);
    setError(null);
    try {
      const file = await api.downloadRecords({ scope: toScope(query.filters, query.costKinds), tag_values: query.tagValues, period });
      announce(t('explore.exported', { name: file }));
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
            onChange={(event) => {
              setName(event.target.value);
            }}
          />
          <button type="submit" className="button" disabled={busy || name.trim() === ''}>
            {t('explore.saveViewSubmit')}
          </button>
          <button
            type="button"
            className="link-button"
            onClick={() => {
              setSaving(false);
            }}
          >
            {t('common.cancel')}
          </button>
        </form>
      ) : (
        <button
          type="button"
          className="button"
          onClick={() => {
            setSaving(true);
          }}
        >
          {t('explore.saveView')}
        </button>
      )}
      <button type="button" className="button" disabled={busy} onClick={() => void exportCsv()}>
        {t('explore.exportCsv')}
      </button>
      {error === null ? null : <ProblemNote error={error} />}
    </div>
  );
}
