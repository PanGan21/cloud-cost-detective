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
const MAX_QUERIES = 20;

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

// The draft of a new connection with the defaults of the connector, or of a stored connection.
export function draftOf(connector: Connector, connections: readonly Connection[], connection?: Connection): ConnectionDraft {
  const values: Record<string, string> = {};
  let queries: PrometheusQuery[] = [];
  for (const field of connector.fields) {
    const value = connection === undefined ? field.default : connection.config[field.name];
    if (field.type === 'queries') queries = queriesOf(value);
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

// A field shows only when it applies: the user name for a password, and the secret for a password or a token.
export function fieldShows(field: ConnectorField, draft: ConnectionDraft): boolean {
  const auth = draft.values.auth;
  if (auth === undefined) return true;
  if (field.name === 'username') return auth === 'basic';
  if (field.type === 'secret') return auth === 'basic' || auth === 'bearer';
  return true;
}

export function secretKind(draft: ConnectionDraft): 'password' | 'token' {
  return draft.values.auth === 'bearer' ? 'token' : 'password';
}

// The server deletes the stored secret when the address or the kind of the secret changes (section 5.9.2).
export function secretGoesAway(connection: Connection | undefined, draft: ConnectionDraft): boolean {
  if (connection === undefined || !connection.secret_set || connection.secret_store === 'env') return false;
  const savedUrl = textOf(connection.config.url);
  const savedAuth = textOf(connection.config.auth);
  const authChanged = savedAuth !== draft.values.auth && savedAuth !== 'none' && draft.values.auth !== 'none';
  return savedUrl !== (draft.values.url ?? '') || authChanged;
}

function listOf(text: string): string[] {
  return text
    .split(/[,;]/)
    .map((item) => item.trim())
    .filter((item) => item !== '');
}

export function requestOf(connector: Connector, draft: ConnectionDraft): ConnectionCreate {
  const config: Record<string, unknown> = {};
  for (const field of connector.fields) {
    if (field.type === 'secret') continue;
    if (field.type === 'queries') config[field.name] = draft.queries.map((query) => ({ ...query, expression: query.expression.trim() }));
    else if (field.type === 'list') config[field.name] = listOf(draft.values[field.name] ?? '');
    else config[field.name] = (draft.values[field.name] ?? '').trim();
  }
  return {
    connector: connector.id,
    name: draft.name.trim(),
    interval_hours: draft.intervalHours,
    config,
  };
}

// The checks that the panel can make before a save. The server checks the rest, for example the address rules.
export function problemsOf(connector: Connector, draft: ConnectionDraft): Partial<Record<string, { id: MessageId; number?: number }>> {
  const problems: Partial<Record<string, { id: MessageId; number?: number }>> = {};
  const name = draft.name.trim();
  if (name === '' || name.length > MAX_NAME) problems.name = { id: 'connections.error.name' };
  for (const field of connector.fields) {
    if (!fieldShows(field, draft)) continue;
    if (field.type === 'queries') {
      if (draft.queries.length === 0 || draft.queries.length > MAX_QUERIES) problems[field.name] = { id: 'connections.error.queries' };
      const incomplete = draft.queries.findIndex((query) => [query.label, query.metric, query.expression, query.alias_label].some((part) => part.trim() === ''));
      if (incomplete >= 0) problems[field.name] = { id: 'connections.error.query', number: incomplete + 1 };
    } else if (field.required && field.type !== 'secret' && (draft.values[field.name] ?? '').trim() === '') {
      problems[field.name] = { id: 'connections.error.required' };
    }
  }
  return problems;
}

// The field of a server error, for example "body.config.url" gives "url", and "body.config.queries[1].label" gives
// "queries". The text names the field and the rule, never the value (section 8.2). An error of a field that does not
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
    const field = /^(?:body\.)?(?:config\.)?([a-z_]+)/.exec(item.location ?? '')?.[1];
    if (field === undefined || item.message === undefined || !shownFields.includes(field)) return undefined;
    problems[field] ??= item.message;
  }
  return problems;
}
