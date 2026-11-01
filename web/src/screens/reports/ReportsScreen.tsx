import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useId, useRef, useState, type SyntheticEvent } from 'react';
import { api } from '../../api/endpoints.ts';
import { connectionProblemOf, keys, useAiStatus, useCoverage, useReportPreview, useReports, useWorkspace } from '../../api/queries.ts';
import type { Coverage, Period, Report, ReportFormat, ReportPreview, ReportRequest, ReviewStatus } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { cx } from '../../components/cx.ts';
import { MonthSelect } from '../../components/MonthSelect.tsx';
import { ProblemNote, QueryStatus } from '../../components/ProblemNote.tsx';
import { UndoMessage } from '../../components/UndoMessage.tsx';
import { monthsBetween } from '../../format/dates.ts';
import { useFormat } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { useAskOverlay } from '../../state/ask.ts';
import { lastFullMonth, parseMonth, previousPeriod } from '../../state/periods.ts';
import { isGone, useDeleteReport, type ReportDeletion } from '../../state/useDeleteReport.ts';
import styles from './Reports.module.css';
import { TableFrame } from '../../components/TableFrame.tsx';

const STATUSES: readonly ReviewStatus[] = ['open', 'acknowledged', 'dismissed', 'resolved'];
const DEFAULT_STATUSES: readonly ReviewStatus[] = ['open', 'acknowledged', 'resolved'];
const FORMATS: readonly { value: ReportFormat; label: MessageId }[] = [
  { value: 'html', label: 'reports.format.html' },
  { value: 'md', label: 'reports.format.md' },
  { value: 'csv', label: 'reports.format.csv' },
  { value: 'json', label: 'reports.format.json' },
];

interface Choices {
  period: Period;
  comparison: Period;
  statuses: readonly ReviewStatus[];
  format: ReportFormat;
  redact: boolean;
  ai: boolean;
}

// Reports has one form and one preview, and the list of earlier reports (section 13.5.8).
export function ReportsScreen() {
  const t = useT();
  const workspace = useWorkspace();
  if (workspace.data === undefined) {
    return (
      <div className="page">
        <h1 className="screen-title">{t('reports.title')}</h1>
        <QueryStatus query={workspace} />
      </div>
    );
  }
  // A workspace with no cost data has nothing to report, so the form does not show.
  if (workspace.data.empty) return <NoData />;
  return (
    <div className="page">
      <ExportSection />
      <EarlierReports />
    </div>
  );
}

function NoData() {
  return (
    <div className="page">
      <NoDataNote />
    </div>
  );
}

function NoDataNote() {
  const t = useT();
  return (
    <>
      <h1 className="screen-title">{t('reports.title')}</h1>
      <div className={styles.emptyState}>
        <p>{t('reports.noData')}</p>
        <p className={styles.emptyActions}>
          <AppLink href="/import">{t('reports.noData.import')}</AppLink>
          <AppLink href="/">{t('reports.noData.sample')}</AppLink>
        </p>
      </div>
    </>
  );
}

// The defaults of section 5.7: the last full month, compared with the month before it.
function defaultChoices(coverage: Coverage): Choices | undefined {
  const referenceDate = coverage.reference_date ?? coverage.data_end_date;
  if (referenceDate === undefined) return undefined;
  const period = lastFullMonth(referenceDate);
  return {
    period,
    comparison: previousPeriod(period),
    statuses: DEFAULT_STATUSES,
    format: 'html',
    redact: false,
    ai: false,
  };
}

// The status line says "Exporting…" only when an export takes longer than this, so a fast export does not flash it.
const EXPORTING_NOTE_MS = 300;

// While coverage loads, the form shows with its final structure and no dates, so the list below does not move.
const LOADING_CHOICES: Choices = {
  period: { from: '', to: '' },
  comparison: { from: '', to: '' },
  statuses: DEFAULT_STATUSES,
  format: 'html',
  redact: false,
  ai: false,
};

function ExportSection() {
  const t = useT();
  const coverage = useCoverage();
  // The AI choice adds a row to the form, so the form keeps its loading state until it also has the AI status.
  const aiLoading = useAiStatus().isPending;
  if (coverage.isError) {
    return (
      <>
        <h1 className="screen-title">{t('reports.title')}</h1>
        <ProblemNote error={coverage.error} />
      </>
    );
  }
  if (coverage.data === undefined || aiLoading) return <ExportForm key="loading" coverage={undefined} defaults={LOADING_CHOICES} />;
  const defaults = defaultChoices(coverage.data);
  if (defaults === undefined) return <NoDataNote />;
  return <ExportForm key="ready" coverage={coverage.data} defaults={defaults} />;
}

function LoadingSelect({ id }: { id: string }) {
  const t = useT();
  return (
    <select id={id} className="select" disabled>
      <option>{t('common.loading')}</option>
    </select>
  );
}

// The preview never calls the model, so its request has no AI choice and does not load again when the choice changes.
function reportRequest(choices: Omit<Choices, 'ai'>): ReportRequest {
  return {
    period: choices.period,
    compare_period: choices.comparison,
    statuses: STATUSES.filter((status) => choices.statuses.includes(status)),
    format: choices.format,
    redact: choices.redact,
  };
}

function ExportForm({ coverage, defaults }: { coverage: Coverage | undefined; defaults: Choices }) {
  const t = useT();
  const client = useQueryClient();
  const announce = useAnnounce();
  const ids = {
    heading: useId(),
    period: useId(),
    compare: useId(),
    statuses: useId(),
    format: useId(),
    redact: useId(),
    ai: useId(),
  };
  const ai = useAiChoice();
  const openAsk = useAskOverlay().open;
  const firstStatus = useRef<HTMLInputElement>(null);
  const [choices, setChoices] = useState(defaults);
  const [exporting, setExporting] = useState(false);
  // The status of the export shows next to the button. A message at the bottom of the window would cover the list below.
  const [status, setStatus] = useState('');
  const [error, setError] = useState<unknown>(null);
  const [downloadError, setDownloadError] = useState<{
    name: string;
    failure: unknown;
  } | null>(null);
  const months =
    coverage?.first_date === undefined || coverage.data_end_date === undefined
      ? []
      : monthsBetween(coverage.first_date, coverage.data_end_date);
  const earlier = months.filter((month) => month.from < choices.period.from);
  const noStatus = choices.statuses.length === 0;
  // A CSV report has one row for each finding and no answers, so it cannot have AI explanations (section 5.7).
  const aiFormat = choices.format !== 'csv';
  const withAi = choices.ai && ai.allowed && aiFormat;

  const update = (patch: Partial<Choices>) => {
    // A choice of a status fixes the "Not exported" message, so that message ends.
    if (noStatus && patch.statuses !== undefined && patch.statuses.length > 0) announce('');
    setChoices({ ...choices, ...patch });
    setStatus('');
    setError(null);
    setDownloadError(null);
  };

  const submit = async (event: SyntheticEvent) => {
    event.preventDefault();
    if (exporting || coverage === undefined) return;
    if (noStatus) {
      firstStatus.current?.focus();
      announce(t('reports.notExported', { problem: t('reports.error.noStatus') }));
      return;
    }
    setExporting(true);
    setStatus('');
    setError(null);
    setDownloadError(null);
    const slow = setTimeout(() => {
      setStatus(t('reports.exporting'));
    }, EXPORTING_NOTE_MS);
    try {
      const report = await api.createReport({ ...reportRequest(choices), ...(withAi ? { ai: true } : {}) });
      clearTimeout(slow);
      await client.invalidateQueries({ queryKey: keys.reports });
      // The report is stored now, so a failed download must not lead to a second export.
      try {
        const name = await api.downloadReport(report);
        setStatus(t('reports.exported', { name }));
      } catch (failure) {
        setStatus('');
        setDownloadError({ name: report.file_name, failure });
      }
    } catch (failure) {
      clearTimeout(slow);
      setStatus('');
      setError(failure);
    } finally {
      setExporting(false);
    }
  };

  return (
    <div className={styles.layout}>
      <form className={styles.form} aria-labelledby={ids.heading} onSubmit={(event) => void submit(event)} noValidate>
        <h1 id={ids.heading} className="screen-title">
          {t('reports.title')}
        </h1>
        <div className={styles.row}>
          <label htmlFor={ids.period} className={styles.rowLabel}>
            {t('reports.period')}
          </label>
          {coverage === undefined ? (
            <LoadingSelect id={ids.period} />
          ) : (
            <MonthSelect
              id={ids.period}
              months={months}
              value={choices.period}
              onChange={(token) => {
                const period = parseMonth(token);
                // A new period compares with the month before it again, as on the Overview.
                if (period !== undefined) update({ period, comparison: previousPeriod(period) });
              }}
            />
          )}
        </div>
        <div className={styles.row}>
          <label htmlFor={ids.compare} className={styles.rowLabel}>
            {t('reports.compare')}
          </label>
          {coverage === undefined ? (
            <LoadingSelect id={ids.compare} />
          ) : (
            <MonthSelect
              id={ids.compare}
              months={earlier}
              value={choices.comparison}
              onChange={(token) => {
                const comparison = parseMonth(token);
                if (comparison !== undefined) update({ comparison });
              }}
            />
          )}
        </div>
        <fieldset
          className={styles.row}
          aria-describedby={noStatus ? `${ids.statuses}-error` : `${ids.statuses}-help`}
          aria-invalid={noStatus}
        >
          <legend className={cx(styles.rowLabel, styles.legend)}>{t('reports.findings')}</legend>
          <div className={styles.checks}>
            {STATUSES.map((status, index) => (
              <label key={status} className={styles.choice}>
                <input
                  ref={index === 0 ? firstStatus : undefined}
                  type="checkbox"
                  checked={choices.statuses.includes(status)}
                  onChange={(event) => {
                    update({
                      statuses: event.target.checked ? [...choices.statuses, status] : choices.statuses.filter((item) => item !== status),
                    });
                  }}
                />
                {t('findings.tab', { tab: status })}
              </label>
            ))}
          </div>
          {/* The help text and the error share one place, so the fields below do not move. */}
          <div className={styles.fieldNote}>
            <p id={`${ids.statuses}-help`} className={cx('small-note', noStatus && styles.hiddenNote)}>
              {t('reports.findingsHelp')}
            </p>
            {noStatus ? (
              <p id={`${ids.statuses}-error`} className="field-error">
                {t('reports.error.noStatus')}
              </p>
            ) : null}
          </div>
        </fieldset>
        <fieldset className={styles.row}>
          <legend className={cx(styles.rowLabel, styles.legend)}>{t('reports.format')}</legend>
          <div className={styles.choices}>
            {FORMATS.map((format) => (
              <label key={format.value} className={styles.choice}>
                <input
                  type="radio"
                  name={ids.format}
                  value={format.value}
                  checked={choices.format === format.value}
                  onChange={() => {
                    update({ format: format.value });
                  }}
                />
                {t(format.label)}
              </label>
            ))}
          </div>
        </fieldset>
        <fieldset className={styles.row}>
          <legend className={cx(styles.rowLabel, styles.legend)}>{t('reports.options')}</legend>
          <div className={styles.choices}>
            <label className={styles.choice}>
              <input
                type="checkbox"
                checked={choices.redact}
                aria-describedby={`${ids.redact}-help`}
                onChange={(event) => {
                  update({ redact: event.target.checked });
                }}
              />
              {t('reports.redact')}
            </label>
            <p id={`${ids.redact}-help`} className={cx('small-note', styles.choiceNote)}>
              {t('reports.redactHelp')}
            </p>
            {/* It shows only when the AI assistant is ready. A hosted endpoint needs consent first (section 13.5.8). */}
            {ai.shown ? (
              <>
                <label className={cx(styles.choice, (!ai.allowed || !aiFormat) && styles.choiceDisabled)}>
                  <input
                    type="checkbox"
                    checked={withAi}
                    disabled={!ai.allowed || !aiFormat}
                    aria-describedby={`${ids.ai}-help`}
                    onChange={(event) => {
                      update({ ai: event.target.checked });
                    }}
                  />
                  {t('reports.ai')}
                </label>
                {ai.allowed ? (
                  // The help and the CSV note share one place, so a change of format moves nothing.
                  <div id={`${ids.ai}-help`} className={cx(styles.stackedNote, styles.choiceNote)}>
                    <p className={cx('small-note', !aiFormat && styles.hiddenNote)} aria-hidden={!aiFormat}>
                      {t('reports.aiHelp')}
                    </p>
                    <p className={cx('small-note', aiFormat && styles.hiddenNote)} aria-hidden={aiFormat}>
                      {t('reports.aiCsv')}
                    </p>
                  </div>
                ) : (
                  <p id={`${ids.ai}-help`} className={cx('small-note', styles.choiceNote)}>
                    {t('reports.aiConsent', { host: ai.host })}{' '}
                    <button type="button" className="link-button" onClick={openAsk}>
                      {t('reports.openAsk')}
                    </button>
                  </p>
                )}
              </>
            ) : null}
          </div>
        </fieldset>
        <div className={styles.submit}>
          {/* aria-disabled, not disabled, so the button keeps focus while the report exports. */}
          <div className={styles.exportRow}>
            <button type="submit" className="button button-primary" aria-disabled={exporting || coverage === undefined}>
              {t('reports.export')}
            </button>
            <p className="small-note" role="status">
              {status}
            </p>
          </div>
          {error === null ? null : <ExportProblem error={error} />}
          {downloadError === null ? null : (
            <ProblemNote error={downloadError.failure} title={t('reports.downloadFailed', { name: downloadError.name })} />
          )}
        </div>
      </form>
      <Preview
        choices={choices}
        ready={coverage !== undefined}
        noStatus={noStatus}
        aiShown={ai.shown}
        withAi={withAi}
      />
    </div>
  );
}

// Says in the form that the export did not happen. The banner of the shell says why the server does not answer, so the form does not repeat the fix.
function ExportProblem({ error }: { error: unknown }) {
  const t = useT();
  if (connectionProblemOf(error) === 'network') {
    return (
      <p className="field-error" role="alert">
        {t('reports.notExported', { problem: t('problem.network') })}
      </p>
    );
  }
  return <ProblemNote error={error} title={t('reports.notExportedTitle')} />;
}

// "Include AI explanations" shows when the assistant is ready, and works once the endpoint has consent.
function useAiChoice(): { shown: boolean; allowed: boolean; host: string } {
  const status = useAiStatus().data;
  const shown = status?.ready === true;
  return { shown, allowed: shown && !status.consent_needed, host: status?.endpoint_host ?? '' };
}

// The start of the report. The server sends it as a complete HTML document with no scripts.
interface PreviewProps {
  choices: Choices;
  ready: boolean;
  noStatus: boolean;
  // The AI note has its own line, kept while the AI choice shows, so that the note never pushes the preview down.
  aiShown: boolean;
  withAi: boolean;
}

function Preview({ choices, ready, noStatus, aiShown, withAi }: PreviewProps) {
  const t = useT();
  const headingId = useId();
  // The preview is the same for each format, so a new format does not load a new one.
  // With no status, the form is not valid, so no preview loads.
  const preview = useReportPreview(!ready || noStatus ? undefined : { ...reportRequest(choices), format: 'html' });
  // A failed request has no data, so the last preview that loaded stays, dimmed, and a note says why.
  const [last, setLast] = useState<ReportPreview | undefined>(undefined);
  if (preview.data !== undefined && preview.data !== last) setLast(preview.data);
  const shown = preview.data ?? (preview.isError ? last : undefined);
  const failed = preview.isError && !noStatus;
  const stale = noStatus || failed || preview.isPlaceholderData;
  const frame = useRef<HTMLIFrameElement>(null);
  const [frameFocused, setFrameFocused] = useState(false);
  useEffect(() => {
    // Focus in the frame is in its own document, so the frame never matches :focus. The window loses focus to it instead.
    const update = () => {
      setFrameFocused(frame.current !== null && document.activeElement === frame.current);
    };
    window.addEventListener('blur', update);
    window.addEventListener('focus', update);
    return () => {
      window.removeEventListener('blur', update);
      window.removeEventListener('focus', update);
    };
  }, []);
  return (
    <section className={styles.preview} aria-labelledby={headingId}>
      <h2 id={headingId} className="section-heading">
        {t('reports.preview')}
      </h2>
      <p className="small-note">{t('reports.previewHelp')}</p>
      {aiShown ? (
        <p className={cx('small-note', !withAi && styles.hiddenNote)} aria-hidden={!withAi}>
          {t('reports.aiAtExport')}
        </p>
      ) : null}
      {/* The sheet keeps its size. While a changed preview loads, the previous one stays, dimmed. */}
      <div className={cx(styles.sheet, frameFocused && styles.sheetFocused)} aria-busy={preview.isFetching}>
        {shown === undefined ? null : (
          <iframe
            ref={frame}
            className={cx(styles.frame, stale && styles.stale)}
            title={t('reports.previewFrame', { title: shown.title })}
            sandbox=""
            srcDoc={shown.html}
          />
        )}
        {noStatus ? (
          <p className={styles.sheetNote}>{t('reports.previewNoStatus')}</p>
        ) : failed ? (
          <div className={styles.sheetNote} role="status">
            <p>{shown === undefined ? t('reports.previewFailed') : `${t('reports.previewFailed')} ${t('reports.previewOld')}`}</p>
            <button
              type="button"
              className="button"
              onClick={() => {
                void preview.refetch();
              }}
            >
              {t('problem.tryAgain')}
            </button>
          </div>
        ) : shown === undefined ? (
          <div className={styles.sheetMessage}>
            <QueryStatus query={preview} />
          </div>
        ) : null}
      </div>
      {failed ? <ProblemNote error={preview.error} /> : null}
    </section>
  );
}

function EarlierReports() {
  const t = useT();
  const reports = useReports();
  const headingId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const deletion = useDeleteReport(() => heading.current);
  const download = useDownloadReport(() => heading.current);
  const list = reports.data?.reports ?? [];
  const error = download.error !== null ? download.error : deletion.error;
  return (
    <section className="section" aria-labelledby={headingId}>
      <h2 ref={heading} id={headingId} className="section-heading" tabIndex={-1}>
        {t('reports.earlier')}
      </h2>
      <QueryStatus query={reports} />
      {reports.data !== undefined && list.length === 0 ? <p>{t('reports.empty')}</p> : null}
      {list.length === 0 ? null : <ReportTable reports={list} deletion={deletion} onDownload={(report) => void download.start(report)} />}
      {error === null ? null : <ProblemNote error={error} />}
      {deletion.deleted === null ? null : (
        <UndoMessage
          key={deletion.deleted.id}
          attempt={deletion.failedRestores}
          message={t('reports.deleted', { name: deletion.deleted.file_name })}
          onUndo={() => void deletion.restore()}
          onTimeout={deletion.end}
        />
      )}
    </section>
  );
}

// The download of a report that another window deleted reloads the list, and focus goes to `focusTarget`.
function useDownloadReport(focusTarget: () => HTMLElement | null) {
  const t = useT();
  const client = useQueryClient();
  const announce = useAnnounce();
  const [error, setError] = useState<unknown>(null);
  const start = async (report: Report) => {
    setError(null);
    try {
      const name = await api.downloadReport(report);
      announce(t('reports.downloaded', { name }));
    } catch (failure) {
      if (!isGone(failure)) {
        setError(failure);
        return;
      }
      await client.invalidateQueries({ queryKey: keys.reports });
      focusTarget()?.focus();
      announce(t('reports.goneElsewhere'));
    }
  };
  return { start, error };
}

function ReportTable({
  reports,
  deletion,
  onDownload,
}: {
  reports: readonly Report[];
  deletion: ReportDeletion;
  onDownload: (report: Report) => void;
}) {
  const t = useT();
  const format = useFormat();
  return (
    <TableFrame label={t('table.reports')}>
      <table className="ledger stack-table">
        <thead>
          <tr>
            <th scope="col">{t('reports.table.report')}</th>
            <th scope="col">{t('reports.table.exported')}</th>
            <th scope="col">{t('reports.table.format')}</th>
            <th scope="col" className="number">
              {t('reports.table.findings')}
            </th>
            <th scope="col">
              <span className="sr-only">{t('reports.download')}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {reports.map((report) => (
            <tr key={report.id}>
              <th scope="row" className={styles.reportCell}>
                <span>{report.title}</span>
                <span className="small-note">
                  {t('reports.compared', {
                    period: format.period(report.compare_period),
                  })}
                </span>
              </th>
              <td data-label={t('reports.table.exported')} className={styles.nowrap}>
                {format.instant(report.created_at)}
              </td>
              <td data-label={t('reports.table.format')}>
                <span className={styles.formatCell}>
                  {t('reports.formatName', { format: report.format })}
                  {report.redacted ? <span className="small-note">{t('reports.redacted')}</span> : null}
                  {report.ai_text ? <span className="small-note">{t('reports.withAi')}</span> : null}
                </span>
              </td>
              <td data-label={t('reports.table.findings')} className="number">
                {format.count(report.finding_count)}
              </td>
              <td>
                <span className={styles.rowActions}>
                  <button
                    type="button"
                    className="button"
                    aria-label={t('reports.downloadLabel', {
                      name: report.file_name,
                    })}
                    data-nav-row=""
                    onClick={() => {
                      onDownload(report);
                    }}
                  >
                    {t('reports.download')}
                  </button>
                  <button
                    type="button"
                    className="button"
                    aria-disabled={deletion.busy}
                    aria-label={t('reports.deleteLabel', {
                      name: report.file_name,
                    })}
                    onClick={() => void deletion.remove(report)}
                  >
                    {t('reports.delete')}
                  </button>
                </span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableFrame>
  );
}
