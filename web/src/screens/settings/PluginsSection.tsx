import { useQueryClient } from '@tanstack/react-query';
import { useId, useRef, useState, type ReactNode } from 'react';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { keys, useConnections, usePlugins } from '../../api/queries.ts';
import type { FolderProblem, Job, Plugin, PluginProblem } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { Dialog } from '../../components/Dialog.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { TableFrame } from '../../components/TableFrame.tsx';
import { useFocusAfterChange } from '../../components/useFocusAfterChange.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT } from '../../i18n/t.ts';
import { useFollowJob } from '../../state/useFollowJob.ts';
import styles from './Settings.module.css';

const FINGERPRINT_LENGTH = 12;

// A program runs as the user, so its dialog shows the full hash (section 10.6).
function fingerprint(plugin: Plugin): string {
  return plugin.type === 'connector_program' ? plugin.sha256 : plugin.sha256.slice(0, FINGERPRINT_LENGTH);
}

// A mapping profile is data, so it needs no enable. An invalid plugin does not load (section 5.11.2).
function canSwitch(plugin: Plugin): boolean {
  return plugin.type !== 'mapping' && plugin.state !== 'invalid';
}

function isPluginChanged(error: unknown): boolean {
  return error instanceof ApiError && error.status === 409 && error.problem?.type === 'plugin-changed';
}

// Settings > Plugins (section 13.5.10). Each rule plugin and program is off until the user enables it.
export function PluginsSection() {
  const t = useT();
  const plugins = usePlugins();
  const connections = useConnections();
  const client = useQueryClient();
  const heading = useRef<HTMLHeadingElement>(null);
  const [enabling, setEnabling] = useState<Plugin>();
  const [removing, setRemoving] = useState<Plugin>();
  const focusAfterChange = useFocusAfterChange(removing);
  const [busy, setBusy] = useState<string>();
  const [result, setResult] = useState<ReactNode>();
  const [error, setError] = useState<unknown>(null);
  const [jobId, setJobId] = useState<string>();
  // An enable or a disable of a rule starts an analysis run. Its end changes the findings and the rules.
  useFollowJob(jobId);

  // A plugin changes the rules, the connection choices, the connections, and the mapping profiles.
  const refresh = async (job: Job | undefined) => {
    if (job !== undefined) {
      setJobId(job.id);
      await client.invalidateQueries({ queryKey: keys.activeJobs });
    }
    await Promise.all(
      [keys.plugins, keys.rules, keys.connectors, keys.connections, keys.mappings].map((queryKey) => client.invalidateQueries({ queryKey })),
    );
  };

  const disable = async (plugin: Plugin) => {
    if (busy !== undefined) return;
    setBusy(plugin.name);
    setError(null);
    setResult(undefined);
    try {
      const change = await api.disablePlugin(plugin.name);
      setResult(t(plugin.type === 'connector_program' ? 'plugins.disabledProgram' : 'plugins.disabledRule', { name: plugin.name }));
      await refresh(change.job);
    } catch (failure) {
      setError(failure);
    } finally {
      setBusy(undefined);
    }
  };

  const enabled = async (plugin: Plugin, job: Job | undefined) => {
    setEnabling(undefined);
    setError(null);
    const connectionCount = (connections.data?.connections ?? []).filter((connection) => connection.connector === plugin.connector_id).length;
    setResult(
      plugin.type === 'connector_program' && connectionCount > 0 ? (
        t('plugins.enabledProgramWithConnections', { name: plugin.name })
      ) : plugin.type === 'connector_program' ? (
        <Msg id="plugins.enabledProgram" values={{ name: plugin.name, connections: <a href="#connections">{t('settings.connections')}</a> }} />
      ) : (
        t('plugins.enabledRule', { name: plugin.name })
      ),
    );
    await refresh(job);
  };

  const removed = async (plugin: Plugin, deletedConnections: number, job: Job | undefined) => {
    setError(null);
    const text = t('plugins.removed', { name: plugin.name, type: plugin.type });
    setResult(deletedConnections > 0 ? `${text} ${t('plugins.removedConnections', { count: deletedConnections })}` : text);
    await refresh(job);
    // The row of the plugin is gone, so the focus goes to the heading of the section.
    focusAfterChange(() => heading.current);
    setRemoving(undefined);
  };

  const list = plugins.data;
  return (
    <section id="plugins" className="section" aria-labelledby="settings-plugins">
      <h2 ref={heading} id="settings-plugins" className="section-heading" tabIndex={-1}>
        {t('settings.plugins')}
      </h2>
      <QueryStatus query={plugins} />
      {list === undefined ? null : (
        <>
          {list.plugins.length === 0 ? (
            <p className={styles.note}>
              <Msg
                id="plugins.empty"
                values={{ folder: <span className="mono">{list.folder}</span>, command: <code className={styles.code}>ccd plugins install PATH</code> }}
              />
            </p>
          ) : (
            <>
              <p className="small-note">
                {t('plugins.intro')} <span className={cx('mono', styles.note)}>{list.folder}</span>
              </p>
              <PluginTable
                plugins={list.plugins}
                busy={busy}
                onEnable={(plugin) => {
                  setError(null);
                  setEnabling(plugin);
                }}
                onDisable={(plugin) => void disable(plugin)}
                onRemove={(plugin) => {
                  setError(null);
                  setRemoving(plugin);
                }}
              />
            </>
          )}
          <FolderProblems problems={list.problems} />
        </>
      )}
      {error === null ? null : <ProblemNote error={error} />}
      <p role="status" className={styles.pluginResult}>
        {result}
      </p>
      {enabling === undefined ? null : (
        <EnableDialog
          plugin={enabling}
          onCancel={() => {
            setEnabling(undefined);
          }}
          onEnabled={(plugin, job) => void enabled(plugin, job)}
          onChanged={() => void client.invalidateQueries({ queryKey: keys.plugins })}
        />
      )}
      {removing === undefined ? null : (
        <RemoveDialog
          plugin={removing}
          onCancel={() => {
            setRemoving(undefined);
          }}
          onRemoved={(count, job) => void removed(removing, count, job)}
        />
      )}
    </section>
  );
}

interface PluginTableProps {
  plugins: readonly Plugin[];
  busy: string | undefined;
  onEnable: (plugin: Plugin) => void;
  onDisable: (plugin: Plugin) => void;
  onRemove: (plugin: Plugin) => void;
}

function PluginTable({ plugins, busy, onEnable, onDisable, onRemove }: PluginTableProps) {
  const t = useT();
  return (
    <TableFrame label={t('table.plugins')}>
      <table className="ledger stack-table">
        <thead>
          <tr>
            <th scope="col">{t('plugins.table.name')}</th>
            <th scope="col">{t('plugins.table.type')}</th>
            <th scope="col">{t('plugins.table.version')}</th>
            <th scope="col">{t('plugins.table.state')}</th>
            <th scope="col">
              <span className="sr-only">{t('plugins.actions')}</span>
            </th>
          </tr>
        </thead>
        {plugins.map((plugin) => (
          <PluginRow key={plugin.name} plugin={plugin} busy={busy === plugin.name} onEnable={onEnable} onDisable={onDisable} onRemove={onRemove} />
        ))}
      </table>
    </TableFrame>
  );
}

// The note under a row: the reason of a changed plugin, or the first problem of an invalid one with its fix.
function rowNote(plugin: Plugin): PluginProblem | undefined {
  if (plugin.state === 'invalid') return plugin.problems[0] ?? { text: plugin.reason, fix: '' };
  if (plugin.state === 'changed' && plugin.reason !== '') return { text: plugin.reason, fix: '' };
  return undefined;
}

interface PluginRowProps {
  plugin: Plugin;
  busy: boolean;
  onEnable: (plugin: Plugin) => void;
  onDisable: (plugin: Plugin) => void;
  onRemove: (plugin: Plugin) => void;
}

// One body for each plugin, so that its note stays with its row.
function PluginRow({ plugin, busy, onEnable, onDisable, onRemove }: PluginRowProps) {
  const t = useT();
  const note = rowNote(plugin);
  const on = plugin.state === 'on';
  return (
    <tbody className={styles.pluginBody}>
      <tr className={note === undefined ? undefined : styles.pluginRowWithNote}>
        <th scope="row" className="mono">
          {plugin.name}
        </th>
        <td data-label={t('plugins.table.type')}>{t('plugins.type', { type: plugin.type })}</td>
        <td data-label={t('plugins.table.version')} className="mono">
          {plugin.version}
        </td>
        <td data-label={t('plugins.table.state')}>{t('plugins.state', { state: plugin.state })}</td>
        <td className={styles.pluginActions}>
          <span className={styles.rowActions}>
            {/* One button for both actions, so that the focus stays on it when the state changes. */}
            {canSwitch(plugin) ? (
              <button
                type="button"
                className="link-button"
                aria-disabled={busy}
                aria-label={t(on ? 'plugins.disableLabel' : 'plugins.enableLabel', { name: plugin.name })}
                onClick={() => {
                  if (busy) return;
                  if (on) onDisable(plugin);
                  else onEnable(plugin);
                }}
              >
                {t(on ? 'plugins.disable' : 'plugins.enable')}
              </button>
            ) : null}
            <button
              type="button"
              className="link-button"
              aria-disabled={busy}
              aria-label={t('plugins.removeLabel', { name: plugin.name })}
              onClick={() => {
                if (!busy) onRemove(plugin);
              }}
            >
              {t('plugins.remove')}
            </button>
          </span>
        </td>
      </tr>
      {note === undefined ? null : (
        <tr className={styles.pluginNoteRow}>
          <td colSpan={5}>
            <p className={styles.note}>{note.text}</p>
            {note.fix === '' ? null : <p className={cx('small-note', styles.note)}>{note.fix}</p>}
          </td>
        </tr>
      )}
    </tbody>
  );
}

function FolderProblems({ problems }: { problems: readonly FolderProblem[] }) {
  const t = useT();
  if (problems.length === 0) return null;
  return (
    <div className={styles.folderProblems}>
      <h3 className={styles.subheading}>{t('plugins.folderProblems')}</h3>
      <ul className={styles.permissionList}>
        {problems.map((problem) => (
          <li key={problem.path}>
            <p className={styles.note}>{problem.text}</p>
            <p className={cx('small-note', styles.note)}>{problem.fix}</p>
          </li>
        ))}
      </ul>
    </div>
  );
}

interface EnableDialogProps {
  plugin: Plugin;
  onCancel: () => void;
  onEnabled: (plugin: Plugin, job: Job | undefined) => void;
  onChanged: () => void;
}

// The dialog shows what the user trusts, and sends the hash that it shows. The focus starts on "Cancel", because the
// enable trusts code (section 13.5.10). When the files changed after the dialog opened, the server answers 409, and
// the dialog loads the new details. The focus then goes back to "Cancel", so a second Enter does not trust files that
// the user did not read. "Cancel" then has the message as its description, so a screen reader reads it.
function EnableDialog({ plugin, onCancel, onEnabled, onChanged }: EnableDialogProps) {
  const t = useT();
  const errorId = useId();
  const cancelButton = useRef<HTMLButtonElement>(null);
  const [shown, setShown] = useState(plugin);
  const [changed, setChanged] = useState(false);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const enable = async () => {
    if (sending) return;
    setSending(true);
    setError(null);
    setChanged(false);
    try {
      const change = await api.enablePlugin(shown.name, shown.sha256);
      onEnabled(change.plugin, change.job);
    } catch (failure) {
      setError(failure);
      if (isPluginChanged(failure)) {
        setChanged(true);
        cancelButton.current?.focus();
        onChanged();
        try {
          setShown(await api.plugin(shown.name));
        } catch (reload) {
          setError(reload);
        }
      }
    } finally {
      setSending(false);
    }
  };

  return (
    <Dialog
      title={t('plugins.enableTitle', { name: shown.name })}
      onClose={onCancel}
      actions={
        <>
          <button ref={cancelButton} type="button" className="button" aria-describedby={changed ? errorId : undefined} onClick={onCancel}>
            {t('common.cancel')}
          </button>
          <button type="button" className="button button-primary" aria-disabled={sending} onClick={() => void enable()}>
            {t('plugins.enablePlugin')}
          </button>
        </>
      }
    >
      <dl className={styles.facts}>
        <dt>{t('plugins.table.type')}</dt>
        <dd>{t('plugins.type', { type: shown.type })}</dd>
        <dt>{t('plugins.table.version')}</dt>
        <dd className="mono">{shown.version}</dd>
        <dt>{t('plugins.description')}</dt>
        <dd>{shown.description}</dd>
        <dt>{t('plugins.fingerprint')}</dt>
        <dd className="mono">{fingerprint(shown)}</dd>
      </dl>
      {shown.type === 'connector_program' ? (
        <div className={styles.permissions}>
          <p>{t('plugins.programReads')}</p>
          <ul className={styles.permissionList}>
            {(shown.permissions ?? []).map((permission) => (
              <li key={permission}>{permission}</li>
            ))}
          </ul>
        </div>
      ) : null}
      {shown.trust_text === '' ? null : <p className={styles.trustText}>{shown.trust_text}</p>}
      {error === null ? null : (
        <div id={errorId}>
          <ProblemNote error={error} />
        </div>
      )}
    </Dialog>
  );
}

interface RemoveDialogProps {
  plugin: Plugin;
  onCancel: () => void;
  onRemoved: (deletedConnections: number, job: Job | undefined) => void;
}

// A removal has no undo, because the tool deletes the files (section 13.5.10).
function RemoveDialog({ plugin, onCancel, onRemoved }: RemoveDialogProps) {
  const t = useT();
  const connections = useConnections();
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const count = (connections.data?.connections ?? []).filter((connection) => connection.connector === plugin.connector_id).length;

  const remove = async () => {
    if (sending) return;
    setSending(true);
    setError(null);
    try {
      const removal = await api.removePlugin(plugin.name);
      onRemoved(removal.deleted_connections, removal.job);
    } catch (failure) {
      setError(failure);
      setSending(false);
    }
  };

  return (
    <Dialog
      title={t('plugins.removeTitle', { name: plugin.name })}
      onClose={onCancel}
      actions={
        <>
          <button type="button" className="button" onClick={onCancel}>
            {t('common.cancel')}
          </button>
          <button type="button" className="button button-primary" aria-disabled={sending} onClick={() => void remove()}>
            {t('plugins.removePlugin')}
          </button>
        </>
      }
    >
      <p>{t('plugins.removeText', { type: plugin.type, count })}</p>
      {error === null ? null : <ProblemNote error={error} />}
    </Dialog>
  );
}
