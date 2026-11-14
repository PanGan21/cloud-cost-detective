import { useConnections, useConnectors } from '../../api/queries.ts';
import type { Connection, ConnectorGroup } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { cx } from '../../components/cx.ts';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { TableFrame } from '../../components/TableFrame.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { useT } from '../../i18n/t.ts';
import { useConnectionFetch } from '../../state/useConnectionFetch.ts';
import { useNow } from '../../state/useNow.ts';
import { connectionHref, connectionSettingsHref, groupOf, lastFetchText, nextFetchText, shortPlace, sortedConnections } from './connectionText.ts';
import styles from './Data.module.css';

// The connections with the result of their last fetch (section 13.5.9). "Import a file" stays the primary action of the
// screen, so "Fetch now" is a text button.
export function ConnectionsSection() {
  const t = useT();
  const connections = useConnections();
  const connectors = useConnectors();
  const list = sortedConnections(connections.data?.connections ?? []);
  return (
    <section className="section" aria-labelledby="connections-heading">
      <h2 id="connections-heading" className="section-heading">
        {t('connections.title')}
      </h2>
      <QueryStatus query={connections} />
      {connections.data !== undefined && list.length === 0 ? (
        <p>
          {t('connections.empty')} <AppLink href="/settings#connections">{t('connections.add')}</AppLink>
        </p>
      ) : null}
      {list.length === 0 ? null : (
        <TableFrame label={t('table.connections')}>
          <table className="ledger stack-table">
            <thead>
              <tr>
                <th scope="col">{t('connections.table.name')}</th>
                <th scope="col">{t('connections.table.place')}</th>
                <th scope="col">{t('connections.table.lastFetch')}</th>
                <th scope="col">
                  <span className="sr-only">{t('connections.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.map((connection) => (
                <ConnectionRow key={connection.id} connection={connection} group={groupOf(connectors.data?.connectors, connection.connector)} />
              ))}
            </tbody>
          </table>
        </TableFrame>
      )}
    </section>
  );
}

function ConnectionRow({ connection, group }: { connection: Connection; group: ConnectorGroup }) {
  const t = useT();
  const fetch = useConnectionFetch(connection);
  const billing = group !== 'usage';
  return (
    <tr>
      <th scope="row" className={styles.nameCell}>
        <AppLink href={connectionHref(connection.id)} className="quiet-link" data-nav-row="">
          {connection.name}
        </AppLink>
      </th>
      <td data-label={t('connections.table.place')} className={cx('mono', styles.placeCell)} title={billing ? connection.target : undefined}>
        {billing ? shortPlace(connection.target) : connection.target}
      </td>
      <td data-label={t('connections.table.lastFetch')}>
        {/* One box, so that a stacked row on a phone keeps the result and the next fetch under each other. */}
        <div>
          <FetchResult connection={connection} quickStart={group === 'quick_start'} fetching={fetch.fetching} message={fetch.message} />
          {fetch.error === null ? null : <ProblemNote error={fetch.error} />}
        </div>
      </td>
      <td>
        {/* A connection that is not ready can fetch too. Its error then says what to fix (section 5.9.2). */}
        {connection.available ? (
          <button
            type="button"
            className={cx('link-button', styles.fetchButton)}
            aria-disabled={fetch.fetching}
            aria-label={t(fetch.fetching ? 'connections.fetchingLabel' : 'connections.fetchNowLabel', { name: connection.name })}
            onClick={() => {
              if (!fetch.fetching) void fetch.start();
            }}
          >
            {t(fetch.fetching ? 'connections.fetching' : 'connections.fetchNow')}
          </button>
        ) : null}
      </td>
    </tr>
  );
}

// The last fetch, the fetch that runs now, or what the user must do first. A connection that is not ready says how to
// make it ready, so that the schedule fetches it.
function FetchResult({
  connection,
  quickStart,
  fetching,
  message,
}: {
  connection: Connection;
  quickStart: boolean;
  fetching: boolean;
  message: string | undefined;
}) {
  const t = useT();
  const format = useFormat();
  const now = useNow();
  if (!connection.available) return <span>{connection.reason ?? t('connections.needsLocal')}</span>;
  if (fetching) return <span>{message ?? t('job.status.running')}</span>;
  if (!connection.ready) {
    // A "Fetch now" of a connection that is not ready can fail, so its error shows under the status.
    const failed = connection.last_fetch?.status === 'failed' ? connection.last_fetch : undefined;
    return (
      <>
        <span>
          {t(connection.tested_at === undefined ? 'connections.notTested' : 'connections.testFailed')}{' '}
          <AppLink href={connectionSettingsHref(connection.id)}>{t('connections.testInSettings')}</AppLink>.
        </span>
        {failed === undefined ? null : <span className={cx('small-note', styles.nextFetch)}>{lastFetchText(failed, now, t, format, quickStart)}</span>}
      </>
    );
  }
  const next = nextFetchText(connection, now, t, format);
  return (
    <>
      <span>{lastFetchText(connection.last_fetch, now, t, format, quickStart)}</span>
      {next === undefined ? null : <span className={cx('small-note', styles.nextFetch)}>{next}</span>}
    </>
  );
}
