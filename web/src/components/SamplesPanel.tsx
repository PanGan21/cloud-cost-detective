import { useQuery } from '@tanstack/react-query';
import { api } from '../api/endpoints.ts';
import type { InventoryRecord, MetricSamplesRequest } from '../api/types.ts';
import { useFormat } from '../format/useFormat.ts';
import { useT, type Translate } from '../i18n/t.ts';
import { useDownload } from '../state/useDownload.ts';
import type { SamplesTarget } from '../state/records.ts';
import { cx } from './cx.ts';
import { Drawer } from './Drawer.tsx';
import { ProblemNote } from './ProblemNote.tsx';
import styles from './RecordsDrawer.module.css';
import { TableFrame } from './TableFrame.tsx';

// The metric samples or the inventory records behind an evidence item, with their source file and row (section 13.5.6).
export function SamplesPanel({ target, onClose }: { target: SamplesTarget; onClose: () => void }) {
  const t = useT();
  return (
    <Drawer
      title={target.title}
      onClose={onClose}
      footer={target.kind === 'metric_samples' ? <DownloadSamples request={target.request} /> : undefined}
    >
      <div className={styles.context}>
        {target.context.map((line) => (
          <p key={line}>{line}</p>
        ))}
      </div>
      {target.kind === 'metric_samples' ? <SampleList request={target.request} /> : <InventoryList resource={target.resource} />}
      <details className={styles.query}>
        <summary>{t('records.query')}</summary>
        <p className="mono">
          {target.kind === 'metric_samples'
            ? `metric_samples(${JSON.stringify(target.request)})`
            : `inventory_records(${JSON.stringify({ resource: target.resource })})`}
        </p>
      </details>
    </Drawer>
  );
}

function DownloadSamples({ request }: { request: MetricSamplesRequest }) {
  const t = useT();
  const { downloading, download } = useDownload();
  return (
    <div className="actions">
      {/* aria-disabled keeps focus on the button while it waits, so the drawer keeps its keys. */}
      <button type="button" className="button" onClick={() => void download(() => api.downloadMetricSamples(request))} aria-disabled={downloading}>
        {t('records.downloadCsv')}
      </button>
    </div>
  );
}

// The drawer title names the metric, so the rows give the time, the value, and the source row. The source files show
// once, under the table.
function SampleList({ request }: { request: MetricSamplesRequest }) {
  const t = useT();
  const format = useFormat();
  const samples = useQuery({ queryKey: ['analytics', 'metric-samples', request], queryFn: () => api.metricSamples(request) });
  if (samples.isPending) return <p>{t('common.loading')}</p>;
  if (samples.isError) return <ProblemNote error={samples.error} />;
  const rows = samples.data.samples;
  const files = [...new Set(rows.map((sample) => sample.source_file))];
  return (
    <>
      <p>{t('samples.count', { count: samples.data.total_count })}</p>
      {rows.length < samples.data.total_count ? <p className="small-note">{t('samples.shown', { shown: rows.length })}</p> : null}
      {rows.length === 0 ? null : (
        <TableFrame label={t('table.samples')}>
          <table className="ledger stack-table">
            <thead>
              <tr>
                <th scope="col">{t('samples.time')}</th>
                <th scope="col" className="number">
                  {t('samples.value')}
                </th>
                <th scope="col" className="number">
                  {t('samples.sourceRow')}
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((sample) => (
                <tr key={`${sample.source_file}:${String(sample.source_row)}`}>
                  <td data-label={t('samples.time')}>{format.utcInstant(sample.ts)}</td>
                  <td data-label={t('samples.value')} className="number">
                    <span className="mono">{format.metricValue(String(sample.value), sample.unit, false, request.metric)}</span>
                  </td>
                  <td data-label={t('samples.sourceRow')} className="number mono">
                    {format.count(sample.source_row)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableFrame>
      )}
      {files.length === 0 ? null : <p className="small-note">{t('samples.files', { files: format.list(files) })}</p>}
    </>
  );
}

function InventoryList({ resource }: { resource: string }) {
  const t = useT();
  const records = useQuery({ queryKey: ['analytics', 'inventory-records', resource], queryFn: () => api.inventoryRecords(resource) });
  if (records.isPending) return <p>{t('common.loading')}</p>;
  if (records.isError) return <ProblemNote error={records.error} />;
  const rows = records.data.records;
  if (rows.length === 0) return <p>{t('inventory.empty')}</p>;
  return (
    <ul className={styles.inventory}>
      {rows.map((record) => (
        <InventoryItem key={`${record.source_file}:${String(record.source_row)}`} record={record} />
      ))}
    </ul>
  );
}

function InventoryItem({ record }: { record: InventoryRecord }) {
  const t = useT();
  const format = useFormat();
  const facts: [string, string][] = [
    [t('inventory.observed'), format.instantDate(record.observed_at)],
    [t('inventory.type'), record.resource_type],
    [t('inventory.state'), record.state ?? '–'],
    ...(record.attached_to === undefined ? [] : [[t('inventory.attachedTo'), record.attached_to] satisfies [string, string]]),
    [t('inventory.size'), record.size_bytes === undefined ? '–' : format.bytes(String(record.size_bytes))],
    [t('inventory.instanceType'), record.instance_type ?? '–'],
    [t('inventory.retention'), retentionText(record.retention_days, t)],
  ];
  return (
    <li className={styles.inventoryItem}>
      <p className={cx('mono', styles.id)}>{record.alias}</p>
      <dl className={styles.inventoryFacts}>
        {facts.map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      {/* Only a volume can be attached, so only a volume says that it is not. */}
      {record.attached_to === undefined && record.resource_type === 'volume' ? <p>{t('inventory.notAttached')}</p> : null}
      <p className="small-note">{t('samples.row', { name: record.source_file, row: format.count(record.source_row) })}</p>
    </li>
  );
}

// Empty means "not known", and 0 means that the data never expires (section 5.1.9).
function retentionText(days: number | undefined, t: Translate): string {
  if (days === undefined) return t('inventory.retentionUnknown');
  return days === 0 ? t('inventory.retentionNever') : t('inventory.retentionDays', { count: days });
}
