import { useQueryClient } from '@tanstack/react-query';
import { Fragment, useEffect, useState, type ReactNode } from 'react';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { keys, useConnections, useConnectors, useImport, useJob, useMappings, useRefreshData } from '../../api/queries.ts';
import type { ConnectorGroup, CostKind, ImportDetail, Job, SourcePartition } from '../../api/types.ts';
import { Amount } from '../../components/Amount.tsx';
import { AppLink } from '../../components/AppLink.tsx';
import { cx } from '../../components/cx.ts';
import { Dialog } from '../../components/Dialog.tsx';
import { jobText } from '../../components/jobText.ts';
import { JobErrorNote, ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { ProgressBar } from '../../components/ProgressBar.tsx';
import { monthOf } from '../../format/dates.ts';
import { useFormat, type Formatters } from '../../format/useFormat.ts';
import { Msg } from '../../i18n/Msg.tsx';
import { useT, type Translate } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { DEFAULT_EXPLORE_QUERY, exploreSearch } from '../../state/exploreQuery.ts';
import { periodToken } from '../../state/periods.ts';
import { href, useGo, usePathname } from '../../state/url.ts';
import styles from './Data.module.css';
import { connectionHref, groupOf } from './connectionText.ts';
import { IMPORT_EVENT_LABELS, IMPORT_STATE_LABELS, partitionName, UNFINISHED, WITHOUT_RECORDS } from './importLabels.ts';
import { ProblemList } from './ProblemList.tsx';
import { TableFrame } from '../../components/TableFrame.tsx';

const DETAIL_PATH = /^\/data\/imports\/([^/]+)$/;

export function ImportDetailScreen() {
  const match = DETAIL_PATH.exec(usePathname());
  const id = match?.[1] === undefined ? undefined : decodeURIComponent(match[1]);
  const detail = useImport(id);
  if (detail.error instanceof ApiError && detail.error.status === 404) return <ImportNotFound />;
  return (
    <div className="page">
      <BackLink detail={detail.data} />
      <QueryStatus query={detail} />
      {detail.data === undefined ? null : <ImportDetailView detail={detail.data} />}
    </div>
  );
}

// An import of a connection goes back to the page of its connection, which lists its fetches.
function BackLink({ detail }: { detail: ImportDetail | undefined }) {
  const t = useT();
  if (detail?.connection_id === undefined || detail.connection_name === undefined) return <AppLink href="/data">{t('importDetail.back')}</AppLink>;
  return <AppLink href={connectionHref(detail.connection_id)}>{t('importDetail.backTo', { name: detail.connection_name })}</AppLink>;
}

function ImportNotFound() {
  const t = useT();
  return (
    <div className="page">
      <h1 className="screen-title">{t('importDetail.notFound')}</h1>
      <p>{t('importDetail.notFoundText')}</p>
      <p>
        <AppLink href="/data">{t('importDetail.openData')}</AppLink>
      </p>
    </div>
  );
}

function ImportDetailView({ detail }: { detail: ImportDetail }) {
  const t = useT();
  const format = useFormat();
  const mappings = useMappings();
  const client = useQueryClient();
  const go = useGo();
  const announce = useAnnounce();
  const [confirming, setConfirming] = useState(false);
  const [deleteJobId, setDeleteJobId] = useState<string>();
  const [deleteError, setDeleteError] = useState<unknown>(null);
  const profile = mappings.data?.profiles.find((item) => item.id === detail.mapping_profile_id);
  const month = useBillingMonth(detail);
  const title = detail.source_name;
  const replaced = replacedList(detail, format, t);
  const errors = (detail.validation?.problems ?? []).filter((problem) => problem.level === 'error');
  // A cancelled, failed, or deleted import wrote nothing that stays, so it has no counts and nothing to explore.
  const wroteNothing = WITHOUT_RECORDS.includes(detail.state);
  const kind = detail.kind;
  // An import of a billing fetch holds one month.
  const months = [...new Set(detail.partitions.map((partition) => partition.billing_period_start))];
  const fetchMonth = detail.connection_id !== undefined && months.length === 1 ? months[0] : undefined;

  // An unfinished import has written nothing, so its deletion is a cancel and needs no confirmation.
  const discard = async () => {
    setDeleteError(null);
    try {
      client.setQueryData(keys.import(detail.id), await api.cancelImport(detail.id));
      void client.invalidateQueries({ queryKey: keys.imports });
      announce(t('delete.done', { name: title }));
      go('/data', { replace: true });
    } catch (error) {
      setDeleteError(error);
    }
  };

  const remove = async () => {
    setConfirming(false);
    setDeleteError(null);
    try {
      setDeleteJobId((await api.deleteImport(detail.id)).job.id);
    } catch (error) {
      setDeleteError(error);
    }
  };

  return (
    <>
      <div className="section-header">
        <h1 className={cx('screen-title', styles.fileTitle)}>{title}</h1>
        <div className="actions">
          {UNFINISHED.includes(detail.state) ? (
            <>
              <AppLink href={href('/import', { id: detail.id })} className="button button-primary">
                {t('importDetail.continue')}
              </AppLink>
              <button type="button" className="button" onClick={() => void discard()}>
                {t('importDetail.delete')}
              </button>
            </>
          ) : null}
          {detail.state === 'committed' && deleteJobId === undefined ? (
            <button
              type="button"
              className="button"
              onClick={() => {
                setConfirming(true);
              }}
            >
              {t('importDetail.delete')}
            </button>
          ) : null}
        </div>
      </div>
      <p>{t(detail.replaced ? 'import.state.replaced' : IMPORT_STATE_LABELS[detail.state])}</p>
      {deleteError === null ? null : <ProblemNote error={deleteError} />}
      {deleteJobId === undefined ? null : <DeleteProgress jobId={deleteJobId} name={title} />}

      <dl className={styles.facts}>
        <dt>{t('importDetail.files')}</dt>
        <dd>
          {detail.files.map((file) => (
            <div key={file.sha256 + file.name}>
              <span className="mono">{file.name}</span>{' '}
              <span className="small-note">
                {t('importDetail.fileSize', { size: format.count(file.size_bytes) })}
                {file.archived ? '' : ` ${t('importDetail.notArchived')}`}
              </span>
            </div>
          ))}
        </dd>
        <dt>{t('importDetail.fingerprint')}</dt>
        <dd className="mono">{detail.fingerprint}</dd>
        {detail.connection_id === undefined ? (
          <>
            <dt>{t('importDetail.profile')}</dt>
            <dd>{profile?.name ?? t('importDetail.noProfile')}</dd>
          </>
        ) : (
          <>
            <dt>{t('importDetail.source')}</dt>
            <dd>
              <ConnectionSource
                connectionId={detail.connection_id}
                name={detail.connection_name}
                fetchStartedAt={detail.fetch_started_at}
                month={month === undefined ? undefined : { month: month.month, profile: profile?.name ?? detail.mapping_profile_id ?? '' }}
              />
            </dd>
          </>
        )}
        <dt>{t('importDetail.timeZone')}</dt>
        <dd>{detail.source_time_zone ?? '–'}</dd>
        <dt>{detail.state === 'committed' || detail.state === 'deleted' ? t('importDetail.imported') : t('importDetail.started')}</dt>
        <dd>{format.instant(detail.created_at)}</dd>
        <dt>{t('importDetail.periodKind', { kind })}</dt>
        <dd>
          {detail.charge_period === undefined || wroteNothing ? (
            '–'
          ) : detail.state !== 'committed' || kind !== 'billing' ? (
            format.period(detail.charge_period)
          ) : (
            <>
              {format.period(detail.charge_period)}{' '}
              <AppLink
                href={href(
                  '/explore',
                  exploreSearch({ ...DEFAULT_EXPLORE_QUERY, period: periodToken(detail.charge_period), compare: 'none' }),
                )}
              >
                {t('importDetail.explore')}
              </AppLink>
            </>
          )}
        </dd>
        {kind === 'billing' ? (
          <>
            <dt>{t('importDetail.currencies')}</dt>
            <dd>{detail.currencies.length === 0 ? '–' : format.list(detail.currencies)}</dd>
          </>
        ) : null}
        {wroteNothing ? null : (
          <>
            <dt>{t('importDetail.counts')}</dt>
            <dd>
              {kind === 'billing'
                ? t('importDetail.countsText', {
                    records: detail.record_count,
                    fresh: detail.rows_new,
                    duplicate: detail.rows_duplicate,
                    conflict: detail.rows_conflict,
                    rejected: detail.rows_rejected,
                  })
                : detail.state !== 'committed'
                  ? // Before the commit, the import has no samples or records yet, only rows that are ready.
                    t('review.ready', { kind, count: detail.rows_new })
                  : t('importDetail.countsKind', {
                      kind,
                      records: detail.record_count,
                      fresh: detail.rows_new,
                      duplicate: detail.rows_duplicate,
                      rejected: detail.rows_rejected,
                    })}
            </dd>
          </>
        )}
        {(detail.metric_counts ?? []).length === 0 ? null : (
          <>
            <dt>{t('importDetail.metricCounts')}</dt>
            <dd>
              {/* Two columns: the metric name and its samples, with the numbers aligned to the right. */}
              <ul className={styles.metricCounts}>
                {(detail.metric_counts ?? []).map((item) => (
                  <li key={item.metric_name}>
                    <span className="mono">{item.metric_name}</span>
                    <span>{t('importDetail.samples', { count: item.samples })}</span>
                  </li>
                ))}
              </ul>
            </dd>
          </>
        )}
        {kind === 'billing' || detail.unlinked_aliases === undefined ? null : (
          <>
            <dt>{t('importDetail.unlinked')}</dt>
            <dd>
              {t('importDetail.unlinkedText', { count: detail.unlinked_aliases })}
              {detail.unlinked_aliases > 0 ? (
                <>
                  {' '}
                  <AppLink href="/data/resources">{t('flow.matchResources')}</AppLink>
                </>
              ) : null}
            </dd>
          </>
        )}
        {detail.totals.length === 0 ? null : (
          <>
            <dt>{t('importDetail.totals')}</dt>
            <dd>
              {detail.totals.map((total) => (
                <div key={`${total.currency}:${total.cost_kind}`}>
                  <Amount money={total.amount} kind={total.cost_kind} />
                </div>
              ))}
            </dd>
          </>
        )}
      </dl>

      {detail.partitions.length === 0 || wroteNothing ? null : <Partitions partitions={detail.partitions} />}

      {detail.superseded_records > 0 ? (
        <section className="section">
          <h2 className="section-heading">{t('importDetail.superseded')}</h2>
          <p className="text-block">{t('importDetail.supersededText', { count: detail.superseded_records })}</p>
          {replaced === undefined ? null : <p>{replaced}</p>}
        </section>
      ) : null}

      {detail.state === 'committed' && (detail.replaced_by ?? []).length > 0 ? (
        <section className="section">
          <h2 className="section-heading">{t('importDetail.replacedBy')}</h2>
          {(detail.replaced_by ?? []).map((replacement) => (
            <p key={replacement.import_id} className="text-block">
              <Msg
                id="importDetail.replacedByText"
                values={{
                  count: replacement.records,
                  name: (
                    <AppLink href={`/data/imports/${encodeURIComponent(replacement.import_id)}`} className="mono">
                      {replacement.source_name}
                    </AppLink>
                  ),
                }}
              />
            </p>
          ))}
        </section>
      ) : null}

      {detail.rows_rejected > 0 || errors.length > 0 ? (
        <section className="section">
          <h2 className="section-heading">{t('importDetail.rejected')}</h2>
          <ProblemList
            importId={detail.id}
            kind={kind}
            problems={errors}
            rejected={detail.rows_rejected}
            month={fetchMonth === undefined ? undefined : format.monthYear(fetchMonth)}
          />
        </section>
      ) : null}

      <section className="section">
        <h2 className="section-heading">{t('importDetail.history')}</h2>
        <ol className={styles.events}>
          {detail.events.map((event) => (
            <li key={`${event.at}:${event.to_state}`}>
              {/* A received event after another state is a change of the file type, and its note says so. */}
              {format.instant(event.at)}{' '}
              {event.to_state === 'received' && event.from_state !== undefined && event.note !== undefined
                ? event.note
                : t(IMPORT_EVENT_LABELS[event.to_state])}
              {/* Only a failure note tells the user something that the label does not. */}
              {event.to_state === 'failed' && event.note !== undefined ? ` ${event.note}` : ''}
            </li>
          ))}
        </ol>
      </section>

      {confirming ? (
        <DeleteDialog
          detail={detail}
          month={month}
          onCancel={() => {
            setConfirming(false);
          }}
          onConfirm={() => void remove()}
        />
      ) : null}
    </>
  );
}

function Partitions({ partitions }: { partitions: SourcePartition[] }) {
  const t = useT();
  const format = useFormat();
  return (
    <section className="section">
      <h2 className="section-heading">{t('importDetail.partitions')}</h2>
      <TableFrame label={t('importDetail.partitions')}>
        <table className="ledger stack-table">
          <thead>
            <tr>
              <th scope="col">{t('importDetail.partition.provider')}</th>
              <th scope="col">{t('importDetail.partition.account')}</th>
              <th scope="col">{t('importDetail.partition.month')}</th>
              <th scope="col" className="number">
                {t('importDetail.partition.new')}
              </th>
              <th scope="col" className="number">
                {t('importDetail.partition.duplicate')}
              </th>
              <th scope="col" className="number">
                {t('importDetail.partition.conflict')}
              </th>
              <th scope="col">{t('importDetail.partition.replaced')}</th>
            </tr>
          </thead>
          <tbody>
            {partitions.map((partition) => (
              <tr key={`${partition.provider}:${partition.billing_account_id}:${partition.billing_period_start}`}>
                <td data-label={t('importDetail.partition.provider')}>{partition.provider}</td>
                <td data-label={t('importDetail.partition.account')}>
                  <span className="mono">{partition.billing_account_id}</span>
                </td>
                <td data-label={t('importDetail.partition.month')}>{format.monthYear(partition.billing_period_start)}</td>
                <td className="number" data-label={t('importDetail.partition.new')}>
                  {format.count(partition.rows_new)}
                </td>
                <td className="number" data-label={t('importDetail.partition.duplicate')}>
                  {format.count(partition.rows_duplicate)}
                </td>
                <td className="number" data-label={t('importDetail.partition.conflict')}>
                  {format.count(partition.rows_conflict)}
                </td>
                <td data-label={t('importDetail.partition.replaced')}>
                  <ReplacedCell partition={partition} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableFrame>
    </section>
  );
}

// "Yes" when this import replaced the partition, or the later imports that replaced it.
function ReplacedCell({ partition }: { partition: SourcePartition }) {
  const t = useT();
  const later = partition.replaced_by ?? [];
  if (later.length > 0) {
    const names = later.map((replacement) => (
      <AppLink key={replacement.import_id} href={`/data/imports/${encodeURIComponent(replacement.import_id)}`} className="mono">
        {replacement.source_name}
      </AppLink>
    ));
    return <Msg id="importDetail.partition.replacedBy" values={{ names: <ListOf items={names} /> }} />;
  }
  return partition.replaced ? t('common.yes') : '–';
}

// The billing month of an import of a billing connection or a quick start, for example "2026-09-01". Each such import
// holds one month (section 5.12.2). Undefined for other imports, and when the connection is deleted.
function useBillingMonth(detail: ImportDetail): { month: string; group: ConnectorGroup } | undefined {
  const connections = useConnections();
  const connectors = useConnectors();
  const connector = connections.data?.connections.find((item) => item.id === detail.connection_id)?.connector;
  const group = connector === undefined ? 'usage' : groupOf(connectors.data?.connectors, connector);
  const months = [...new Set(detail.partitions.map((partition) => partition.billing_period_start))];
  return group === 'usage' || months.length !== 1 || months[0] === undefined ? undefined : { month: months[0], group };
}

interface ConnectionSourceProps {
  connectionId: string;
  name: string | undefined;
  fetchStartedAt: string | undefined;
  // The month and the profile of a billing import.
  month: { month: string; profile: string } | undefined;
}

// "From the connection Prometheus, fetch of Nov 7 at 10:00" (section 13.5.9). A billing import also names its month and
// its profile: "From the connection AWS billing, fetch of Nov 14 at 10:00. September 2026, Generic FOCUS." The name opens
// the page of the connection, which lists its fetches. After the permanent delete of the connection, the import has no
// connection name.
function ConnectionSource({ connectionId, name, fetchStartedAt, month }: ConnectionSourceProps) {
  const t = useT();
  const format = useFormat();
  if (name === undefined) return <>{t('importDetail.fromDeletedConnection')}</>;
  const link = <AppLink href={connectionHref(connectionId)}>{name}</AppLink>;
  if (fetchStartedAt === undefined) return <Msg id="importDetail.fromConnection" values={{ name: link }} />;
  const values = { name: link, date: format.instantDay(fetchStartedAt), time: format.time(fetchStartedAt) };
  if (month === undefined) return <Msg id="importDetail.fromConnectionFetch" values={values} />;
  return <Msg id="importDetail.fromBillingFetch" values={{ ...values, month: format.monthYear(month.month), profile: month.profile }} />;
}

// The only confirmation dialog in the tool, because a deletion changes totals (section 13.5.9).
interface DeleteDialogProps {
  detail: ImportDetail;
  // The month of an import of a billing connection or a quick start. The state of the connection keeps it (section 5.12.2).
  month: { month: string; group: ConnectorGroup } | undefined;
  onCancel: () => void;
  onConfirm: () => void;
}

function DeleteDialog({ detail, month, onCancel, onConfirm }: DeleteDialogProps) {
  const t = useT();
  const format = useFormat();
  const period = detail.charge_period;
  const periodName = period === undefined ? '' : period.to <= monthOf(period.from).to ? format.month(period.from) : format.period(period);
  const replaced = replacedList(detail, format, t);
  const totals = detail.totals.map((total) => <Amount key={`${total.currency}:${total.cost_kind}`} money={total.amount} kind={total.cost_kind} />);
  const kind = detail.kind;
  const changes = (detail.delete_change ?? []).map((change) => (
    <Amount key={`${change.currency}:${change.cost_kind}`} money={change.amount} kind={change.cost_kind} signed />
  ));
  return (
    <Dialog
      title={t('delete.title', { name: detail.source_name })}
      onClose={onCancel}
      actions={
        <>
          <button type="button" className="button" onClick={onCancel}>
            {t('common.cancel')}
          </button>
          <button type="button" className="button button-primary" onClick={onConfirm}>
            {t('delete.confirm')}
          </button>
        </>
      }
    >
      <p>
        {kind !== 'billing' ? (
          // Metrics and inventory have no cost, so their deletion changes no totals (section 13.5.9).
          t('delete.textNoCost', { kind, count: detail.record_count })
        ) : detail.record_count === 0 && detail.superseded_records === 0 ? (
          // All its rows were skipped or replaced later, so the deletion removes no cost.
          t('delete.textNoActive')
        ) : period === undefined || totals.length === 0 ? (
          t('delete.textNoTotals', { count: detail.record_count })
        ) : detail.superseded_records > 0 ? (
          // The restored records change the totals too, and only the server can calculate their sum.
          t('delete.textRestores', { count: detail.record_count, period: format.period(period) })
        ) : (
          <Msg
            id="delete.text"
            values={{
              count: format.count(detail.record_count),
              period: format.period(period),
              periodName,
              amounts: <ListOf items={totals} />,
              endsWithPeriod: String(endsWithPeriod(detail.totals.at(-1)?.cost_kind, t)),
            }}
          />
        )}
      </p>
      {replaced === undefined ? null : (
        <p>{t('delete.replaced', { partitions: replaced, count: detail.superseded_records })}</p>
      )}
      {detail.superseded_records > 0 && changes.length > 0 ? (
        <p>
          <Msg
            id="delete.change"
            values={{ amounts: <ListOf items={changes} />, endsWithPeriod: String(endsWithPeriod(detail.delete_change?.at(-1)?.cost_kind, t)) }}
          />
        </p>
      ) : null}
      {/* The fetch keeps its fetched_to, so the deleted days stay out of the workspace (section 5.9.3). The state of a
          billing connection keeps the month in the same way (section 5.12.2). */}
      {detail.connection_id === undefined ? null : (
        <p>
          {month === undefined
            ? t('delete.connectionDays')
            : // With no records left in the month, the state of the connection forgets the month (section 5.12.2).
              t(
                detail.record_count > 0 && detail.superseded_records === 0
                  ? 'delete.monthAgain'
                  : month.group === 'quick_start'
                    ? 'delete.quickStartMonth'
                    : 'delete.connectionMonth',
                { month: format.monthYear(month.month) },
              )}
        </p>
      )}
      <p>{t('delete.findings')}</p>
    </Dialog>
  );
}

// "5.60 USD alloc." ends with a period, so the sentence after it needs no second period.
function endsWithPeriod(kind: CostKind | undefined, t: Translate): boolean {
  if (kind === 'allocated') return t('amount.allocated', { amount: '' }).endsWith('.');
  if (kind === 'estimated') return t('amount.estimated', { amount: '' }).endsWith('.');
  return false;
}

function replacedList(detail: ImportDetail, format: Formatters, t: Translate): string | undefined {
  const names = detail.partitions.filter((partition) => partition.replaced).map((partition) => partitionName(partition, format, t));
  return names.length === 0 ? undefined : format.list(names);
}

function ListOf({ items }: { items: ReactNode[] }) {
  const format = useFormat();
  return (
    <>
      {format.listNodes(items).map((node, index) => (
        <Fragment key={index}>{node}</Fragment>
      ))}
    </>
  );
}

function DeleteProgress({ jobId, name }: { jobId: string; name: string }) {
  const t = useT();
  const go = useGo();
  const announce = useAnnounce();
  const refreshData = useRefreshData();
  const job = useJob(jobId);
  const status: Job['status'] | undefined = job.data?.status;

  useEffect(() => {
    if (status !== 'succeeded') return;
    announce(t('delete.done', { name }));
    void refreshData();
    go('/data', { replace: true });
  }, [status, announce, t, name, refreshData, go]);

  if (job.isError) return <ProblemNote error={job.error} />;
  if (job.data === undefined) return null;
  if (job.data.error !== undefined) return <JobErrorNote error={job.data.error} />;
  return (
    <div>
      <ProgressBar percent={job.data.progress} label={jobText(job.data, t)} />
      <p>{jobText(job.data, t)}</p>
    </div>
  );
}
