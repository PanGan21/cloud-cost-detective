import { useQueryClient } from '@tanstack/react-query';
import { useRef, useState } from 'react';
import { api } from '../../api/endpoints.ts';
import { keys, useConnections, useConnectors } from '../../api/queries.ts';
import type { Connection, Connector } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { TableFrame } from '../../components/TableFrame.tsx';
import { UndoMessage } from '../../components/UndoMessage.tsx';
import { useFocusAfterChange } from '../../components/useFocusAfterChange.ts';
import { useFormat } from '../../format/useFormat.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { firstValue, href, useGo, useRawSearch, withParam } from '../../state/url.ts';
import { connectionAnchor, connectionEditAnchor, connectorNameOf, scheduleText, sortedConnections, testStateText } from '../data/connectionText.ts';
import { ConnectionPanel } from './ConnectionPanel.tsx';
import styles from './Settings.module.css';

// undefined: the panel is closed. "new": the panel adds a connection. A connection: the panel changes it.
type Editing = 'new' | Connection | undefined;

// Settings > Connections (section 13.5.10). The address /settings?add=opencost#connections opens the panel with OpenCost.
export function ConnectionsSection() {
  const t = useT();
  const search = useRawSearch();
  const go = useGo();
  const client = useQueryClient();
  const announce = useAnnounce();
  const connections = useConnections();
  const connectors = useConnectors();
  const addButton = useRef<HTMLButtonElement>(null);
  const addParam = firstValue(search, 'add');
  const [editing, setEditing] = useState<Editing>(addParam === undefined ? undefined : 'new');
  const [testOnOpen, setTestOnOpen] = useState(false);
  const [deleted, setDeleted] = useState<Connection>();
  // The row of a deleted connection keeps its place, hidden, until the undo message closes. Thus "Undo" does not move
  // the rows below.
  const [gap, setGap] = useState<Connection>();
  const focusAfterUndo = useFocusAfterChange(deleted);
  const focusAfterRestore = useFocusAfterChange(gap);
  const [error, setError] = useState<unknown>(null);
  const list = sortedConnections(connections.data?.connections ?? []);
  const rows = gap === undefined || list.some((item) => item.id === gap.id) ? list : sortedConnections([...list, gap]);
  const connectorList = connectors.data?.connectors ?? [];

  const close = () => {
    setEditing(undefined);
    // The panel of ?add= opens once. A reload of the page then does not open it again.
    if (addParam !== undefined) go(`${href('/settings', withParam(search, 'add', undefined))}#connections`, { replace: true });
    addButton.current?.focus();
  };

  const remove = async (connection: Connection) => {
    setError(null);
    try {
      await api.deleteConnection(connection.id);
      setDeleted(connection);
      setGap(connection);
      await client.invalidateQueries({ queryKey: keys.connections });
    } catch (failure) {
      setError(failure);
    }
  };

  // After "Undo", the focus goes to the restored row, which keeps its place.
  const restore = async (connection: Connection) => {
    setDeleted(undefined);
    try {
      await api.restoreConnection(connection.id);
      announce(t('connections.restored', { name: connection.name }));
    } catch (failure) {
      setError(failure);
    } finally {
      await client.invalidateQueries({ queryKey: keys.connections });
      focusAfterRestore(() => document.getElementById(connectionEditAnchor(connection.id)) ?? addButton.current);
      setGap(undefined);
    }
  };

  return (
    <section id="connections" className="section" aria-labelledby="settings-connections">
      <div className="section-header">
        <h2 id="settings-connections" className="section-heading">
          {t('settings.connections')}
        </h2>
        <button
          ref={addButton}
          type="button"
          className="button"
          onClick={() => {
            setTestOnOpen(false);
            setEditing('new');
          }}
        >
          {t('connections.add')}
        </button>
      </div>
      <QueryStatus query={connections} />
      {connectors.isError ? <ProblemNote error={connectors.error} /> : null}
      {connections.data !== undefined && rows.length === 0 ? <p>{t('connections.empty')}</p> : null}
      {rows.length === 0 ? null : (
        <ConnectionTable
          connections={rows}
          hiddenId={gap?.id}
          connectors={connectorList}
          onEdit={(connection) => {
            setTestOnOpen(false);
            setEditing(connection);
          }}
          onTest={(connection) => {
            setTestOnOpen(true);
            setEditing(connection);
          }}
          onDelete={(connection) => void remove(connection)}
        />
      )}
      {error === null ? null : <ProblemNote error={error} />}
      {editing === undefined || connectors.data === undefined ? null : (
        <ConnectionPanel
          connectors={connectorList}
          connections={list}
          connection={editing === 'new' ? undefined : editing}
          initialConnector={editing === 'new' ? addParam : undefined}
          testOnOpen={testOnOpen}
          onClose={close}
        />
      )}
      {deleted === undefined ? null : (
        <UndoMessage
          key={deleted.id}
          message={t('connections.deleted', { name: deleted.name })}
          onUndo={() => void restore(deleted)}
          onTimeout={() => {
            focusAfterUndo(() => addButton.current);
            setDeleted(undefined);
            setGap(undefined);
          }}
        />
      )}
    </section>
  );
}

interface ConnectionTableProps {
  connections: readonly Connection[];
  hiddenId: string | undefined;
  connectors: readonly Connector[];
  onEdit: (connection: Connection) => void;
  onTest: (connection: Connection) => void;
  onDelete: (connection: Connection) => void;
}

function ConnectionTable({ connections, hiddenId, connectors, onEdit, onTest, onDelete }: ConnectionTableProps) {
  const t = useT();
  return (
    <TableFrame label={t('table.connections')}>
      <table className="ledger stack-table">
        <thead>
          <tr>
            <th scope="col">{t('connections.table.name')}</th>
            <th scope="col">{t('connections.table.type')}</th>
            <th scope="col">{t('connections.table.place')}</th>
            <th scope="col">{t('connections.table.schedule')}</th>
            <th scope="col">{t('connections.table.test')}</th>
            <th scope="col">
              <span className="sr-only">{t('connections.actions')}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {connections.map((connection) => (
            <ConnectionRow
              key={connection.id}
              connection={connection}
              hidden={connection.id === hiddenId}
              typeName={connectorNameOf(connection, connectors, t)}
              onEdit={onEdit}
              onTest={onTest}
              onDelete={onDelete}
            />
          ))}
        </tbody>
      </table>
    </TableFrame>
  );
}

interface ConnectionRowProps {
  connection: Connection;
  hidden: boolean;
  typeName: string;
  onEdit: (connection: Connection) => void;
  onTest: (connection: Connection) => void;
  onDelete: (connection: Connection) => void;
}

// "Test" opens the panel, which runs the test of the stored connection. The lines show in the panel, so the rows below
// do not move (section 13.5.10).
function ConnectionRow({ connection, hidden, typeName, onEdit, onTest, onDelete }: ConnectionRowProps) {
  const t = useT();
  const format = useFormat();
  return (
    <tr id={hidden ? undefined : connectionAnchor(connection.id)} className={hidden ? styles.hiddenRow : undefined}>
      <th scope="row">{connection.name}</th>
      {/* The name of a program comes from its plugin, so its text direction stays inside the cell. */}
      <td data-label={t('connections.table.type')}>
        <bdi>{typeName}</bdi>
      </td>
      <td data-label={t('connections.table.place')} className={cx('mono', styles.place)}>
        {connection.target === '' ? <span className="small-note">{t('connections.noPlace')}</span> : <bdi>{connection.target}</bdi>}
      </td>
      <td data-label={t('connections.table.schedule')}>{scheduleText(connection.interval_hours, t)}</td>
      <td data-label={t('connections.table.test')}>
        {connection.available ? testStateText(connection, t, format) : (connection.reason ?? t('connections.needsLocal'))}
      </td>
      <td>
        <span className={styles.rowActions}>
          <button
            id={connectionEditAnchor(connection.id)}
            type="button"
            className="link-button"
            aria-label={t('connections.editLabel', { name: connection.name })}
            onClick={() => {
              onEdit(connection);
            }}
          >
            {t('connections.edit')}
          </button>
          {connection.available ? (
            <button
              type="button"
              className="link-button"
              aria-label={t('connections.testLabel', { name: connection.name })}
              data-connection-test=""
              onClick={() => {
                onTest(connection);
              }}
            >
              {t('connections.test')}
            </button>
          ) : null}
          <button
            type="button"
            className="link-button"
            aria-label={t('connections.deleteLabel', { name: connection.name })}
            onClick={() => {
              onDelete(connection);
            }}
          >
            {t('common.delete')}
          </button>
        </span>
      </td>
    </tr>
  );
}
