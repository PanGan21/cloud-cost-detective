import { useId, useState, type ReactNode } from 'react';
import { api } from '../../api/endpoints.ts';
import type { BillingField, ImportKind, ValidationProblem } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useFormat } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { fieldSpec } from '../import/mappingFields.ts';
import styles from './ProblemList.module.css';
import { problemKey, problemRows, problemSentence, type ExampleRows, type ProblemExample } from './problemRows.ts';
import { TableFrame } from '../../components/TableFrame.tsx';

// One column of an example row: its heading, the field that it shows, and its value.
interface ExampleColumn {
  label: MessageId;
  field: BillingField;
  value: (example: ProblemExample) => string | undefined;
  number?: boolean;
  // Words, not codes or numbers, so not in the monospace font.
  words?: boolean;
}

// The columns of the example rows of each kind (section 13.5.9). The value column repeats none of their fields.
const COLUMNS: Record<ImportKind, readonly ExampleColumn[]> = {
  billing: [
    { label: 'mapping.field.chargeDate', field: 'ChargePeriodStart', value: (example) => example.charge_date },
    { label: 'mapping.field.service', field: 'ServiceName', value: (example) => example.service, words: true },
    { label: 'mapping.field.cost', field: 'BilledCost', value: (example) => example.cost, number: true },
  ],
  metrics: [
    { label: 'problems.column.resource', field: 'ResourceId', value: (example) => example.resource },
    { label: 'problems.column.time', field: 'Timestamp', value: (example) => example.time },
    { label: 'problems.column.metric', field: 'MetricName', value: (example) => example.metric },
    { label: 'problems.column.value', field: 'Value', value: (example) => example.metric_value, number: true },
    { label: 'problems.column.unit', field: 'Unit', value: (example) => example.unit, words: true },
  ],
  inventory: [
    { label: 'problems.column.resource', field: 'ResourceId', value: (example) => example.resource },
    { label: 'problems.column.type', field: 'ResourceType', value: (example) => example.resource_type, words: true },
    { label: 'problems.column.state', field: 'State', value: (example) => example.state, words: true },
    { label: 'problems.column.observedAt', field: 'ObservedAt', value: (example) => example.observed_at },
  ],
};

// On a narrow screen, a metrics or inventory table keeps the row, the resource, and the column with the problem.
// When no column has the problem, it keeps the column after the resource: the time or the type.
function isMinor(rows: ExampleRows, columns: readonly ExampleColumn[], column: ExampleColumn, showValue: boolean): boolean {
  if (rows.kind === 'billing' || column.field === 'ResourceId') return false;
  const problemColumn = columns.some((item) => item.field === rows.field);
  if (problemColumn) return column.field !== rows.field;
  return showValue || column !== columns[1];
}

// One line of a validation summary. "Show rows" expands the example rows.
export function ProblemLine({ text, rows }: { text: ReactNode; rows?: ExampleRows | undefined }) {
  const t = useT();
  const rowsId = useId();
  const [open, setOpen] = useState(false);
  return (
    <li className={styles.line}>
      <div className={styles.lineHead}>
        <span>{text}</span>
        {rows === undefined || rows.examples.length === 0 ? null : (
          <button
            type="button"
            className="link-button"
            aria-expanded={open}
            aria-controls={rowsId}
            onClick={() => {
              setOpen(!open);
            }}
          >
            {open ? t('problems.hideRows') : t('problems.showRows')}
          </button>
        )}
      </div>
      {open && rows !== undefined ? <ExampleTable id={rowsId} rows={rows} /> : null}
    </li>
  );
}

function ExampleTable({ id, rows }: { id: string; rows: ExampleRows }) {
  const t = useT();
  const format = useFormat();
  const field = rows.field;
  const spec = field === undefined ? undefined : fieldSpec(field);
  const columns = COLUMNS[rows.kind];
  const showValue =
    (field === undefined || !columns.some((column) => column.field === field)) && rows.examples.some((example) => example.value !== undefined);
  const more = rows.total - rows.examples.length;
  const rowText = (example: ProblemExample) =>
    rows.month !== undefined
      ? t('problems.monthRow', { month: rows.month })
      : example.source_file === undefined
      ? format.count(example.source_row)
      : t('problems.fileRow', { file: example.source_file, row: format.count(example.source_row) });
  const columnClass = (column: ExampleColumn, ...names: (string | undefined)[]) =>
    cx(...names, column.number === true && 'number', isMinor(rows, columns, column, showValue) && styles.minor);
  return (
    <div id={id} className={styles.examples}>
      <TableFrame label={t('table.problems')}>
        <table className="ledger">
          <thead>
            <tr>
              <th scope="col" className="number">
                {t('problems.column.row')}
              </th>
              {columns.map((column) => (
                <th key={column.field} scope="col" className={columnClass(column)}>
                  {t(column.label)}
                </th>
              ))}
              {showValue ? <th scope="col">{t(rows.valueLabel ?? spec?.label ?? 'problems.column.value')}</th> : null}
            </tr>
          </thead>
          <tbody>
            {rows.examples.map((example) => (
              <tr key={`${example.source_file ?? ''}:${String(example.source_row)}`}>
                <td className={cx('number', styles.row)}>{rowText(example)}</td>
                {columns.map((column) => (
                  <td key={column.field} className={columnClass(column, column.words === true ? '' : 'mono', styles.cell)}>
                    {column.value(example) || '–'}
                  </td>
                ))}
                {showValue ? <td className={cx('mono', styles.cell)}>{example.value ?? ''}</td> : null}
              </tr>
            ))}
          </tbody>
        </table>
      </TableFrame>
      {more > 0 ? <p className="small-note">{t('problems.more', { count: more })}</p> : null}
      {more > 0 && rows.changedOf !== undefined ? <DownloadChanged importId={rows.changedOf} /> : null}
    </div>
  );
}

export function DownloadRejected({ importId }: { importId: string }) {
  const t = useT();
  return <DownloadButton label={t('problems.downloadRejected')} download={() => api.downloadRejectedRows(importId)} />;
}

function DownloadChanged({ importId }: { importId: string }) {
  const t = useT();
  return <DownloadButton label={t('problems.downloadChanged')} download={() => api.downloadChangedRows(importId)} />;
}

function DownloadButton({ label, download }: { label: string; download: () => Promise<string> }) {
  const t = useT();
  const announce = useAnnounce();
  const [error, setError] = useState<unknown>(null);
  const start = async () => {
    setError(null);
    try {
      const name = await download();
      announce(t('problems.downloaded', { name }));
    } catch (failure) {
      setError(failure);
    }
  };
  return (
    <div>
      <button type="button" className="button" onClick={() => void start()}>
        {label}
      </button>
      {error === null ? null : <ProblemNote error={error} />}
    </div>
  );
}

// The rejected rows of an import, with the reason for each kind of problem.
export function ProblemList({
  importId,
  kind,
  problems,
  rejected,
  month,
}: {
  importId: string;
  kind: ImportKind;
  problems: ValidationProblem[];
  rejected: number;
  // The charge month of an import of a fetch.
  month?: string | undefined;
}) {
  const t = useT();
  const format = useFormat();
  return (
    <>
      <ul className={styles.list}>
        {problems.map((problem) => (
          <ProblemLine
            key={problemKey(problem)}
            rows={{ ...problemRows(problem, kind), month }}
            text={problemSentence(problem, t, { formatDate: format.date })}
          />
        ))}
      </ul>
      {rejected > 0 ? <DownloadRejected importId={importId} /> : null}
    </>
  );
}
