import type { Connection, Connector, ConnectorGroup, FetchRun } from '../../api/types.ts';
import type { Formatters } from '../../format/useFormat.ts';
import type { Translate } from '../../i18n/t.ts';

export function connectionHref(connectionId: string): string {
  return `/data/connections/${encodeURIComponent(connectionId)}`;
}

// The row of the connection in Settings. The address scrolls to it and puts focus on its "Test".
export function connectionSettingsHref(connectionId: string): string {
  return `/settings#${connectionAnchor(connectionId)}`;
}

// The Edit button of the connection in Settings. The address scrolls to its row and puts focus on it.
export function connectionEditHref(connectionId: string): string {
  return `/settings#${connectionEditAnchor(connectionId)}`;
}

export function connectionAnchor(connectionId: string): string {
  return `connection-${connectionId}`;
}

export function connectionEditAnchor(connectionId: string): string {
  return `${connectionAnchor(connectionId)}-edit`;
}

// The ID of a program starts with "custom." and ends with the name of its plugin (section 5.11.1).
const PROGRAM_PREFIX = 'custom.';

// The plugin of a program connection, or undefined for a built-in connector.
export function programPluginOf(connectorId: string): string | undefined {
  return connectorId.startsWith(PROGRAM_PREFIX) ? connectorId.slice(PROGRAM_PREFIX.length) : undefined;
}

// The name of the connector of a connection. The server gives it in connector_name. A program that is off is not in
// the connector list, so without connector_name its connection shows the name of its plugin.
export function connectorNameOf(connection: Connection, connectors: readonly Connector[] | undefined, t: Translate): string {
  const name = connection.connector_name || connectors?.find((item) => item.id === connection.connector)?.name;
  if (name !== undefined) return name;
  const plugin = programPluginOf(connection.connector);
  return plugin === undefined ? connection.connector : t('settings.rulePlugin', { name: plugin });
}

// The group of the connector of a connection. A connector that the server does not describe counts as usage data.
export function groupOf(connectors: readonly Connector[] | undefined, connectorId: string): ConnectorGroup {
  return connectors?.find((item) => item.id === connectorId)?.group ?? 'usage';
}

// "86,400 samples", or "13,440 samples and 840 cost records" for a fetch that wrote two kinds. A quick start counts
// daily totals, for example "2,340 daily totals" (section 13.5.9). Undefined for no rows.
export function rowsText(rows: Record<string, number> | undefined, t: Translate, format: Formatters, quickStart = false): string | undefined {
  const parts = Object.entries(rows ?? {})
    .filter(([, count]) => count > 0)
    .map(([kind, count]) => t('connections.rows', { kind: quickStart && kind === 'billing' ? 'totals' : kind, count }));
  return parts.length === 0 ? undefined : format.list(parts);
}

// The UTC days of the period [from, to) of a fetch. Samples have UTC days (section 5.1.8), and the end is not in the
// period, so a period that ends at midnight ends on the day before.
export function fetchDays(from: string, to: string): { from: string; to: string } {
  const first = new Date(from).toISOString().slice(0, 10);
  const last = new Date(Math.max(new Date(from).getTime(), new Date(to).getTime() - 1)).toISOString().slice(0, 10);
  return { from: first, to: last };
}

const MINUTE_MS = 60_000;

// The result of the last fetch, for example "Fetched 2 hours ago: 86,400 samples" (section 13.5.9).
export function lastFetchText(fetch: FetchRun | undefined, now: number, t: Translate, format: Formatters, quickStart = false): string {
  if (fetch === undefined) return t('connections.noFetches');
  const at = fetch.finished_at ?? fetch.started_at;
  const ago = now - new Date(at).getTime() < MINUTE_MS ? t('connections.justNow') : format.ago(at, now);
  if (fetch.status === 'failed') return t('connections.failed', { ago, error: fetch.error?.detail ?? '' });
  if (fetch.status === 'cancelled') return t('connections.cancelled', { ago });
  const rows = rowsText(fetch.rows, t, format, quickStart);
  return rows === undefined ? t('connections.fetchedNoData', { ago }) : t('connections.fetched', { ago, rows });
}

const DAY_MS = 86_400_000;

export interface MonthRange {
  // The first days of the oldest and the newest month, for example "2026-07-01".
  from: string;
  to: string;
}

function monthStart(year: number, month: number): string {
  return new Date(Date.UTC(year, month, 1)).toISOString().slice(0, 10);
}

// The months of the period [from, to) of a billing fetch, which starts on the first day of the oldest month and ends on
// the first day of the month after the newest month (section 5.12.3).
export function fetchMonths(from: string, to: string): MonthRange {
  const last = new Date(Math.max(new Date(from).getTime(), new Date(to).getTime() - 1));
  return { from: new Date(from).toISOString().slice(0, 10), to: monthStart(last.getUTCFullYear(), last.getUTCMonth()) };
}

// "September 2026", "July to October 2026", or "November 2025 to February 2026".
export function monthsText(range: MonthRange, t: Translate, format: Formatters): string {
  if (range.from === range.to) return format.monthYear(range.from);
  const sameYear = range.from.slice(0, 4) === range.to.slice(0, 4);
  return t('connection.monthRange', { from: sameYear ? format.month(range.from) : format.monthYear(range.from), to: format.monthYear(range.to) });
}

// The first day of a month of the API, for example "2026-09" gives "2026-09-01".
export function monthDay(month: string): string {
  return `${month}-01`;
}

function nextMonth(day: string): string {
  const date = new Date(`${day}T00:00:00Z`);
  return monthStart(date.getUTCFullYear(), date.getUTCMonth() + 1);
}

// The ranges of consecutive months, for example ["2026-08", "2026-09", "2026-11"] gives August to September and November.
export function monthRanges(months: readonly string[]): MonthRange[] {
  const ranges: MonthRange[] = [];
  for (const day of [...months].sort().map(monthDay)) {
    const last = ranges.at(-1);
    if (last !== undefined && nextMonth(last.to) === day) last.to = day;
    else ranges.push({ from: day, to: day });
  }
  return ranges;
}

const MAX_PLACE = 36;

// A long place of a billing connection is cut with "…" (section 13.5.9). The page of the connection shows all of it.
export function shortPlace(target: string): string {
  return target.length <= MAX_PLACE ? target : `${target.slice(0, MAX_PLACE - 1)}…`;
}

// "Next fetch at 14:00" on the same day, else "Next fetch Nov 8 at 10:00".
export function nextFetchText(connection: Connection, now: number, t: Translate, format: Formatters): string | undefined {
  const next = connection.next_fetch_at;
  if (next === undefined || connection.interval_hours === 0) return undefined;
  const sameDay = format.instantDay(next) === format.instantDay(new Date(now).toISOString()) && new Date(next).getTime() - now < DAY_MS;
  return sameDay
    ? t('connections.nextFetchToday', { time: format.time(next) })
    : t('connections.nextFetch', { date: format.instantDay(next), time: format.time(next) });
}

export function scheduleText(hours: number, t: Translate): string {
  return t('connections.schedule', { hours });
}

// "Passed Nov 7", "Failed Nov 7", or "Not tested".
export function testStateText(connection: Connection, t: Translate, format: Formatters): string {
  if (connection.tested_at === undefined) return t('connections.testState', { state: 'none' });
  return t('connections.testState', { state: connection.ready ? 'passed' : 'failed', date: format.instantDay(connection.tested_at) });
}

// The connections sorted by name, with no difference between capitals and small letters (section 13.5.9).
export function sortedConnections(list: readonly Connection[]): Connection[] {
  const compare = new Intl.Collator(undefined, { sensitivity: 'base', numeric: true }).compare;
  return [...list].sort((a, b) => compare(a.name, b.name));
}
