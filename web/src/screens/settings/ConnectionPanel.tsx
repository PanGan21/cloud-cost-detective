import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useId, useRef, useState, type Ref, type SyntheticEvent } from 'react';
import { flushSync } from 'react-dom';
import { api } from '../../api/endpoints.ts';
import { keys, usePlugins, useWorkspace } from '../../api/queries.ts';
import type { Connection, ConnectionTest, Connector, ConnectorField, ConnectorGroup, PrometheusQuery } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { describedBy } from '../../components/describedBy.ts';
import { Drawer } from '../../components/Drawer.tsx';
import { FieldNotes } from '../../components/FieldNotes.tsx';
import { isPlainClick } from '../../components/plainClick.ts';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT, type Translate } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { useGo } from '../../state/url.ts';
import { programPluginOf, scheduleText } from '../data/connectionText.ts';
import {
  authOff,
  COUNT_METRICS,
  defaultQueries,
  draftOf,
  fieldShows,
  MAX_EXPRESSION,
  MAX_QUERIES,
  METRIC_NAMES,
  nextFetchAfterTest,
  problemsOf,
  QUERY_PARTS,
  queryPartKey,
  requestOf,
  scheduleChoices,
  secretGoesAway,
  secretKind,
  serverProblems,
  withoutChanged,
  withoutQueryProblems,
  type ConnectionDraft,
  type DraftProblems,
  type QueryPart,
} from './connectionForm.ts';
import { SetupSteps } from './SetupSteps.tsx';
import { TestLines } from './TestLines.tsx';
import styles from './Settings.module.css';

interface ConnectionPanelProps {
  connectors: readonly Connector[];
  connections: readonly Connection[];
  // The stored connection to change. Undefined adds a connection.
  connection: Connection | undefined;
  // The connector that a new connection starts with, for example from /settings?add=opencost.
  initialConnector: string | undefined;
  // True for "Test" in a row: the panel runs the test of the stored connection when it opens.
  testOnOpen: boolean;
  onClose: () => void;
}

const GROUP_ORDER: readonly ConnectorGroup[] = ['billing', 'quick_start', 'usage', 'program'];

// The billing exports first, then the quick starts, then the usage data, then the programs (section 13.5.10).
function inGroupOrder(connectors: readonly Connector[]): Connector[] {
  return GROUP_ORDER.flatMap((group) => connectors.filter((connector) => connector.group === group));
}

// The wanted connector, else the first that this server can use.
function firstConnector(connectors: readonly Connector[], wanted: string | undefined): Connector | undefined {
  const usable = inGroupOrder(connectors).filter((connector) => connector.available);
  return usable.find((connector) => connector.id === wanted) ?? usable[0] ?? connectors[0];
}

// "Add connection" and "Edit" (section 13.5.10). "Save and test connection" saves, stores the secret, and runs the test.
// The fields stay locked during the test, so the result matches the saved values.
export function ConnectionPanel(props: ConnectionPanelProps) {
  // A server that does not bind to 127.0.0.1 cannot use the sign-in of this computer (section 5.12.4). The default
  // sign-in depends on it, so the panel opens when the workspace is known.
  const workspace = useWorkspace();
  if (workspace.isPending) return null;
  const { connection, connectors } = props;
  // A program that is off or changed is not in the connector list. The panel then says why it cannot change the connection.
  if (connection !== undefined && !connectors.some((item) => item.id === connection.connector)) {
    return <ConnectorMissing connection={connection} onClose={props.onClose} />;
  }
  return <PanelForm {...props} local={workspace.data?.local_path_imports ?? true} />;
}

const PLUGINS_HREF = '/settings#plugins';

// "Edit" of a connection whose connector is not in the list: the reason and where to fix it (section 13.5.10).
function ConnectorMissing({ connection, onClose }: { connection: Connection; onClose: () => void }) {
  const t = useT();
  const go = useGo();
  const plugins = usePlugins();
  const plugin = programPluginOf(connection.connector);
  if (plugin !== undefined && plugins.isPending) return null;
  const changed = plugins.data?.plugins.find((item) => item.name === plugin)?.state === 'changed';
  // The link closes the panel, and the route change moves the focus to the heading of Settings > Plugins.
  const link = (
    <a
      href={PLUGINS_HREF}
      onClick={(event) => {
        if (!isPlainClick(event)) return;
        event.preventDefault();
        onClose();
        go(PLUGINS_HREF);
      }}
    >
      {t('connections.pluginSettings')}
    </a>
  );
  return (
    <Drawer title={t('connections.editTitle', { name: connection.name })} onClose={onClose}>
      <p className={styles.note}>
        {plugin === undefined ? (
          (connection.reason ?? t('connections.needsLocal'))
        ) : (
          <Msg id={changed ? 'connections.pluginChanged' : 'connections.needsPlugin'} values={{ name: <bdi>{plugin}</bdi>, plugins: link }} />
        )}
      </p>
    </Drawer>
  );
}

function PanelForm({ connectors, connections, connection, initialConnector, testOnOpen, onClose, local }: ConnectionPanelProps & { local: boolean }) {
  const t = useT();
  const format = useFormat();
  const client = useQueryClient();
  const baseId = useId();
  const firstControl = useRef<HTMLInputElement>(null);
  const resultBox = useRef<HTMLDivElement>(null);
  const testButton = useRef<HTMLButtonElement>(null);
  const testStarted = useRef(false);
  const [saved, setSaved] = useState(connection);
  // A stored connection keeps its connector, also when this server cannot use it.
  const [connector, setConnector] = useState(() =>
    connection === undefined ? firstConnector(connectors, initialConnector) : connectors.find((item) => item.id === connection.connector),
  );
  const [draft, setDraft] = useState(() => (connector === undefined ? undefined : draftOf(connector, connections, connection, local)));
  const [shown, setShown] = useState<DraftProblems>({});
  const [testing, setTesting] = useState(false);
  const [result, setResult] = useState<ConnectionTest>();
  const [outcome, setOutcome] = useState<string>();
  // "Not saved." shows in the status box of the panel, not in the toast, which can cover the fields on a phone.
  const [notSaved, setNotSaved] = useState<string>();
  const [secretRemoved, setSecretRemoved] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [queriesOpen, setQueriesOpen] = useState(false);
  // The test of "Test" in a row. It saves nothing, so there is no message under the lines.
  const testStored = async (stored: Connection) => {
    setTesting(true);
    try {
      setResult(await api.testConnection(stored.id));
    } catch (failure) {
      setError(failure);
    } finally {
      setTesting(false);
      await client.invalidateQueries({ queryKey: keys.connections });
    }
  };
  // The result shows under the button, which can be at the bottom of the panel.
  useEffect(() => {
    if (result !== undefined) resultBox.current?.scrollIntoView({ block: 'nearest' });
  }, [result]);
  // The ref keeps the test to one run when the effect runs two times in development.
  useEffect(() => {
    if (!testOnOpen || connection === undefined || testStarted.current) return;
    testStarted.current = true;
    void testStored(connection);
  });
  if (connector === undefined || draft === undefined) return null;
  const fieldId = (name: string) => `${baseId}-${name}`;

  const choose = (next: Connector) => {
    setConnector(next);
    setDraft(draftOf(next, connections, undefined, local));
    setShown({});
    setResult(undefined);
    setOutcome(undefined);
    setError(null);
  };

  const change = (patch: Partial<ConnectionDraft>) => {
    setShown(withoutChanged(shown, connector, draft, patch));
    setDraft({ ...draft, ...patch });
  };

  // The problems in the order of the fields in the panel. The queries come last.
  const problemOrder = () => {
    const queryKeys = connector.fields
      .filter((field) => field.type === 'queries')
      .flatMap((field) => [field.name, ...draft.queries.flatMap((_, index) => QUERY_PARTS.map((part) => queryPartKey(field.name, index, part)))]);
    const others = connector.fields.filter((field) => field.type !== 'queries').map((field) => field.name);
    return ['name', ...others, 'interval_hours', ...queryKeys];
  };

  const focusFirst = (problems: DraftProblems) => {
    const first = problemOrder().find((name) => problems[name] !== undefined);
    if (first === undefined) return;
    const problem = problems[first];
    // The fields of a query take focus only when the queries are open.
    if (connector.fields.some((field) => field.type === 'queries' && (first === field.name || first.startsWith(`${field.name}-`)))) {
      flushSync(() => {
        setQueriesOpen(true);
      });
    }
    document.getElementById(fieldId(first))?.focus();
    if (problem !== undefined) setNotSaved(t('settings.notSaved', { problem }));
  };

  const saveAndTest = async () => {
    setTesting(true);
    setError(null);
    setResult(undefined);
    setOutcome(undefined);
    try {
      const { connector: connectorId, ...change } = requestOf(connector, draft);
      let stored = saved === undefined ? await api.createConnection({ connector: connectorId, ...change }) : await api.updateConnection(saved.id, change);
      // The save worked, so an earlier "Not saved." message is no longer true.
      setNotSaved(undefined);
      setSaved(stored);
      setSecretRemoved(stored.secret_removed === true);
      const secretField = connector.fields.find((field) => field.type === 'secret');
      const secret = draft.secret.trim();
      if (secretField !== undefined && fieldShows(secretField, draft) && secret !== '') {
        stored = await api.setConnectionSecret(stored.id, secret);
        setSaved(stored);
        setSecretRemoved(false);
      }
      setDraft({ ...draft, secret: '' });
      const test = await api.testConnection(stored.id);
      setResult(test);
      // The status box of the panel reads the result, so a status message would read it a second time.
      setOutcome(outcomeText(test.ready, stored, Date.now(), t, format));
    } catch (failure) {
      const problems = serverProblems(failure, ['name', 'interval_hours', ...connector.fields.filter((field) => fieldShows(field, draft)).map((field) => field.name)]);
      if (problems === undefined) {
        setNotSaved(undefined);
        setError(failure);
      } else {
        // The locked fields cannot take focus, so they unlock before the focus moves to the first problem.
        flushSync(() => {
          setTesting(false);
          setShown(problems);
        });
        focusFirst(problems);
      }
    } finally {
      setTesting(false);
      await client.invalidateQueries({ queryKey: keys.connections });
    }
  };

  const submit = (event: SyntheticEvent) => {
    event.preventDefault();
    if (testing) return;
    const problems = Object.fromEntries(
      Object.entries(problemsOf(connector, draft)).map(([name, problem]) => [name, problem === undefined ? undefined : t(problem.id, problem.values)]),
    );
    setShown(problems);
    if (Object.keys(problems).length > 0) {
      focusFirst(problems);
      return;
    }
    void saveAndTest();
  };

  const visibleFields = connector.fields.filter((field) => fieldShows(field, draft));
  const queriesField = visibleFields.find((field) => field.type === 'queries');
  return (
    <Drawer
      title={saved === undefined ? t('connections.addTitle') : t('connections.editTitle', { name: saved.name })}
      onClose={onClose}
      initialFocus={testOnOpen ? testButton : firstControl}
    >
      <form className={styles.form} onSubmit={submit} noValidate>
        {/* A disabled fieldset locks every field during the test. The button stays outside it. */}
        <fieldset className={styles.lockSet} disabled={testing}>
          <ConnectorChoices
            name={`${baseId}-connector`}
            connectors={connectors}
            chosen={connector}
            locked={saved !== undefined}
            firstControl={saved === undefined ? firstControl : undefined}
            onChoose={choose}
          />
          {connector.group === 'quick_start' ? <QuickStartNote connector={connector} /> : null}
          {connector.group === 'program' ? <p className={styles.quickStartNote}>{t('connections.programNote')}</p> : null}

          <TextField
            id={fieldId('name')}
            label={t('connections.name')}
            help={t('connections.nameHelp')}
            value={draft.name}
            problem={shown.name}
            inputRef={saved === undefined ? undefined : firstControl}
            onChange={(name) => {
              change({ name });
            }}
          />
          {visibleFields
            .filter((field) => field.type !== 'queries')
            .map((field) => (
              <ConfigField
                key={field.name}
                id={fieldId(field.name)}
                field={field}
                draft={draft}
                connector={connector}
                local={local}
                saved={saved}
                secretRemoved={secretRemoved}
                problem={shown[field.name]}
                onChange={change}
              />
            ))}
          <ScheduleField id={fieldId('interval_hours')} connector={connector} draft={draft} problem={shown.interval_hours} onChange={change} />
          {queriesField === undefined ? null : (
            <QueriesField
              id={fieldId(queriesField.name)}
              connector={connector}
              name={queriesField.name}
              queries={draft.queries}
              open={queriesOpen}
              problems={shown}
              onToggle={setQueriesOpen}
              onChange={(queries) => {
                change({ queries });
              }}
              onReplace={(queries) => {
                change({ queries });
                setShown(withoutQueryProblems(shown, queriesField.name));
              }}
            />
          )}
        </fieldset>

        {connector.group === 'usage' || connector.group === 'program' ? null : <SetupSteps key={connector.id} connector={connector} config={requestOf(connector, draft).config ?? {}} />}
        <Permissions connector={connector} />

        {error === null ? null : <ProblemNote error={error} />}
        <div className={styles.testRow}>
          <button ref={testButton} type="submit" className="button button-primary" aria-disabled={testing}>
            {t(testing ? 'connections.testing' : 'connections.saveAndTest')}
          </button>
          <div ref={resultBox} role="status" className={styles.connectionResult}>
            {testing ? <p className="small-note">{t('connections.testingNote')}</p> : null}
            {notSaved === undefined || testing ? null : <p>{notSaved}</p>}
            {result === undefined ? null : <TestLines checks={result.checks} />}
            {/* The space keeps the last line and the message apart when a screen reader reads the box. The grid ignores it. */}
            {result === undefined || outcome === undefined ? null : ' '}
            {outcome === undefined ? null : <p>{outcome}</p>}
          </div>
        </div>
      </form>
    </Drawer>
  );
}

// The message under the test lines (section 13.5.10). Only the first passed test of a connection with no fetch starts a
// fetch at once.
function outcomeText(ready: boolean, connection: Connection, now: number, t: Translate, format: Formatters): string {
  if (!ready) return t('connections.savedNotReady');
  if (connection.interval_hours === 0) return t('connections.savedTestedManual');
  const next = nextFetchAfterTest(connection);
  if (next === undefined) return t('connections.savedTested');
  if (new Date(next).getTime() <= now) return t('connections.savedTestedDue');
  return t('connections.savedTestedNext', { date: format.instantDay(next), time: format.time(next) });
}

interface TextFieldProps {
  id: string;
  label: string;
  help: string;
  value: string;
  problem: string | undefined;
  mono?: boolean;
  type?: 'text' | 'password';
  disabled?: boolean;
  inputRef?: Ref<HTMLInputElement> | undefined;
  onChange: (value: string) => void;
}

function TextField({ id, label, help, value, problem, mono = false, type = 'text', disabled = false, inputRef, onChange }: TextFieldProps) {
  return (
    <div className={styles.field}>
      <label htmlFor={id}>{label}</label>
      <input
        ref={inputRef}
        id={id}
        className={cx('input', styles.fullInput, mono && 'mono')}
        type={type}
        value={value}
        disabled={disabled}
        autoComplete={type === 'password' ? 'new-password' : 'off'}
        spellCheck={false}
        aria-invalid={problem !== undefined}
        aria-describedby={describedBy(id, problem)}
        onChange={(event) => {
          onChange(event.target.value);
        }}
      />
      <FieldNotes id={id} help={help} problem={problem} />
    </div>
  );
}

interface ConfigFieldProps {
  id: string;
  field: ConnectorField;
  draft: ConnectionDraft;
  connector: Connector;
  local: boolean;
  saved: Connection | undefined;
  secretRemoved: boolean;
  problem: string | undefined;
  onChange: (patch: Partial<ConnectionDraft>) => void;
}

function ConfigField({ id, field, draft, connector, local, saved, secretRemoved, problem, onChange }: ConfigFieldProps) {
  const t = useT();
  const set = (value: string) => {
    onChange({ values: { ...draft.values, [field.name]: value } });
  };
  if (field.type === 'number') {
    return <NumberField id={id} field={field} value={draft.values[field.name] ?? ''} problem={problem} onChange={set} />;
  }
  if (field.type === 'select') {
    const value = draft.values[field.name] ?? '';
    const options = field.options ?? [];
    // The sign-in of this computer needs a server on 127.0.0.1 (section 5.12.4).
    const someOff = field.name === 'auth' && options.some((option) => authOff(connector, option, local));
    // With one choice there is nothing to select, so the value shows as text.
    const only = options.length === 1 ? options[0] : undefined;
    if (only !== undefined) {
      return (
        <div className={styles.field}>
          <p>{field.label}</p>
          <p id={id}>{t('connections.option', { value: only })}</p>
          <FieldNotes id={id} help={someOff ? `${field.help} ${t('connections.localAuthOff')}` : field.help} problem={problem} />
        </div>
      );
    }
    return (
      <div className={styles.field}>
        <label htmlFor={id}>{field.label}</label>
        <select
          id={id}
          className="select"
          value={value}
          aria-invalid={problem !== undefined}
          aria-describedby={describedBy(id, problem)}
          onChange={(event) => {
            set(event.target.value);
          }}
        >
          {options.map((option) => (
            <option key={option} value={option} disabled={field.name === 'auth' && authOff(connector, option, local)}>
              {t('connections.option', { value: option })}
            </option>
          ))}
        </select>
        <FieldNotes id={id} help={someOff ? `${field.help} ${t('connections.localAuthOff')}` : field.help} problem={problem} />
      </div>
    );
  }
  if (field.type === 'secret') {
    const fromEnv = saved?.secret_set === true && saved.secret_store === 'env';
    if (secretKind(draft) === 'key') {
      return (
        <KeyField
          id={id}
          help={secretHelp(field, draft, saved, secretRemoved, t)}
          value={draft.secret}
          problem={problem}
          disabled={fromEnv}
          onChange={(secret) => {
            onChange({ secret });
          }}
        />
      );
    }
    return (
      <TextField
        id={id}
        label={t('connections.secretLabel', { kind: secretKind(draft) })}
        help={secretHelp(field, draft, saved, secretRemoved, t)}
        value={draft.secret}
        problem={problem}
        type="password"
        disabled={fromEnv}
        onChange={(secret) => {
          onChange({ secret });
        }}
      />
    );
  }
  return (
    <TextField
      id={id}
      label={field.label}
      help={field.help}
      value={draft.values[field.name] ?? ''}
      problem={problem}
      mono={field.type === 'url' || field.type === 'path'}
      onChange={set}
    />
  );
}

// A whole number with its unit, for example "History [ 3 ] months before this month".
function NumberField({ id, field, value, problem, onChange }: { id: string; field: ConnectorField; value: string; problem: string | undefined; onChange: (value: string) => void }) {
  const t = useT();
  const unit = t('connections.unit', { field: field.name });
  return (
    <div className={styles.field}>
      <label htmlFor={id}>{field.label}</label>
      <div className={styles.numberLine}>
        <input
          id={id}
          className={cx('input', styles.number)}
          type="text"
          inputMode="numeric"
          value={value}
          aria-invalid={problem !== undefined}
          aria-describedby={unit === '' ? describedBy(id, problem) : `${id}-unit ${describedBy(id, problem)}`}
          onChange={(event) => {
            onChange(event.target.value);
          }}
        />
        {unit === '' ? null : (
          <span id={`${id}-unit`} className={styles.unit}>
            {unit}
          </span>
        )}
      </div>
      <FieldNotes id={id} help={field.help} problem={problem} />
    </div>
  );
}

interface KeyFieldProps {
  id: string;
  help: string;
  value: string;
  problem: string | undefined;
  disabled: boolean;
  onChange: (value: string) => void;
}

// The JSON key of a Google service account. The user pastes the key or drops its file. The file stays in the browser,
// and only its text goes to the secret store (section 13.5.10).
function KeyField({ id, help, value, problem, disabled, onChange }: KeyFieldProps) {
  const t = useT();
  const [file, setFile] = useState<string>();
  const [readError, setReadError] = useState<unknown>(null);
  const drop = async (dropped: File | undefined) => {
    if (dropped === undefined) return;
    setReadError(null);
    try {
      onChange((await dropped.text()).trim());
      setFile(dropped.name);
    } catch (failure) {
      setReadError(failure);
    }
  };
  return (
    <div
      className={styles.field}
      onDragOver={(event) => {
        if (!disabled) event.preventDefault();
      }}
      onDrop={(event) => {
        if (disabled) return;
        event.preventDefault();
        void drop(event.dataTransfer.files[0]);
      }}
    >
      <TextField
        id={id}
        label={t('connections.secretLabel', { kind: 'key' })}
        help={file === undefined ? `${help} ${t('connections.keyDrop')}` : t('connections.keyRead', { file })}
        value={value}
        problem={problem}
        type="password"
        disabled={disabled}
        onChange={(secret) => {
          setFile(undefined);
          onChange(secret);
        }}
      />
      {readError === null ? null : <ProblemNote error={readError} />}
    </div>
  );
}

// Where the secret is, or that the address needs a new one (section 13.5.10). A new secret goes to the secret store.
function secretHelp(field: ConnectorField, draft: ConnectionDraft, saved: Connection | undefined, removed: boolean, t: Translate): string {
  const kind = secretKind(draft);
  const fresh = field.help === '' ? t('connections.secretNew', { kind }) : field.help;
  if (draft.secret !== '') return fresh;
  if (removed || secretGoesAway(saved, draft)) return t('connections.secretAdd', { kind });
  if (saved?.secret_set !== true) return fresh;
  return t('connections.secretStore', { store: saved.secret_store, kind, variable: saved.secret_env ?? '' });
}

interface ScheduleFieldProps {
  id: string;
  connector: Connector;
  draft: ConnectionDraft;
  problem: string | undefined;
  onChange: (patch: Partial<ConnectionDraft>) => void;
}

function ScheduleField({ id, connector, draft, problem, onChange }: ScheduleFieldProps) {
  const t = useT();
  const manualDocker = connector.id === 'docker' && draft.intervalHours === 0;
  return (
    <div className={styles.field}>
      <label htmlFor={id}>{t('connections.interval')}</label>
      <select
        id={id}
        className="select"
        value={String(draft.intervalHours)}
        aria-invalid={problem !== undefined}
        aria-describedby={describedBy(id, problem)}
        onChange={(event) => {
          onChange({ intervalHours: Number.parseInt(event.target.value, 10) });
        }}
      >
        {scheduleChoices(connector, draft.intervalHours).map((hours) => (
          <option key={hours} value={String(hours)}>
            {scheduleText(hours, t)}
          </option>
        ))}
      </select>
      <FieldNotes
        id={id}
        help={t(manualDocker ? 'connections.dockerManualHelp' : draft.intervalHours === 0 ? 'connections.intervalManualHelp' : 'connections.intervalHelp')}
        problem={problem}
      />
    </div>
  );
}

interface QueriesFieldProps {
  id: string;
  // The name of the field, which starts the problem key of each query part.
  name: string;
  connector: Connector;
  queries: readonly PrometheusQuery[];
  open: boolean;
  problems: DraftProblems;
  onToggle: (open: boolean) => void;
  // A change to the fields of a query.
  onChange: (queries: PrometheusQuery[]) => void;
  // A new list: a query added or removed, or the default queries.
  onReplace: (queries: PrometheusQuery[]) => void;
}

// The Prometheus queries start closed, with their labels in the summary (section 13.5.10).
function QueriesField({ id, name, connector, queries, open, problems, onToggle, onChange, onReplace }: QueriesFieldProps) {
  const t = useT();
  const problem = problems[name];
  const full = queries.length >= MAX_QUERIES;
  const labels = queries.map((query) => query.label.trim()).filter((label) => label !== '');
  const set = (index: number, patch: Partial<PrometheusQuery>) => {
    onChange(queries.map((query, at) => (at === index ? { ...query, ...patch } : query)));
  };
  // The removed query takes its Remove button away, so the focus goes to the next query, else to "Add query".
  const remove = (index: number) => {
    flushSync(() => {
      onReplace(queries.filter((_, at) => at !== index));
    });
    document.getElementById(index < queries.length - 1 ? `${id}-${String(index)}-remove` : `${id}-add`)?.focus();
  };
  return (
    <div className={styles.field}>
      <details
        className={styles.queries}
        open={open}
        onToggle={(event) => {
          onToggle(event.currentTarget.open);
        }}
      >
        <summary id={id} aria-invalid={problem !== undefined} aria-describedby={problem === undefined ? undefined : `${id}-error`}>
          {labels.length === 0 ? t('connections.queriesNone') : t('connections.queriesSummary', { labels: labels.join(', ') })}
        </summary>
        <div className={styles.queryList}>
          {queries.map((query, index) => (
            <QueryFields
              // The queries have no ID. The position names a query, as in the errors of the server ("Query 2").
              key={index}
              id={`${id}-${String(index)}`}
              number={index + 1}
              query={query}
              problem={(part) => problems[queryPartKey(name, index, part)]}
              onChange={(patch) => {
                set(index, patch);
              }}
              onRemove={() => {
                remove(index);
              }}
            />
          ))}
          <div className="actions">
            <button
              id={`${id}-add`}
              type="button"
              className="button"
              aria-disabled={full}
              aria-describedby={full ? `${id}-limit` : undefined}
              onClick={() => {
                if (!full) onReplace([...queries, { label: '', metric: METRIC_NAMES[0] ?? '', expression: '', alias_label: '' }]);
              }}
            >
              {t('connections.addQuery')}
            </button>
            <button
              type="button"
              className="link-button"
              onClick={() => {
                onReplace(defaultQueries(connector));
              }}
            >
              {t('connections.resetQueries')}
            </button>
          </div>
          {full ? (
            <p id={`${id}-limit`} className="small-note">
              {t('connections.queriesLimit', { max: MAX_QUERIES })}
            </p>
          ) : null}
        </div>
      </details>
      {problem === undefined ? null : (
        <p id={`${id}-error`} className="field-error">
          {problem}
        </p>
      )}
    </div>
  );
}

interface QueryFieldsProps {
  id: string;
  number: number;
  query: PrometheusQuery;
  problem: (part: QueryPart) => string | undefined;
  onChange: (patch: Partial<PrometheusQuery>) => void;
  onRemove: () => void;
}

function QueryFields({ id, number, query, problem, onChange, onRemove }: QueryFieldsProps) {
  const t = useT();
  const metrics = METRIC_NAMES.includes(query.metric) ? METRIC_NAMES : [...METRIC_NAMES, query.metric];
  const field = (part: QueryPart) => `${id}-${part}`;
  const metricProblem = problem('metric');
  const expressionProblem = problem('expression');
  return (
    <fieldset className={styles.query}>
      <legend className={styles.queryLegend}>
        <span>{t('connections.query', { number })}</span>
        <button id={`${id}-remove`} type="button" className="link-button" aria-label={t('connections.removeQueryLabel', { number })} onClick={onRemove}>
          {t('connections.removeQuery')}
        </button>
      </legend>
      <TextField
        id={field('label')}
        label={t('connections.query.label')}
        help={t('connections.query.labelHelp')}
        value={query.label}
        problem={problem('label')}
        onChange={(label) => {
          onChange({ label });
        }}
      />
      <div className={styles.field}>
        <label htmlFor={field('metric')}>{t('connections.query.metric')}</label>
        <select
          id={field('metric')}
          className="select mono"
          value={query.metric}
          aria-invalid={metricProblem !== undefined}
          aria-describedby={describedBy(field('metric'), metricProblem)}
          onChange={(event) => {
            onChange({ metric: event.target.value });
          }}
        >
          {metrics.map((name) => (
            <option key={name} value={name}>
              {name}
            </option>
          ))}
        </select>
        <FieldNotes
          id={field('metric')}
          help={t(COUNT_METRICS.includes(query.metric) ? 'connections.query.countHelp' : 'connections.query.metricHelp')}
          problem={metricProblem}
        />
      </div>
      <div className={styles.field}>
        <label htmlFor={field('expression')}>{t('connections.query.expression')}</label>
        <textarea
          id={field('expression')}
          className={cx('input mono', styles.expression)}
          rows={3}
          spellCheck={false}
          value={query.expression}
          aria-invalid={expressionProblem !== undefined}
          aria-describedby={describedBy(field('expression'), expressionProblem)}
          onChange={(event) => {
            onChange({ expression: event.target.value });
          }}
        />
        <FieldNotes id={field('expression')} help={t('connections.query.expressionHelp', { max: MAX_EXPRESSION })} problem={expressionProblem} />
      </div>
      <TextField
        id={field('alias_label')}
        label={t('connections.query.alias')}
        help={t('connections.query.aliasHelp')}
        value={query.alias_label}
        problem={problem('alias_label')}
        mono
        onChange={(alias) => {
          onChange({ alias_label: alias });
        }}
      />
    </fieldset>
  );
}

interface ConnectorChoicesProps {
  name: string;
  connectors: readonly Connector[];
  chosen: Connector;
  // A stored connection keeps its connector.
  locked: boolean;
  firstControl: Ref<HTMLInputElement> | undefined;
  onChoose: (connector: Connector) => void;
}

// One choice for each connector. With billing connectors, the choices are in the groups "Billing data" and "Usage
// data". A quick start ends the billing group, with the label "Quick start" (section 13.5.10).
function ConnectorChoices({ name, connectors, chosen, locked, firstControl, onChoose }: ConnectorChoicesProps) {
  const t = useT();
  const choice = (item: Connector) => (
    <label key={item.id} className={cx(styles.choice, item.group !== 'usage' && styles.billingChoice)}>
      <input
        ref={item.id === chosen.id ? firstControl : undefined}
        type="radio"
        name={name}
        checked={item.id === chosen.id}
        disabled={!item.available || locked}
        onChange={() => {
          onChoose(item);
        }}
      />
      <span className={styles.choiceName}>
        <bdi>{item.name}</bdi>
        {item.group === 'quick_start' ? <span className={styles.quickStartLabel}>{t('connections.quickStart')}</span> : null}
      </span>
      <span className={cx('small-note', styles.choiceText)}>
        <bdi>{item.available ? item.description : (item.reason ?? t('connections.needsLocal'))}</bdi>
      </span>
    </label>
  );
  const billing = connectors.filter((item) => item.group === 'billing' || item.group === 'quick_start');
  const programs = connectors.filter((item) => item.group === 'program');
  const usage = connectors.filter((item) => !billing.includes(item) && !programs.includes(item));
  // An enabled program shows in a third group, "Programs".
  const programGroup =
    programs.length === 0 ? null : (
      <fieldset className={styles.fieldset}>
        <legend>{t('connections.group.program')}</legend>
        {programs.map(choice)}
      </fieldset>
    );
  if (billing.length === 0) {
    return (
      <>
        <fieldset className={styles.fieldset}>
          <legend>{t('connections.what')}</legend>
          {usage.map(choice)}
        </fieldset>
        {programGroup}
      </>
    );
  }
  return (
    <>
      <fieldset className={styles.fieldset}>
        <legend>{t('connections.group.billing')}</legend>
        {inGroupOrder(billing).map(choice)}
      </fieldset>
      <fieldset className={styles.fieldset}>
        <legend>{t('connections.group.usage')}</legend>
        {usage.map(choice)}
      </fieldset>
      {programGroup}
    </>
  );
}

// What a quick start gives and what it costs (section 13.5.10). Only Cost Explorer bills its requests.
function QuickStartNote({ connector }: { connector: Connector }) {
  const t = useT();
  return (
    <p className={styles.quickStartNote}>
      {t('connections.quickStartText')}
      {connector.id === 'aws_cost_api' ? ` ${t('connections.quickStartCost')}` : ''}
    </p>
  );
}

// The read permissions in plain words, before the first save, and the policy file on request (section 13.5.10).
function Permissions({ connector }: { connector: Connector }) {
  const t = useT();
  const announce = useAnnounce();
  const [open, setOpen] = useState(false);
  const policyId = useId();
  const program = connector.group === 'program';
  const policy = useQuery({
    queryKey: [...keys.connectors, connector.id, 'policy'],
    queryFn: () => api.connectorPolicy(connector.id),
    enabled: open,
  });
  const [copyError, setCopyError] = useState<unknown>(null);
  const copy = async (text: string) => {
    setCopyError(null);
    try {
      await navigator.clipboard.writeText(text);
      announce(t('connections.copied'));
    } catch (failure) {
      setCopyError(failure);
    }
  };
  return (
    <section className={styles.permissions} aria-labelledby={`${policyId}-heading`}>
      <h3 id={`${policyId}-heading`} className={styles.subheading}>
        {t(program ? 'plugins.programReads' : 'connections.reads')}
      </h3>
      <ul className={styles.permissionList}>
        {connector.permissions.map((permission) => (
          <li key={permission}>
            <bdi>{permission}</bdi>
          </li>
        ))}
      </ul>
      {/* The tool cannot see the requests of a program, so a program has no policy and no blocked requests. */}
      {program ? null : (
        <p>
          {t('connections.blocks')}{' '}
          <button
            type="button"
            className="link-button"
            aria-expanded={open}
            aria-controls={policyId}
            onClick={() => {
              setOpen(!open);
            }}
          >
            {t(open ? 'connections.hidePolicy' : 'connections.showPolicy')}
          </button>
        </p>
      )}
      {open ? (
        <div id={policyId} className={styles.policy}>
          <QueryStatus query={policy} />
          {policy.data === undefined ? null : (
            <>
              <pre className={styles.policyText} tabIndex={0} aria-label={t('connections.policyLabel', { file: policy.data.file })}>
                {policy.data.text}
              </pre>
              <div>
                <button type="button" className="button" onClick={() => void copy(policy.data.text)}>
                  {t('connections.copy')}
                </button>
              </div>
            </>
          )}
          {copyError === null ? null : <ProblemNote error={copyError} />}
        </div>
      ) : null}
    </section>
  );
}
