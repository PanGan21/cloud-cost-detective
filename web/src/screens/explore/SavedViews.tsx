import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useViews } from '../../api/queries.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { savedQuerySearch } from '../../state/exploreQuery.ts';
import { href } from '../../state/url.ts';
import styles from './Explore.module.css';

// The saved views menu next to the query sentence.
export function SavedViews() {
  const t = useT();
  const announce = useAnnounce();
  const client = useQueryClient();
  const views = useViews();
  const [error, setError] = useState<unknown>(null);
  const list = views.data?.views ?? [];

  const remove = async (id: string, name: string) => {
    setError(null);
    try {
      await api.deleteView(id);
      await client.invalidateQueries({ queryKey: keys.views });
      announce(t('explore.viewDeleted', { name }));
    } catch (failure) {
      setError(failure);
    }
  };

  return (
    <details className={styles.filterMenu}>
      <summary className="link-button">{t('explore.savedViews', { count: list.length })}</summary>
      <div className={styles.filterPanel}>
        <QueryStatus query={views} />
        {views.data !== undefined && list.length === 0 ? <p>{t('explore.noViews')}</p> : null}
        <ul className={styles.viewList}>
          {list.map((view) => {
            return (
              <li key={view.id} className={styles.viewItem}>
                <AppLink href={href('/explore', savedQuerySearch(view.query))}>{view.name}</AppLink>
                <button type="button" className="link-button" onClick={() => void remove(view.id, view.name)}>
                  {t('common.delete')}
                  <span className="sr-only"> {view.name}</span>
                </button>
              </li>
            );
          })}
        </ul>
        {error === null ? null : <ProblemNote error={error} />}
        <p className="small-note">{t('explore.viewsHelp')}</p>
      </div>
    </details>
  );
}
