import { useId, useState, type ReactNode } from 'react';
import { api } from '../../api/endpoints.ts';
import type { BillingField, ValidationProblem } from '../../api/types.ts';
import { cx } from '../../components/cx.ts';
import { ProblemNote } from '../../components/ProblemNote.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { fieldSpec } from '../import/mappingFields.ts';
import styles from './ProblemList.module.css';
import { problemKey, problemRows, problemSentence, type ExampleRows } from './problemRows.ts';
import { TableFrame } from '../../components/TableFrame.tsx';

// The columns of an example row show these fields, so the value column repeats none of them.
const SHOWN_FIELDS: readonly BillingField[] = ['ChargePeriodStart', 'ServiceName', 'BilledCost'];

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
  const showValue = (field === undefined || !SHOWN_FIELDS.includes(field)) && rows.examples.some((example) => example.value !== undefined);
  const more = rows.total - rows.examples.length;
  return (
    <div id={id} className={styles.examples}>
      <TableFrame label={t('table.problems')}>
        <table className="ledger">
          <thead>
            <tr>
              <th scope="col" className="number">
                {t('problems.column.row')}
              </th>
              <th scope="col">{t('mapping.field.chargeDate')}</th>
              <th scope="col">{t('mapping.field.service')}</th>
              <th scope="col" className="number">
                {t('mapping.field.cost')}
              </th>
              {showValue ? <th scope="col">{t(rows.valueLabel ?? spec?.label ?? 'problems.column.value')}</th> : null}
            </tr>
          </thead>
          <tbody>
            {rows.examples.map((example) => (
              <tr key={example.source_row}>
                <td className="number">{format.count(example.source_row)}</td>
                <td className={cx('mono', styles.date)}>{example.charge_date ?? '–'}</td>
                <td>{example.service ?? '–'}</td>
                <td className="number mono">{example.cost ?? '–'}</td>
                {showValue ? <td className="mono">{example.value ?? ''}</td> : null}
              </tr>
            ))}
          </tbody>
        </table>
      </TableFrame>
      {more > 0 ? <p className="small-note">{t('problems.more', { count: more })}</p> : null}
      {more > 0 && rows.rejectedOf !== undefined ? <DownloadRejected importId={rows.rejectedOf} /> : null}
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
export function ProblemList({ importId, problems, rejected }: { importId: string; problems: ValidationProblem[]; rejected: number }) {
  const t = useT();
  const format = useFormat();
  return (
    <>
      <ul className={styles.list}>
        {problems.map((problem) => (
          <ProblemLine
            key={problemKey(problem)}
            rows={problemRows(problem, importId)}
            text={problemSentence(problem, t, { formatDate: format.date })}
          />
        ))}
      </ul>
      {rejected > 0 ? <DownloadRejected importId={importId} /> : null}
    </>
  );
}
