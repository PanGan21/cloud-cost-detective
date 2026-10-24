import { useState, type ReactNode } from 'react';
import { useAiLogEntry } from '../../api/queries.ts';
import type { AiAnswer, AiAnswerResult, AiAnswerText, AiEvidence } from '../../api/types.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { useT } from '../../i18n/t.ts';
import { useAnnounce } from '../../state/announce.ts';
import { cx } from '../cx.ts';
import { QueryStatus } from '../ProblemNote.tsx';
import styles from './AskPanel.module.css';
import { answerPlainText, hasUnmatched } from './askText.ts';

export interface EvidenceActions {
  // Opens the records of an E-ID or the page of an F-ID. Undefined when the item has nothing to open.
  openerFor: (item: AiEvidence) => (() => void) | undefined;
}

// The four fixed sections of an answer (section 13.5.7), the statements left out, "What was sent", and "Copy answer".
export function AnswerView({ result, answer, actions }: { result: AiAnswerResult; answer: AiAnswer; actions: EvidenceActions }) {
  const t = useT();
  const announce = useAnnounce();
  const evidence = new Map(result.evidence.map((item) => [item.id, item]));
  const chips = (ids: readonly string[]) => <Chips ids={ids} evidence={evidence} actions={actions} />;
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(answerPlainText(answer, t));
      announce(t('ask.copied'));
    } catch {
      announce(t('ask.copyFailed'));
    }
  };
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
      <Part heading="ask.section.steps" count={answer.next_steps.length}>
        {answer.next_steps.map((step, index) => (
          <li key={index} className={styles.item}>
            <Text text={step} />
          </li>
        ))}
      </Part>
    </>
  );
}

function Part({ heading, count, children }: { heading: MessageId; count: number; children: ReactNode }) {
  const t = useT();
  return (
    <section className={styles.part}>
      <h3 className={styles.partHeading}>{t(heading)}</h3>
      {count === 0 ? <p className="small-note">{t('ask.section.none')}</p> : <ul className={styles.items}>{children}</ul>}
    </section>
  );
}

// Answer text is plain text. A number or a stand-in name that answer validation cannot match has a dotted underline
// and a visible tag, so that touch and keyboard users see it too.
export function Text({ text }: { text: AiAnswerText }) {
  const t = useT();
  if (text.parts.length === 0) return <>{text.text}</>;
  return (
    <>
      {text.parts.map((part, index) =>
        part.not_in_evidence === true ? (
          <span key={index}>
            <span className={styles.unmatched}>{part.text}</span>{' '}
            <span className={styles.unmatchedTag}>{t('ask.notInEvidence')}</span>
          </span>
        ) : (
          <span key={index}>{part.text}</span>
        ),
      )}
    </>
  );
}

function Chips({ ids, evidence, actions }: { ids: readonly string[]; evidence: ReadonlyMap<string, AiEvidence>; actions: EvidenceActions }) {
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

// The evidence of a question with no valid answer, so the user can still examine the data.
export function EvidenceList({ evidence, actions }: { evidence: readonly AiEvidence[]; actions: EvidenceActions }) {
  const t = useT();
  if (evidence.length === 0) return null;
  return (
    <section className={styles.part}>
      <h3 className={styles.partHeading}>{t('ask.evidence')}</h3>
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
    </section>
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
        <pre key={index} aria-label={t('ask.request', { number: index + 1 })}>
          {JSON.stringify(request, null, 2)}
        </pre>
      ))}
    </details>
  );
}
