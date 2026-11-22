import { useState } from 'react';
import { ApiError } from '../../api/client.ts';
import { useConnection, useConnectionFetches, useConnectors } from '../../api/queries.ts';
import type { Connection, ConnectorGroup, FetchImport, FetchRun } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { cx } from '../../components/cx.ts';
import { useScreenTitle } from '../../components/AppShellPage.ts';
import { JOB_STATUS_LABELS } from '../../components/jobText.ts';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { TableFrame } from '../../components/TableFrame.tsx';
import { useFocusAfterChange } from '../../components/useFocusAfterChange.ts';
import { useFormat } from '../../format/useFormat.ts';
import { useT } from '../../i18n/t.ts';
import { usePathname } from '../../state/url.ts';
import { useConnectionFetch } from '../../state/useConnectionFetch.ts';
import {
  connectionEditHref,
  connectionSettingsHref,
  connectorNameOf,
  fetchDays,
  fetchMonths,
  groupOf,
  monthDay,
  monthRanges,
  monthsText,
  rowsText,
  scheduleText,
} from './connectionText.ts';
import styles from './Data.module.css';

const PAGE_PATH = /^\/data\/connections\/([^/]+)$/;
const PAGE_SIZE = 20;

// The connection page answers "What did this connection fetch, and did it work?" (section 13.5.9).
export function ConnectionScreen() {
  const t = useT();
  const match = PAGE_PATH.exec(usePathname());
  const id = match?.[1] === undefined ? undefined : decodeURIComponent(match[1]);
  const connection = useConnection(id);
  // The type of the connector decides the words of the page, so the page waits for it. Thus the text does not change.
  const connectors = useConnectors();
  useScreenTitle(connection.data?.name);
  if (connection.error instanceof ApiError && connection.error.status === 404) return <ConnectionNotFound />;
  return (
    <div className="page">
      <AppLink href="/data">{t('importDetail.back')}</AppLink>
      {connection.data === undefined || connectors.isPending ? (
        connection.isPending || connectors.isPending ? (
          <PageSkeleton />
        ) : (
          <QueryStatus query={connection} />
        )
      ) : (
        <ConnectionView connection={connection.data} />
      )}
    </div>
  );
}

function ConnectionNotFound() {
  const t = useT();
  useScreenTitle(t('connection.notFound'));
  return (
    <div className="page">
      <h1 className="screen-title">{t('connection.notFound')}</h1>
      <p>{t('connection.notFoundText')}</p>
      <p>
        <AppLink href="/data">{t('importDetail.openData')}</AppLink>
      </p>
    </div>
  );
}

function ConnectionView({ connection }: { connection: Connection }) {
  const t = useT();
  const fetch = useConnectionFetch(connection);
  const connectors = useConnectors();
  const group = groupOf(connectors.data?.connectors, connection.connector);
  const [limit, setLimit] = useState(PAGE_SIZE);
  const fetches = useConnectionFetches(connection.id, limit);
  const rows = fetches.data?.fetches ?? [];
  // "Show more" goes away after the last page, so the focus goes to the first new row.
  const focusAfterMore = useFocusAfterChange(rows.length);
  const showMore = () => {
    const first = rows.length;
    setLimit(limit + PAGE_SIZE);
    focusAfterMore(() => document.querySelectorAll<HTMLElement>('[data-fetch-row]')[first]);
  };
  return (
    <>
      <div className="section-header">
        <h1 className="screen-title">{connection.name}</h1>
        {connection.available ? (
          <button
            type="button"
            className={cx('button button-primary', styles.fetchPrimary)}
            aria-disabled={fetch.fetching}
            onClick={() => {
              if (!fetch.fetching) void fetch.start();
            }}
          >
            {t(fetch.fetching ? 'connections.fetching' : 'connections.fetchNow')}
          </button>
        ) : null}
      </div>
      <SummaryLine connection={connection} />
      {/* The link is above the table, so "Show more" and the arrival of the rows do not move it. */}
      <p>
        <AppLink href={connectionEditHref(connection.id)}>{t('connection.editInSettings')}</AppLink>
      </p>
      {fetch.error === null ? null : <ProblemNote error={fetch.error} />}
      <section className="section" aria-label={t('table.fetches')}>
        {fetches.isPending ? <FetchesSkeleton /> : <QueryStatus query={fetches} />}
        {/* The name line of a connection that is not ready already has the link. */}
        {fetches.data !== undefined && rows.length === 0 ? (
          <p>
            {t('connection.noFetches')}
            {connection.available && !connection.ready ? null : (
              <>
                {' '}
                <AppLink href={connectionSettingsHref(connection.id)}>{t('connections.testInSettings')}</AppLink>
              </>
            )}
          </p>
        ) : null}
        {rows.length === 0 ? null : <FetchTable rows={rows} group={group} />}
        {/* A full page means that more fetches can exist. */}
        {rows.length >= limit ? (
          <div>
            <button
              type="button"
              className="button"
              aria-disabled={fetches.isFetching}
              onClick={() => {
                if (!fetches.isFetching) showMore();
              }}
            >
              {t('connection.showMore')}
            </button>
          </div>
        ) : null}
      </section>
    </>
  );
}

// "Prometheus at 127.0.0.1:9090. Every 24 hours. Next fetch Nov 8 at 10:00." A billing connection also says what it
// watches: "AWS billing export at s3://my-billing/billing/ccd-focus. Watches July to October 2026. Every 24 hours."
function SummaryLine({ connection }: { connection: Connection }) {
  const t = useT();
  const format = useFormat();
  const connectors = useConnectors();
  const connectorName = connectorNameOf(connection, connectors.data?.connectors, t);
  const watched = connection.watched_months ?? [];
  const next = connection.next_fetch_at;
  const values = { connector: connectorName, target: connection.target, schedule: scheduleText(connection.interval_hours, t) };
  return (
    <p className={styles.connectionLine}>
      {groupOf(connectors.data?.connectors, connection.connector) === 'usage' || watched.length === 0
        ? t(connection.target === '' ? 'connection.lineNoPlace' : 'connection.line', values)
        : t('connection.watches', { ...values, months: format.list(monthRanges(watched).map((range) => monthsText(range, t, format))) })}
      {next === undefined || connection.interval_hours === 0 || !connection.ready
        ? null
        : ` ${t('connection.nextFetch', { date: format.instantDay(next), time: format.time(next) })}`}
      {connection.available ? null : ` ${connection.reason ?? t('connections.needsLocal')}`}
      {/* The schedule fetches only a ready connection, so the line says how to make it ready, as the Data screen does. */}
      {!connection.available || connection.ready ? null : (
        <>
          {' '}
          {t(connection.tested_at === undefined ? 'connections.notTested' : 'connections.testFailed')}{' '}
          <AppLink href={connectionSettingsHref(connection.id)}>{t('connections.testInSettings')}</AppLink>.
        </>
      )}
    </p>
  );
}

function FetchTable({ rows, group }: { rows: readonly FetchRun[]; group: ConnectorGroup }) {
  const t = useT();
  return (
    <TableFrame label={t('table.fetches')}>
      <table className={cx('ledger stack-table', styles.fetchTable)}>
        <thead>
          <tr>
            <th scope="col">{t('connection.table.started')}</th>
            <th scope="col">{t('connection.table.result')}</th>
            <th scope="col">{t('connection.table.period')}</th>
            <th scope="col">{t('connection.table.imports')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <FetchRow key={row.id} row={row} group={group} />
          ))}
        </tbody>
      </table>
    </TableFrame>
  );
}

// The period of a billing fetch is its watched months (section 13.5.9).
function FetchRow({ row, group }: { row: FetchRun; group: ConnectorGroup }) {
  const t = useT();
  const format = useFormat();
  const period =
    row.period_from === undefined || row.period_to === undefined || row.status !== 'succeeded'
      ? '–'
      : group === 'usage'
        ? format.period(fetchDays(row.period_from, row.period_to))
        : monthsText(fetchMonths(row.period_from, row.period_to), t, format);
  return (
    <tr>
      <th scope="row" className={styles.fileCell} tabIndex={-1} data-fetch-row="">
        {format.instant(row.started_at)}
      </th>
      <td data-label={t('connection.table.result')}>
        <FetchRunResult row={row} quickStart={group === 'quick_start'} />
      </td>
      <td data-label={t('connection.table.period')}>{period}</td>
      <td data-label={t('connection.table.imports')}>
        {row.imports.length === 0 ? (
          '–'
        ) : (
          <span className={styles.importLinks}>
            {row.imports.map((item) => (
              <FetchImportLink key={item.id} item={item} />
            ))}
          </span>
        )}
      </td>
    </tr>
  );
}

// The import of a billing month names its month, for example "September 2026". The cleanup of earlier versions deletes
// an import of a month, so it has no link (section 5.12.2).
function FetchImportLink({ item }: { item: FetchImport }) {
  const t = useT();
  const format = useFormat();
  const name = item.month === undefined ? t('mapping.kind.value', { kind: item.kind }) : format.monthYear(monthDay(item.month));
  if (item.month !== undefined && item.state === 'deleted') {
    return (
      <span>
        {name} <span className="small-note">{t('connection.replacedByFetch')}</span>
      </span>
    );
  }
  return <AppLink href={`/data/imports/${encodeURIComponent(item.id)}`}>{name}</AppLink>;
}

const OLD_NO_NEW_DATA_NOTE = 'No new data.';

// The rows of a fetch, its error with the fix, or its state while it runs. The notes and the problem lines of each
// import follow the result (section 5.9.3).
function FetchRunResult({ row, quickStart }: { row: FetchRun; quickStart: boolean }) {
  const t = useT();
  const format = useFormat();
  // Fetches of an earlier version have the note "No new data.", and the result line already shows it.
  const notes = [...row.notes.filter((note) => note !== OLD_NO_NEW_DATA_NOTE), ...row.imports.flatMap((item) => item.problems)];
  let result: string;
  if (row.status === 'failed') result = t('connection.failed', { detail: row.error?.detail ?? '' });
  else if (row.status === 'succeeded') result = rowsText(row.rows, t, format, quickStart) ?? t('connections.noNewData');
  else result = t(JOB_STATUS_LABELS[row.status]);
  return (
    <span className={styles.result}>
      <span className={styles.resultLine}>{result}</span>
      {row.status === 'failed' && row.error?.fix !== undefined ? <span className={styles.resultLine}>{row.error.fix}</span> : null}
      {/* Two imports can have the same problem line, so the text is not a key. The list of a fetch does not change. */}
      {notes.map((note, index) => (
        <span key={index} className={cx('small-note', styles.resultLine)}>
          {format.serverText(note)}
        </span>
      ))}
    </span>
  );
}

// The name line and the table while the connection loads, so that the table does not move when the data arrives.
function PageSkeleton() {
  const t = useT();
  return (
    <>
      <div className={styles.skeletonTitle} aria-hidden="true" />
      <p>
        <span className="sr-only">{t('common.loading')}</span>
        <span className={styles.skeletonLine} aria-hidden="true" />
      </p>
      <section className="section" aria-hidden="true">
        <FetchesSkeleton />
      </section>
    </>
  );
}

const SKELETON_ROWS = 3;

// Gray rows in the form of the table of fetches.
function FetchesSkeleton() {
  return (
    <ul className={styles.skeletonRows} aria-hidden="true">
      {Array.from({ length: SKELETON_ROWS }, (_, index) => (
        <li key={index}>
          <div className={styles.skeletonText} />
          <div className={styles.skeletonWide} />
        </li>
      ))}
    </ul>
  );
}
