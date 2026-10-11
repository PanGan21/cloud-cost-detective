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
import { Menu } from './Menu.tsx';
import { useMenu } from './menuContext.ts';
import styles from './Explore.module.css';

// The saved views menu next to the query sentence.
export function SavedViews() {
  const t = useT();
  const views = useViews();
  const list = views.data?.views ?? [];
  return (
    <Menu label={t('explore.savedViews', { count: list.length })}>
      <ViewList views={views} />
    </Menu>
  );
}

function ViewList({ views }: { views: ReturnType<typeof useViews> }) {
  const t = useT();
  const announce = useAnnounce();
  const client = useQueryClient();
  const menu = useMenu();
  const [error, setError] = useState<unknown>(null);
  const list = views.data?.views ?? [];

  const remove = async (id: string, name: string) => {
    setError(null);
    try {
      await api.deleteView(id);
      await client.invalidateQueries({ queryKey: keys.views });
      announce(t('explore.viewDeleted', { name }));
      menu.focusLabel();
    } catch (failure) {
      setError(failure);
    }
  };

  return (
    <>
      <QueryStatus query={views} />
      {views.data !== undefined && list.length === 0 ? <p>{t('explore.noViews')}</p> : null}
      <ul className={styles.viewList}>
        {list.map((view) => {
          return (
            <li key={view.id} className={styles.viewItem}>
              <AppLink href={href('/explore', savedQuerySearch(view.query))} onClickCapture={menu.close}>
                {view.name}
              </AppLink>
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
    </>
  );
}
