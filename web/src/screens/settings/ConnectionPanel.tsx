import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useId, useRef, useState, type Ref, type SyntheticEvent } from 'react';
import { flushSync } from 'react-dom';
import { api } from '../../api/endpoints.ts';
import { keys } from '../../api/queries.ts';
import type { Connection, ConnectionTest, Connector, ConnectorField, PrometheusQuery } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { describedBy } from '../../components/describedBy.ts';
import { Drawer } from '../../components/Drawer.tsx';
import { FieldNotes } from '../../components/FieldNotes.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { useT, type Translate } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { scheduleText } from '../data/connectionText.ts';
import {
  COUNT_METRICS,
  defaultQueries,
  draftOf,
  fieldShows,
  METRIC_NAMES,
  problemsOf,
  requestOf,
  scheduleChoices,
  secretGoesAway,
  secretKind,
  serverProblems,
  type ConnectionDraft,
  type DraftProblems,
} from './connectionForm.ts';
import { TestLines } from './TestLines.tsx';
import styles from './Settings.module.css';

interface ConnectionPanelProps {
  connectors: readonly Connector[];
  connections: readonly Connection[];
  // The stored connection to change. Undefined adds a connection.
  connection: Connection | undefined;
  // The connector that a new connection starts with, for example from /settings?add=opencost.
  initialConnector: string | undefined;
  onClose: () => void;
}

// The wanted connector, else the first that this server can use.
function firstConnector(connectors: readonly Connector[], wanted: string | undefined): Connector | undefined {
  const usable = connectors.filter((connector) => connector.available);
  return usable.find((connector) => connector.id === wanted) ?? usable[0] ?? connectors[0];
}

// "Add connection" and "Edit" (section 13.5.10). "Save and test connection" saves, stores the secret, and runs the test.
// The fields stay locked during the test, so the result matches the saved values.
export function ConnectionPanel({ connectors, connections, connection, initialConnector, onClose }: ConnectionPanelProps) {
  const t = useT();
  const announce = useAnnounce();
  const client = useQueryClient();
  const baseId = useId();
  const firstControl = useRef<HTMLInputElement>(null);
  const [saved, setSaved] = useState(connection);
  // A stored connection keeps its connector, also when this server cannot use it.
  const [connector, setConnector] = useState(() =>
    connection === undefined ? firstConnector(connectors, initialConnector) : connectors.find((item) => item.id === connection.connector),
  );
  const [draft, setDraft] = useState(() => (connector === undefined ? undefined : draftOf(connector, connections, connection)));
  const [shown, setShown] = useState<DraftProblems>({});
  const [testing, setTesting] = useState(false);
  const [result, setResult] = useState<ConnectionTest>();
  const [outcome, setOutcome] = useState<string>();
  const [secretRemoved, setSecretRemoved] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [queriesOpen, setQueriesOpen] = useState(false);
  if (connector === undefined || draft === undefined) return null;
  const fieldId = (name: string) => `${baseId}-${name}`;

  const choose = (next: Connector) => {
    setConnector(next);
    setDraft(draftOf(next, connections));
    setShown({});
    setResult(undefined);
    setOutcome(undefined);
    setError(null);
  };

  const change = (patch: Partial<ConnectionDraft>) => {
    setDraft({ ...draft, ...patch });
  };

  const focusFirst = (problems: DraftProblems) => {
    const order = ['name', ...connector.fields.map((field) => field.name), 'interval_hours'];
    const first = order.find((name) => problems[name] !== undefined);
    if (first === undefined) return;
    const problem = problems[first];
    if (connector.fields.some((field) => field.name === first && field.type === 'queries')) setQueriesOpen(true);
    document.getElementById(fieldId(first))?.focus();
    if (problem !== undefined) announce(t('settings.notSaved', { problem }));
  };

  const saveAndTest = async () => {
    setTesting(true);
    setError(null);
    setResult(undefined);
    setOutcome(undefined);
    try {
      const { connector: connectorId, ...change } = requestOf(connector, draft);
      let stored = saved === undefined ? await api.createConnection({ connector: connectorId, ...change }) : await api.updateConnection(saved.id, change);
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
      const text = !test.ready
        ? t('connections.savedNotReady')
        : t(stored.interval_hours === 0 ? 'connections.savedTestedManual' : 'connections.savedTested');
      setOutcome(text);
      announce(text);
    } catch (failure) {
      const problems = serverProblems(failure, ['name', 'interval_hours', ...connector.fields.filter((field) => fieldShows(field, draft)).map((field) => field.name)]);
      if (problems === undefined) {
        announce('');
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
      Object.entries(problemsOf(connector, draft)).map(([name, problem]) => [name, problem === undefined ? undefined : t(problem.id, { number: problem.number ?? 0 })]),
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
      initialFocus={firstControl}
    >
      <form className={styles.form} onSubmit={submit} noValidate>
        {/* A disabled fieldset locks every field during the test. The button stays outside it. */}
        <fieldset className={styles.lockSet} disabled={testing}>
          <fieldset className={styles.fieldset}>
            <legend>{t('connections.what')}</legend>
            {connectors.map((item) => (
              <label key={item.id} className={styles.choice}>
                <input
                  ref={item.id === connector.id && saved === undefined ? firstControl : undefined}
                  type="radio"
                  name={`${baseId}-connector`}
                  checked={item.id === connector.id}
                  disabled={!item.available || saved !== undefined}
                  onChange={() => {
                    choose(item);
                  }}
                />
                <span className={styles.choiceName}>{item.name}</span>
                <span className={cx('small-note', styles.choiceText)}>{item.available ? item.description : (item.reason ?? t('connections.needsLocal'))}</span>
              </label>
            ))}
          </fieldset>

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
              queries={draft.queries}
              open={queriesOpen}
              problem={shown[queriesField.name]}
              onToggle={setQueriesOpen}
              onChange={(queries) => {
                change({ queries });
              }}
            />
          )}
        </fieldset>

        <Permissions connector={connector} />

        {error === null ? null : <ProblemNote error={error} />}
        <div className={styles.testRow}>
          <button type="submit" className="button button-primary" aria-disabled={testing}>
            {t(testing ? 'connections.testing' : 'connections.saveAndTest')}
          </button>
          <div role="status" className={styles.connectionResult}>
            {testing ? <p className="small-note">{t('connections.testingNote')}</p> : null}
            {result === undefined ? null : <TestLines checks={result.checks} />}
            {outcome === undefined ? null : <p>{outcome}</p>}
          </div>
        </div>
      </form>
    </Drawer>
  );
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
  saved: Connection | undefined;
  secretRemoved: boolean;
  problem: string | undefined;
  onChange: (patch: Partial<ConnectionDraft>) => void;
}

function ConfigField({ id, field, draft, saved, secretRemoved, problem, onChange }: ConfigFieldProps) {
  const t = useT();
  const set = (value: string) => {
    onChange({ values: { ...draft.values, [field.name]: value } });
  };
  if (field.type === 'select') {
    const value = draft.values[field.name] ?? '';
    const options = field.options ?? [];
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
            <option key={option} value={option}>
              {t('connections.option', { value: option })}
            </option>
          ))}
        </select>
        <FieldNotes id={id} help={field.help} problem={problem} />
      </div>
    );
  }
  if (field.type === 'secret') {
    const fromEnv = saved?.secret_set === true && saved.secret_store === 'env';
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

// Where the secret is, or that the address needs a new one (section 13.5.10).
function secretHelp(field: ConnectorField, draft: ConnectionDraft, saved: Connection | undefined, removed: boolean, t: Translate): string {
  const kind = secretKind(draft);
  if (draft.secret !== '') return field.help;
  if (removed || secretGoesAway(saved, draft)) return t('connections.secretAdd', { kind });
  if (saved?.secret_set !== true) return field.help;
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
  connector: Connector;
  queries: readonly PrometheusQuery[];
  open: boolean;
  problem: string | undefined;
  onToggle: (open: boolean) => void;
  onChange: (queries: PrometheusQuery[]) => void;
}

// The Prometheus queries start closed, with their labels in the summary (section 13.5.10).
function QueriesField({ id, connector, queries, open, problem, onToggle, onChange }: QueriesFieldProps) {
  const t = useT();
  const labels = queries.map((query) => query.label.trim()).filter((label) => label !== '');
  const set = (index: number, patch: Partial<PrometheusQuery>) => {
    onChange(queries.map((query, at) => (at === index ? { ...query, ...patch } : query)));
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
              onChange={(patch) => {
                set(index, patch);
              }}
              onRemove={() => {
                onChange(queries.filter((_, at) => at !== index));
              }}
            />
          ))}
          <div className="actions">
            <button
              type="button"
              className="button"
              onClick={() => {
                onChange([...queries, { label: '', metric: METRIC_NAMES[0] ?? '', expression: '', alias_label: '' }]);
              }}
            >
              {t('connections.addQuery')}
            </button>
            <button
              type="button"
              className="link-button"
              onClick={() => {
                onChange(defaultQueries(connector));
              }}
            >
              {t('connections.resetQueries')}
            </button>
          </div>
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

function QueryFields({ id, number, query, onChange, onRemove }: { id: string; number: number; query: PrometheusQuery; onChange: (patch: Partial<PrometheusQuery>) => void; onRemove: () => void }) {
  const t = useT();
  const metrics = METRIC_NAMES.includes(query.metric) ? METRIC_NAMES : [...METRIC_NAMES, query.metric];
  const field = (part: keyof PrometheusQuery) => `${id}-${part}`;
  return (
    <fieldset className={styles.query}>
      <legend className={styles.queryLegend}>
        <span>{t('connections.query', { number })}</span>
        <button type="button" className="link-button" aria-label={t('connections.removeQueryLabel', { number })} onClick={onRemove}>
          {t('connections.removeQuery')}
        </button>
      </legend>
      <TextField
        id={field('label')}
        label={t('connections.query.label')}
        help={t('connections.query.labelHelp')}
        value={query.label}
        problem={undefined}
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
          aria-describedby={`${field('metric')}-help`}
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
          problem={undefined}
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
          aria-describedby={`${field('expression')}-help`}
          onChange={(event) => {
            onChange({ expression: event.target.value });
          }}
        />
        <FieldNotes id={field('expression')} help={t('connections.query.expressionHelp')} problem={undefined} />
      </div>
      <TextField
        id={field('alias_label')}
        label={t('connections.query.alias')}
        help={t('connections.query.aliasHelp')}
        value={query.alias_label}
        problem={undefined}
        mono
        onChange={(alias) => {
          onChange({ alias_label: alias });
        }}
      />
    </fieldset>
  );
}

// The read permissions in plain words, before the first save, and the policy file on request (section 13.5.10).
function Permissions({ connector }: { connector: Connector }) {
  const t = useT();
  const announce = useAnnounce();
  const [open, setOpen] = useState(false);
  const policyId = useId();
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
        {t('connections.reads')}
      </h3>
      <ul className={styles.permissionList}>
        {connector.permissions.map((permission) => (
          <li key={permission}>{permission}</li>
        ))}
      </ul>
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
      {open ? (
        <div id={policyId} className={styles.policy}>
          <QueryStatus query={policy} />
          {policy.data === undefined ? null : (
            <>
              <pre className={cx('mono', styles.policyText)} tabIndex={0} aria-label={t('connections.policyLabel', { file: policy.data.file })}>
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
