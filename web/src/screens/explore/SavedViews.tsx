import { useQueryClient } from '@tanstack/react-query';
import { useId, useRef, useState, type KeyboardEvent, type SyntheticEvent } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useViews } from '../../api/queries.ts';
import type { SavedView } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { UndoMessage } from '../../components/UndoMessage.tsx';
import { useOutsidePress } from '../../components/useOutsidePress.ts';
import { cx } from '../../components/cx.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { exploreSearch, savedQuerySearch, type ExploreQuery } from '../../state/exploreQuery.ts';
import { href } from '../../state/url.ts';
import { Menu } from './Menu.tsx';
import { useMenu } from './menuContext.ts';
import styles from './Explore.module.css';

// The API limit of a view name.
const NAME_LIMIT = 100;

// "Save view" and the saved views menu, side by side next to the query sentence.
export function SavedViews({ query }: { query: ExploreQuery }) {
  const t = useT();
  const views = useViews();
  const list = views.data?.views ?? [];
  const deletion = useDeleteView();
  return (
    <div className={styles.views}>
      <SaveView query={query} />
      <Menu label={t('explore.savedViews', { count: list.length })} align="end">
        <ViewList views={views} onDelete={(view) => void deletion.remove(view)} />
      </Menu>
      {deletion.error === null ? null : <ProblemNote error={deletion.error} />}
      {deletion.deleted === null ? null : (
        <UndoMessage
          key={deletion.deleted.id}
          attempt={deletion.failedRestores}
          message={t('explore.viewDeleted', { name: deletion.deleted.name })}
          onUndo={() => void deletion.restore()}
          onTimeout={deletion.end}
        />
      )}
    </div>
  );
}

// To undo a delete, the app saves the same name and query again.
function useDeleteView() {
  const t = useT();
  const client = useQueryClient();
  const announce = useAnnounce();
  const [deleted, setDeleted] = useState<SavedView | null>(null);
  const [failedRestores, setFailedRestores] = useState(0);
  const [error, setError] = useState<unknown>(null);
  const refresh = () => client.invalidateQueries({ queryKey: keys.views });
  const remove = async (view: SavedView) => {
    setError(null);
    try {
      await api.deleteView(view.id);
      setFailedRestores(0);
      setDeleted(view);
      await refresh();
    } catch (failure) {
      setError(failure);
    }
  };
  const restore = async () => {
    if (deleted === null) return;
    try {
      await api.createView({ name: deleted.name, query: deleted.query });
      setDeleted(null);
      setError(null);
      await refresh();
      announce(t('explore.viewRestored', { name: deleted.name }));
    } catch (failure) {
      setError(failure);
      setFailedRestores((count) => count + 1);
    }
  };
  const end = () => {
    setDeleted(null);
  };
  return { deleted, failedRestores, error, remove, restore, end };
}

// A name field with a visible count of its characters, so the limit never comes as a surprise.
function NameField({ id, label, value, onChange }: { id: string; label: string; value: string; onChange: (value: string) => void }) {
  const t = useT();
  const hintId = useId();
  return (
    <>
      <label htmlFor={id}>{label}</label>
      <input
        id={id}
        className="input"
        value={value}
        maxLength={NAME_LIMIT}
        aria-describedby={hintId}
        autoFocus
        onChange={(event) => {
          onChange(event.target.value);
        }}
      />
      <span id={hintId} className="small-note">
        {t('explore.viewNameHint', { count: value.length, limit: NAME_LIMIT })}
      </span>
    </>
  );
}

// Escape closes a form, as the Cancel button does. The key does not reach the menu, so the menu stays open.
function closeOnEscape(event: KeyboardEvent, close: () => void) {
  if (event.key !== 'Escape') return;
  event.preventDefault();
  event.stopPropagation();
  close();
}

// "Save view" opens its form in a panel over the page, like the menu of saved views. So the form and its
// errors never move the page.
function SaveView({ query }: { query: ExploreQuery }) {
  const t = useT();
  const announce = useAnnounce();
  const client = useQueryClient();
  const nameId = useId();
  const panelId = useId();
  const [saving, setSaving] = useState(false);
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const container = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const closeForm = (focus = true) => {
    setSaving(false);
    setName('');
    setError(null);
    if (focus) button.current?.focus();
  };
  useOutsidePress(container, () => {
    closeForm(false);
  }, saving);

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
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div ref={container} className={cx(styles.filterMenu, styles.menuEnd)}>
      <button
        ref={button}
        type="button"
        className="link-button"
        aria-expanded={saving}
        aria-controls={saving ? panelId : undefined}
        onClick={() => {
          if (saving) closeForm();
          else setSaving(true);
        }}
      >
        {t('explore.saveView')}
      </button>
      {saving ? (
        <form
          id={panelId}
          className={cx(styles.filterPanel, styles.panelEnd, styles.saveForm)}
          onSubmit={(event) => void save(event)}
          onKeyDown={(event) => {
            closeOnEscape(event, closeForm);
          }}
        >
          <NameField id={nameId} label={t('explore.viewName')} value={name} onChange={setName} />
          <span className={styles.viewButtons}>
            {/* aria-disabled keeps focus on the buttons while they are busy, where disabled would drop it to the body. */}
            <button type="submit" className="button" aria-disabled={busy || name.trim() === ''}>
              {t('explore.saveViewSubmit')}
            </button>
            <button
              type="button"
              className="link-button"
              onClick={() => {
                closeForm();
              }}
            >
              {t('common.cancel')}
            </button>
          </span>
          {error === null ? null : <ProblemNote error={error} />}
        </form>
      ) : null}
    </div>
  );
}

function ViewList({ views, onDelete }: { views: ReturnType<typeof useViews>; onDelete: (view: SavedView) => void }) {
  const t = useT();
  const menu = useMenu();
  const [renaming, setRenaming] = useState<string | null>(null);
  // The rename form replaces the "Rename" button of its view, so focus returns to that button when the form closes.
  const returnFocus = useRef<string | null>(null);
  const list = views.data?.views ?? [];
  return (
    <>
      <QueryStatus query={views} />
      {views.data !== undefined && list.length === 0 ? <p>{t('explore.noViews')}</p> : null}
      <ul className={styles.viewList}>
        {list.map((view) =>
          renaming === view.id ? (
            <li key={view.id}>
              <RenameForm
                view={view}
                onDone={() => {
                  returnFocus.current = view.id;
                  setRenaming(null);
                }}
              />
            </li>
          ) : (
            <li key={view.id} className={styles.viewItem}>
              <AppLink href={href('/explore', savedQuerySearch(view.query))} onClickCapture={menu.close}>
                {view.name}
              </AppLink>
              <span className={styles.viewButtons}>
                <button
                  ref={(button) => {
                    if (button !== null && returnFocus.current === view.id) {
                      returnFocus.current = null;
                      button.focus();
                    }
                  }}
                  type="button"
                  className="link-button"
                  onClick={() => {
                    setRenaming(view.id);
                  }}
                >
                  {t('explore.rename')}
                  <span className="sr-only"> {view.name}</span>
                </button>
                <button
                  type="button"
                  className="link-button"
                  onClick={() => {
                    onDelete(view);
                  }}
                >
                  {t('common.delete')}
                  <span className="sr-only"> {view.name}</span>
                </button>
              </span>
            </li>
          ),
        )}
      </ul>
      <p className="small-note">{t('explore.viewsHelp')}</p>
    </>
  );
}

function RenameForm({ view, onDone }: { view: SavedView; onDone: () => void }) {
  const t = useT();
  const announce = useAnnounce();
  const client = useQueryClient();
  const nameId = useId();
  const [name, setName] = useState(view.name);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const save = async (event: SyntheticEvent) => {
    event.preventDefault();
    const trimmed = name.trim();
    if (trimmed === '' || busy) return;
    setBusy(true);
    setError(null);
    try {
      await api.updateView(view.id, { name: trimmed, query: view.query });
      await client.invalidateQueries({ queryKey: keys.views });
      announce(t('explore.viewRenamed', { name: trimmed }));
      onDone();
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      className={styles.renameForm}
      onSubmit={(event) => void save(event)}
      onKeyDown={(event) => {
        closeOnEscape(event, onDone);
      }}
    >
      <NameField id={nameId} label={t('explore.renameView', { name: view.name })} value={name} onChange={setName} />
      <span className={styles.viewButtons}>
        <button type="submit" className="button" aria-disabled={busy || name.trim() === ''}>
          {t('explore.renameSubmit')}
        </button>
        <button type="button" className="link-button" onClick={onDone}>
          {t('common.cancel')}
        </button>
      </span>
      {error === null ? null : <ProblemNote error={error} />}
    </form>
  );
}
