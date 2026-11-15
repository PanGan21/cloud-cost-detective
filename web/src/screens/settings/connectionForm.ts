import { ApiError } from '../../api/client.ts';
import type { Connection, ConnectionCreate, Connector, ConnectorField, PrometheusQuery } from '../../api/types.ts';
import type { MessageId } from '../../i18n/messages.ts';

// The values of the panel as the user types them. A list field is text with commas, as in the CLI.
export interface ConnectionDraft {
  name: string;
  intervalHours: number;
  values: Record<string, string>;
  queries: PrometheusQuery[];
  secret: string;
}

// The problems of the fields, by field name. "name", "interval_hours", and the names of the connector fields.
export type DraftProblems = Partial<Record<string, string>>;

const SCHEDULE_HOURS = [1, 6, 24];
const MAX_NAME = 64;
const HOUR_MS = 3_600_000;
export const MAX_QUERIES = 20;
export const MAX_EXPRESSION = 4000;

// The parts of a query in the order of the panel.
export const QUERY_PARTS = ['label', 'metric', 'expression', 'alias_label'] as const;
export type QueryPart = (typeof QUERY_PARTS)[number];

// The problem key of one part of a query, for example "queries-1-label" for the label of query 2.
export function queryPartKey(field: string, index: number, part: QueryPart): string {
  return `${field}-${String(index)}-${part}`;
}

// The problems without those of the queries. A new list of queries moves the positions, so the old problems no longer apply.
export function withoutQueryProblems(problems: DraftProblems, field: string): DraftProblems {
  return Object.fromEntries(Object.entries(problems).filter(([key]) => key !== field && !key.startsWith(`${field}-`)));
}

// The problems without those of the values that a change gives a new value. The user works on these fields, so their
// old errors no longer apply.
export function withoutChanged(problems: DraftProblems, connector: Connector, draft: ConnectionDraft, patch: Partial<ConnectionDraft>): DraftProblems {
  const changed = new Set<string>();
  if (patch.name !== undefined && patch.name !== draft.name) changed.add('name');
  if (patch.intervalHours !== undefined && patch.intervalHours !== draft.intervalHours) changed.add('interval_hours');
  for (const [name, value] of Object.entries(patch.values ?? {})) {
    if (value !== draft.values[name]) changed.add(name);
  }
  for (const field of connector.fields) {
    if (field.type === 'secret' && patch.secret !== undefined && patch.secret !== draft.secret) changed.add(field.name);
    if (field.type !== 'queries' || patch.queries === undefined) continue;
    patch.queries.forEach((query, index) => {
      for (const part of QUERY_PARTS) {
        if (query[part] !== draft.queries[index]?.[part]) changed.add(queryPartKey(field.name, index, part));
      }
    });
  }
  return Object.fromEntries(Object.entries(problems).filter(([key]) => !changed.has(key)));
}

export const METRIC_NAMES = [
  'cpu_utilization_pct',
  'memory_utilization_pct',
  'gpu_utilization_pct',
  'storage_used_bytes',
  'log_ingested_bytes',
  'inference_requests',
  'inference_tokens',
  'k8s_cpu_request_cores',
  'k8s_cpu_usage_cores',
  'k8s_memory_request_bytes',
  'k8s_memory_usage_bytes',
];

// A count metric needs increase(...), so that each sample counts the events of one step (section 5.9.6).
export const COUNT_METRICS = ['log_ingested_bytes', 'inference_requests', 'inference_tokens'];

// The schedule choices (section 13.5.10). Docker allows at most 2 hours, so it has only "Every hour". A value from the
// CLI that is not on the list shows as an extra choice. "Only when you run it" (0) is always the last choice.
export function scheduleChoices(connector: Connector, current: number): number[] {
  const choices = SCHEDULE_HOURS.filter((hours) => hours <= connector.max_interval_hours);
  if (current !== 0 && !choices.includes(current)) choices.push(current);
  return [...choices.sort((a, b) => a - b), 0];
}

// "Prometheus", or "Prometheus 2" when a connection has that name. The comparison ignores case, as on the server.
export function defaultName(connector: Connector, connections: readonly Connection[]): string {
  const taken = new Set(connections.map((connection) => connection.name.toLowerCase()));
  if (!taken.has(connector.name.toLowerCase())) return connector.name;
  let number = 2;
  while (taken.has(`${connector.name} ${String(number)}`.toLowerCase())) number += 1;
  return `${connector.name} ${String(number)}`;
}

function textOf(value: unknown): string {
  if (Array.isArray(value)) return value.map(String).join(', ');
  return typeof value === 'string' || typeof value === 'number' ? String(value) : '';
}

function queriesOf(value: unknown): PrometheusQuery[] {
  return Array.isArray(value) ? value.map((query: PrometheusQuery) => ({ ...query })) : [];
}

export function defaultQueries(connector: Connector): PrometheusQuery[] {
  return queriesOf(connector.fields.find((field) => field.type === 'queries')?.default);
}

// True for a sign-in value that this server cannot use, because it reads files of this computer (section 5.12.4).
export function authOff(connector: Connector, value: string, local: boolean): boolean {
  return !local && connector.local_auth.includes(value);
}

// The sign-in of a new connection. A server that does not bind to 127.0.0.1 gets the first value with a stored secret.
function defaultAuth(connector: Connector, field: ConnectorField, local: boolean): string {
  const value = textOf(field.default);
  if (!authOff(connector, value, local)) return value;
  return (field.options ?? []).find((option) => !authOff(connector, option, local)) ?? value;
}

// The draft of a new connection with the defaults of the connector, or of a stored connection.
export function draftOf(connector: Connector, connections: readonly Connection[], connection?: Connection, local = true): ConnectionDraft {
  const values: Record<string, string> = {};
  let queries: PrometheusQuery[] = [];
  for (const field of connector.fields) {
    const value = connection === undefined ? field.default : connection.config[field.name];
    if (field.type === 'queries') queries = queriesOf(value);
    else if (connection === undefined && field.name === 'auth') values[field.name] = defaultAuth(connector, field, local);
    else if (field.type !== 'secret') values[field.name] = textOf(value);
  }
  return {
    name: connection?.name ?? defaultName(connector, connections),
    intervalHours: connection?.interval_hours ?? connector.default_interval_hours,
    values,
    queries,
    secret: '',
  };
}

// The sign-in values that need a stored secret.
const SECRET_AUTH = ['basic', 'bearer', 'access_key', 'sas', 'key'];

// A field shows only when it applies. A field with "when" shows only for the values that it names, for example the
// profile for "AWS profile on this computer". Else the user name shows for a password, and the secret for a sign-in
// with a secret.
export function fieldShows(field: ConnectorField, draft: ConnectionDraft): boolean {
  if (field.when !== undefined) return Object.entries(field.when).every(([name, values]) => values.includes(draft.values[name] ?? ''));
  const auth = draft.values.auth;
  if (auth === undefined) return true;
  if (field.name === 'username') return auth === 'basic';
  if (field.type === 'secret') return SECRET_AUTH.includes(auth);
  return true;
}

export type SecretKind = 'password' | 'token' | 'access_key' | 'sas' | 'key';

export function secretKind(draft: ConnectionDraft): SecretKind {
  const auth = draft.values.auth;
  if (auth === 'bearer') return 'token';
  if (auth === 'access_key' || auth === 'sas' || auth === 'key') return auth;
  return 'password';
}

// A billing connection keeps its secret only for these values (section 5.12.4, rule 8).
const SECRET_OWNERS = ['access_key_id', 'account', 'container'];

// The server deletes the stored secret when the address or the kind of the secret changes (section 5.9.2). For a
// billing connection, a change of the access key ID, the storage account, or the container also deletes it.
export function secretGoesAway(connection: Connection | undefined, draft: ConnectionDraft): boolean {
  if (connection === undefined || !connection.secret_set || connection.secret_store === 'env') return false;
  const savedUrl = textOf(connection.config.url);
  const savedAuth = textOf(connection.config.auth);
  const authChanged = savedAuth !== draft.values.auth && savedAuth !== 'none' && draft.values.auth !== 'none';
  const ownerChanged = SECRET_OWNERS.some((name) => textOf(connection.config[name]) !== (draft.values[name] ?? ''));
  return savedUrl !== (draft.values.url ?? '') || authChanged || ownerChanged;
}

function listOf(text: string): string[] {
  return text
    .split(/[,;]/)
    .map((item) => item.trim())
    .filter((item) => item !== '');
}

// When the schedule fetches after a passed test (section 5.9.4): one interval after the start of the last fetch. A
// fetch that failed or that the user cancelled runs again after 1 hour. Undefined for a connection with no fetch,
// because its first fetch starts at once.
export function nextFetchAfterTest(connection: Connection): string | undefined {
  const last = connection.last_fetch;
  if (last === undefined) return undefined;
  const hours = last.status === 'failed' || last.status === 'cancelled' ? 1 : connection.interval_hours;
  return new Date(new Date(last.started_at).getTime() + hours * HOUR_MS).toISOString();
}

export function requestOf(connector: Connector, draft: ConnectionDraft): ConnectionCreate {
  const config: Record<string, unknown> = {};
  for (const field of connector.fields) {
    if (field.type === 'secret') continue;
    if (field.type === 'queries') config[field.name] = draft.queries.map((query) => ({ ...query, expression: query.expression.trim() }));
    else if (field.type === 'list') config[field.name] = listOf(draft.values[field.name] ?? '');
    else if (field.type === 'number') config[field.name] = Number.parseInt((draft.values[field.name] ?? '').trim(), 10);
    else config[field.name] = (draft.values[field.name] ?? '').trim();
  }
  return {
    connector: connector.id,
    name: draft.name.trim(),
    interval_hours: draft.intervalHours,
    config,
  };
}

export interface FieldProblem {
  id: MessageId;
  values?: Record<string, number>;
}

// The checks that the panel can make before a save. The server checks the rest, for example the address rules.
export function problemsOf(connector: Connector, draft: ConnectionDraft): Partial<Record<string, FieldProblem>> {
  const problems: Partial<Record<string, FieldProblem>> = {};
  const name = draft.name.trim();
  if (name === '' || name.length > MAX_NAME) problems.name = { id: 'connections.error.name' };
  for (const field of connector.fields) {
    if (!fieldShows(field, draft)) continue;
    if (field.type === 'queries') {
      if (draft.queries.length === 0 || draft.queries.length > MAX_QUERIES) problems[field.name] = { id: 'connections.error.queries' };
      draft.queries.forEach((query, index) => {
        for (const part of QUERY_PARTS) {
          if (query[part].trim() === '') problems[queryPartKey(field.name, index, part)] = { id: 'connections.error.required' };
        }
      });
    } else if (field.type === 'number') {
      if (!wholeNumberIn(draft.values[field.name] ?? '', field)) problems[field.name] = { id: 'connections.error.number', values: { min: field.min ?? 0, max: field.max ?? 0 } };
    } else if (field.required && field.type !== 'secret' && (draft.values[field.name] ?? '').trim() === '') {
      problems[field.name] = { id: 'connections.error.required' };
    }
  }
  return problems;
}

// A whole number in the range of the field, for example 0 to 36 months of history.
export function wholeNumberIn(text: string, field: ConnectorField): boolean {
  const value = text.trim();
  if (!/^\d+$/.test(value)) return false;
  const number = Number.parseInt(value, 10);
  return number >= (field.min ?? 0) && number <= (field.max ?? Number.MAX_SAFE_INTEGER);
}

// The field of a server error, for example "body.config.url" gives "url", and "body.config.queries[1].label" gives
// "queries-1-label". The text names the field and the rule, never the value (section 8.2). An error of a field that does not
// show, for example "body.config", gives undefined, so that the general error note shows it.
export function serverProblems(error: unknown, shownFields: readonly string[]): DraftProblems | undefined {
  if (!(error instanceof ApiError) || error.problem === undefined) return undefined;
  if (error.problem.type.endsWith('connection-name-taken')) {
    return { name: [error.problem.detail, error.problem.fix].filter((text) => text !== undefined && text !== '').join(' ') };
  }
  const errors = error.problem.errors ?? [];
  if (error.status !== 422 || errors.length === 0) return undefined;
  const problems: DraftProblems = {};
  for (const item of errors) {
    const [, field, index, part] = /^(?:body\.)?(?:config\.)?([a-z_]+)(?:\[(\d+)\]\.([a-z_]+))?/.exec(item.location ?? '') ?? [];
    if (field === undefined || item.message === undefined || !shownFields.includes(field)) return undefined;
    const queryPart = QUERY_PARTS.find((name) => name === part);
    problems[index === undefined || queryPart === undefined ? field : queryPartKey(field, Number.parseInt(index, 10), queryPart)] ??= item.message;
  }
  return problems;
}
