import { useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import { useAiLogEntry } from '../../api/queries.ts';
import type { AiAnswer, AiAnswerResult, AiAnswerText, AiDataPeriod, AiEvidence } from '../../api/types.ts';
import { formatDecimal } from '../../format/number.ts';
import { useFormat } from '../../format/useFormat.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { cx } from '../cx.ts';
import { QueryStatus } from '../ProblemNote.tsx';
import styles from './AskPanel.module.css';
import { answerPlainText, hasUnmatched, keepUnits, periodsText } from './askText.ts';
import type { EvidenceActions } from './useEvidenceActions.ts';

// The periods of the data of a question, so that the user knows which months the answer compares.
export function DataUsed({ periods }: { periods: readonly AiDataPeriod[] }) {
  const t = useT();
  const format = useFormat();
  if (periods.length === 0) return null;
  return <p className={cx('small-note', styles.dataUsed)}>{t('ask.dataUsed', { periods: periodsText(periods, t, format) })}</p>;
}

// A fixed answer that needs no model, for example for a unit cost question, is one line.
function isFixedAnswer(result: AiAnswerResult, answer: AiAnswer): boolean {
  return result.question_type === 'unit_cost' && answer.facts.length === 0 && answer.possible_causes.length === 0 && answer.next_steps.length === 0;
}

// The four fixed sections of an answer (section 13.5.7), the omitted statements, "What was sent", and "Copy answer".
export function AnswerView({ result, answer, actions }: { result: AiAnswerResult; answer: AiAnswer; actions: EvidenceActions }) {
  const t = useT();
  const format = useFormat();
  const announce = useAnnounce();
  const evidence = new Map(result.evidence.map((item) => [item.id, item]));
  const chips = (ids: readonly string[]) => <Chips ids={ids} evidence={evidence} actions={actions} />;
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(answerPlainText(result, answer, t, format));
      announce(t('ask.copied'));
    } catch {
      announce(t('ask.copyFailed'));
    }
  };
  if (isFixedAnswer(result, answer)) {
    return (
      <div className={styles.answer}>
        {answer.unknowns.map((item, index) => (
          <p key={index}>
            <Text text={item} />
          </p>
        ))}
      </div>
    );
  }
  return (
    <div className={styles.answer}>
      <AnswerSections answer={answer} chips={chips} />
      {hasUnmatched(answer) ? <p className="small-note">{t('ask.notInEvidenceLegend')}</p> : null}
      {result.left_out === 0 ? null : <p className="small-note">{t('ask.leftOut', { count: result.left_out })}</p>}
      <div className={styles.answerActions}>
        <button type="button" className="link-button" onClick={() => void copy()}>
          {t('ask.copy')}
        </button>
        <WhatWasSent logId={result.log_id} />
      </div>
    </div>
  );
}

// The four sections, for the Ask panel and the AI log. `chips` shows the evidence IDs of a statement.
export function AnswerSections({ answer, chips }: { answer: AiAnswer; chips: (ids: readonly string[]) => ReactNode }) {
  const t = useT();
  return (
    <>
      <Part heading="ask.section.facts" count={answer.facts.length}>
        {answer.facts.map((fact, index) => (
          <li key={index} className={styles.item}>
            <Text text={fact} />
            {chips(fact.evidence)}
          </li>
        ))}
      </Part>
      <Part heading="ask.section.causes" count={answer.possible_causes.length}>
        {answer.possible_causes.map((cause, index) => (
          <li key={index} className={cx(styles.item, styles.cause)}>
            <Text text={cause} />
            {chips(cause.evidence)}
            {cause.test.text === '' ? null : (
              <span className={cx('small-note', styles.testIt)}>
                {`${t('ask.testIt')} `}
                <Text text={cause.test} />
              </span>
            )}
          </li>
        ))}
      </Part>
      <Part heading="ask.section.unknowns" count={answer.unknowns.length}>
        {answer.unknowns.map((unknown, index) => (
          <li key={index} className={styles.item}>
            <Text text={unknown} />
          </li>
        ))}
      </Part>
      <Part heading="ask.section.steps" count={answer.next_steps.length} note={t('ask.readOnly')}>
        {answer.next_steps.map((step, index) => (
          <li key={index} className={styles.item}>
            <Text text={step} />
          </li>
        ))}
      </Part>
    </>
  );
}

// A section with no items does not show.
function Part({ heading, count, note, children }: { heading: MessageId; count: number; note?: string; children: ReactNode }) {
  const t = useT();
  if (count === 0) return null;
  return (
    <section className={styles.part}>
      <h3 className={styles.partHeading}>{t(heading)}</h3>
      <ul className={styles.items}>{children}</ul>
      {note === undefined ? null : <p className="small-note">{note}</p>}
    </section>
  );
}

// Answer text is plain text. A number or a stand-in name that answer validation cannot match has a dotted underline
// and a visible tag. Thus touch and keyboard users also see it.
// Each number stays on one line with its unit. A matched amount gets the number format of the user. A number that is
// not in the evidence keeps the digits of the model, so that the user sees what the model wrote.
export function Text({ text }: { text: AiAnswerText }) {
  const t = useT();
  const { locale } = useIntl();
  const localized = (value: string) =>
    keepUnits(value, (amount, decimals) => formatDecimal(locale, amount, { fractionDigits: { min: decimals, max: decimals }, signed: false }));
  if (text.parts.length === 0) return <>{localized(text.text)}</>;
  return (
    <>
      {text.parts.map((part, index) =>
        part.not_in_evidence === true ? (
          <span key={index}>
            <span className={styles.unmatched}>{keepUnits(part.text)}</span>{' '}
            <span className={styles.unmatchedTag}>{t('ask.notInEvidence')}</span>
          </span>
        ) : (
          <span key={index}>{localized(part.text)}</span>
        ),
      )}
    </>
  );
}

export function Chips({ ids, evidence, actions }: { ids: readonly string[]; evidence: ReadonlyMap<string, AiEvidence>; actions: EvidenceActions }) {
  if (ids.length === 0) return null;
  return (
    <span className={styles.chips}>
      {ids.map((id) => (
        <EvidenceChip key={id} id={id} item={evidence.get(id)} actions={actions} />
      ))}
    </span>
  );
}

// [E1] opens the records drawer above the panel, and [F1] opens the finding. Both are buttons in the tab order.
export function EvidenceChip({ id, item, actions }: { id: string; item: AiEvidence | undefined; actions: EvidenceActions }) {
  const t = useT();
  const finding = id.startsWith('F');
  const open = item === undefined ? undefined : actions.openerFor(item);
  const className = finding ? styles.findingChip : styles.evidenceChip;
  if (open === undefined) {
    return (
      <span className={className} title={item?.label}>
        {id}
      </span>
    );
  }
  const label = t(finding ? 'ask.findingLabel' : 'ask.evidenceLabel', { id, label: item?.label ?? '' });
  return (
    <button type="button" className={className} aria-label={label} title={item?.label} onClick={open}>
      {id}
    </button>
  );
}

// The evidence of a question with no valid answer, so the user can still examine the data. It starts closed, so that a
// long list does not push the next question far down.
export function EvidenceList({ evidence, actions }: { evidence: readonly AiEvidence[]; actions: EvidenceActions }) {
  const t = useT();
  if (evidence.length === 0) return null;
  return (
    <details className={styles.evidenceFold}>
      <summary>{t('ask.evidenceCount', { count: evidence.length })}</summary>
      <ul className={styles.evidenceList}>
        {evidence.map((item) => (
          <li key={item.id} className={styles.evidenceRow}>
            <EvidenceChip id={item.id} item={item} actions={actions} />
            <span>
              {item.label}
              {item.value === undefined || item.value === '' ? null : <span className="small-note">{` ${item.value}`}</span>}
            </span>
          </li>
        ))}
      </ul>
    </details>
  );
}

// The exact requests of the question, from the AI log. They load when the user opens the section.
function WhatWasSent({ logId }: { logId: string }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const entry = useAiLogEntry(open ? logId : undefined);
  return (
    <details
      className={styles.sent}
      onToggle={(event) => {
        setOpen(event.currentTarget.open);
      }}
    >
      <summary>{t('ask.whatWasSent')}</summary>
      {open ? <QueryStatus query={entry} /> : null}
      {entry.data?.requests.map((request, index) => (
        // A request can be longer than its box, so the box takes focus and scrolls with the keyboard.
        <pre key={index} tabIndex={0} aria-label={t('ask.request', { number: index + 1 })}>
          {JSON.stringify(request, null, 2)}
        </pre>
      ))}
    </details>
  );
}
