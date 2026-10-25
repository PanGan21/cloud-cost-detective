import { useId, useState } from 'react';
import { useAiLog, useAiLogEntry, useAiStatus, useWorkspace } from '../../api/queries.ts';
import type { AiLogSummary } from '../../api/types.ts';
import { AppLink } from '../../components/AppLink.tsx';
import { useScreenTitle } from '../../components/AppShellPage.ts';
import { QueryStatus } from '../../components/ProblemNote.tsx';
import { useFormat } from '../../format/useFormat.ts';
import { useT } from '../../i18n/t.ts';
import { useAskOverlay } from '../../state/ask.ts';
import { AnswerSections, Chips, DataUsed } from '../../components/ask/AnswerView.tsx';
import { useEvidenceActions } from '../../components/ask/useEvidenceActions.ts';
import { hasUnmatched } from '../../components/ask/askText.ts';
import styles from './AiLog.module.css';

// Every question and report paragraph, newest first, with exactly what went to the AI provider (section 5.8.5).
export function AiLogScreen() {
  const t = useT();
  const log = useAiLog();
  useScreenTitle(t('aiLog.title'));
  const entries = log.data?.entries ?? [];
  return (
    <div className="page">
      <AppLink href="/settings#ai">{t('aiLog.back')}</AppLink>
      <h1 className="screen-title">{t('aiLog.title')}</h1>
      <p className="small-note">{t('aiLog.help')}</p>
      <QueryStatus query={log} />
      {log.data !== undefined && entries.length === 0 ? <EmptyLog /> : null}
      {entries.length === 0 ? null : (
        <ol className={styles.entries}>
          {entries.map((entry) => (
            <Entry key={entry.id} entry={entry} />
          ))}
        </ol>
      )}
    </div>
  );
}

// The next step depends on what is missing: data to ask about, then a ready assistant.
function EmptyLog() {
  const t = useT();
  const ask = useAskOverlay();
  const workspace = useWorkspace();
  const status = useAiStatus();
  // The step shows once the screen knows both, so it does not change under the pointer.
  if (workspace.isPending || status.isPending) return null;
  if (workspace.data?.empty === true) {
    return (
      <div className={styles.empty}>
        <p>{t('aiLog.emptyNoData')}</p>
        <p>
          <AppLink href="/import" className="button">
            {t('aiLog.import')}
          </AppLink>
        </p>
      </div>
    );
  }
  if (status.data?.ready === false) {
    return (
      <div className={styles.empty}>
        <p>{t('aiLog.emptyNoAi')}</p>
        <p>
          <AppLink href="/settings#ai" className="button">
            {t('aiLog.setUp')}
          </AppLink>
        </p>
      </div>
    );
  }
  return (
    <div className={styles.empty}>
      <p>{t('aiLog.empty')}</p>
      <p>
        <button type="button" className="button" onClick={ask.open}>
          {t('aiLog.ask')}
        </button>
      </p>
    </div>
  );
}

// One row. Its requests and responses load when the user opens it.
function Entry({ entry }: { entry: AiLogSummary }) {
  const t = useT();
  const format = useFormat();
  const [open, setOpen] = useState(false);
  return (
    <li className={styles.entry}>
      <details
        onToggle={(event) => {
          setOpen(event.currentTarget.open);
        }}
      >
        <summary className={styles.summary}>
          <span className={styles.question}>{entry.question}</span>
          <span className="small-note">
            {t('aiLog.meta', {
              source: entry.source,
              where: entry.local ? t('aiLog.local') : t('aiLog.hosted', { host: entry.endpoint_host }),
              status: entry.status,
              time: format.instant(entry.at),
            })}
          </span>
        </summary>
        {open ? <EntryDetail id={entry.id} /> : null}
      </details>
    </li>
  );
}

// The readable answer first. What went to the AI provider and what it returned stay behind a toggle.
function EntryDetail({ id }: { id: string }) {
  const t = useT();
  const format = useFormat();
  const entry = useAiLogEntry(id);
  const actions = useEvidenceActions();
  const [raw, setRaw] = useState(false);
  if (entry.data === undefined) return <QueryStatus query={entry} />;
  const data = entry.data;
  const validation = data.validation_result;
  // The readable answer has the real names, as in the Ask panel. The requests below show the stand-in names that went to the provider.
  const answer = data.shown_answer ?? data.answer;
  const evidence = new Map(data.shown_evidence.map((item) => [item.id, item]));
  return (
    <div className={styles.detail}>
      {validation?.periods === undefined ? null : <DataUsed periods={validation.periods} />}
      {answer === undefined ? null : (
        <div className={styles.answer}>
          <AnswerSections answer={answer} chips={(ids) => <Chips ids={ids} evidence={evidence} actions={actions} />} />
          {hasUnmatched(answer) ? <p className="small-note">{t('ask.notInEvidenceLegend')}</p> : null}
        </div>
      )}
      {validation === undefined ? null : (
        <ul className={styles.notes}>
          {validation.error === undefined ? null : <li>{`${validation.error} ${validation.fix ?? ''}`.trim()}</li>}
          {validation.retried ? <li>{t('aiLog.retried')}</li> : null}
          {validation.left_out === 0 ? null : <li>{t('ask.leftOut', { count: validation.left_out })}</li>}
          {validation.unmatched_numbers.length === 0 ? null : (
            <li>{t('aiLog.unmatched', { numbers: format.list(validation.unmatched_numbers) })}</li>
          )}
          {validation.unknown_names.length === 0 ? null : (
            <li>{t('aiLog.unknownNames', { names: format.list(validation.unknown_names) })}</li>
          )}
        </ul>
      )}
      <div>
        <button
          type="button"
          className="link-button"
          aria-expanded={raw}
          onClick={() => {
            setRaw(!raw);
          }}
        >
          {t(raw ? 'aiLog.hideSent' : 'aiLog.showSent')}
        </button>
      </div>
      {raw ? (
        <>
          <p className="small-note">
            {t('aiLog.facts', { seconds: format.decimal(String(Math.round(data.duration_ms / 100) / 10)), version: data.prompt_version })}
          </p>
          {validation === undefined ? null : (
            <ul className={styles.notes}>
              {validation.provider_error === undefined ? null : <li className="mono">{validation.provider_error}</li>}
              {validation.errors.map((error) => (
                <li key={error}>{error}</li>
              ))}
            </ul>
          )}
          <Bodies title={t('aiLog.sent')} label="ask.request" bodies={data.requests} />
          <Bodies title={t('aiLog.received')} label="aiLog.response" bodies={data.responses} />
        </>
      ) : null}
    </div>
  );
}

function Bodies({ title, label, bodies }: { title: string; label: 'ask.request' | 'aiLog.response'; bodies: readonly unknown[] }) {
  const t = useT();
  const headingId = useId();
  return (
    <section className={styles.bodies} aria-labelledby={headingId}>
      <h2 id={headingId} className={styles.bodiesTitle}>
        {title}
      </h2>
      {bodies.length === 0 ? <p className="small-note">{t('aiLog.none')}</p> : null}
      {bodies.map((body, index) => (
        <pre key={index} className={styles.body} tabIndex={0} aria-label={t(label, { number: index + 1 })}>
          {JSON.stringify(body, null, 2)}
        </pre>
      ))}
    </section>
  );
}
