import type { Connection, FetchRun } from '../../api/types.ts';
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

// "86,400 samples", or "13,440 samples and 840 cost records" for a fetch that wrote two kinds. Undefined for no rows.
export function rowsText(rows: Record<string, number> | undefined, t: Translate, format: Formatters): string | undefined {
  const parts = Object.entries(rows ?? {})
    .filter(([, count]) => count > 0)
    .map(([kind, count]) => t('connections.rows', { kind, count }));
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
export function lastFetchText(fetch: FetchRun | undefined, now: number, t: Translate, format: Formatters): string {
  if (fetch === undefined) return t('connections.noFetches');
  const at = fetch.finished_at ?? fetch.started_at;
  const ago = now - new Date(at).getTime() < MINUTE_MS ? t('connections.justNow') : format.ago(at, now);
  if (fetch.status === 'failed') return t('connections.failed', { ago, error: fetch.error?.detail ?? '' });
  if (fetch.status === 'cancelled') return t('connections.cancelled', { ago });
  const rows = rowsText(fetch.rows, t, format);
  return rows === undefined ? t('connections.fetchedNoData', { ago }) : t('connections.fetched', { ago, rows });
}

const DAY_MS = 86_400_000;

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
