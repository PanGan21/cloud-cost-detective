import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import type { AiAnswerResult, AiStatus, Job } from '../../api/types.ts';
import { useFinding } from '../../api/queries.ts';
import { useT } from '../../i18n/t.ts';
import { ASK_FIELD_ID, setAskRunning, useAskOverlay } from '../../state/ask.ts';
import { firstValue, usePathname, useRawSearch } from '../../state/url.ts';
import { AppLink } from '../AppLink.tsx';
import { cx } from '../cx.ts';
import { Drawer } from '../Drawer.tsx';
import { JobErrorNote, ProblemNote } from '../ProblemNote.tsx';
import { useFocusAfterChange } from '../useFocusAfterChange.ts';
import { AnswerView, DataUsed, EvidenceList } from './AnswerView.tsx';
import { useEvidenceActions, type EvidenceActions } from './useEvidenceActions.ts';
import toastStyles from '../UndoMessage.module.css';
import styles from './AskPanel.module.css';
import { ANSWER_STEPS, currentStep, MAX_QUESTION_LENGTH } from './askText.ts';
import { ConsentSheet } from './ConsentSheet.tsx';
import { useAskSession, type AskSession } from './useAskSession.ts';

const SUGGESTIONS = ['ask.suggest.increase', 'ask.suggest.services', 'ask.suggest.first', 'ask.suggest.missing', 'ask.suggest.savings'] as const;
const FINDING_SUGGESTIONS = ['ask.suggest.findingWhy', 'ask.suggest.findingCheck'] as const;
// An optimization finding also offers the question about its estimate (section 13.5.7).
const SAVINGS_FINDING_SUGGESTIONS = [...FINDING_SUGGESTIONS, 'ask.suggest.findingEstimate'] as const;
const SETTINGS_HREF = '/settings#ai';
// The field shows the number of remaining characters when fewer than this many remain.
const COUNT_FROM = 50;

function findingKeyOf(pathname: string): string | undefined {
  const match = /^\/findings\/([^/]+)$/.exec(pathname);
  return match?.[1] === undefined ? undefined : decodeURIComponent(match[1]);
}

// The AI assistant panel (section 13.5.7). Its state stays while the panel is closed, so the conversation and a
// running question are there when it opens again.
export function AskPanel() {
  const t = useT();
  const overlay = useAskOverlay();
  const [opened, setOpened] = useState(overlay.isOpen);
  if (overlay.isOpen && !opened) setOpened(true);
  const findingKey = findingKeyOf(usePathname());
  const session = useAskSession(opened, findingKey);
  const [draft, setDraft] = useState('');

  // The answer replaces the progress block in one change. A polite live region says so, and keeps the words until
  // the next answer. A closed panel uses the status message of the app.
  const job = session.pending?.job;
  const doneJob = job === undefined || job.status === 'queued' || job.status === 'running' ? undefined : job;
  const [live, setLive] = useState<{ jobId: string; text: string } | undefined>(undefined);
  if (doneJob !== undefined && live?.jobId !== doneJob.id) {
    setLive({ jobId: doneJob.id, text: t(doneJob.ai_answer?.status === 'answered' ? 'ask.answerReady' : 'ask.notAnswered') });
  }
  // A new question empties the region, so that the same words for the next answer are a change that screen readers announce.
  const runningId = doneJob === undefined ? session.pending?.jobId : undefined;
  if (runningId !== undefined && live !== undefined && live.jobId !== runningId) setLive(undefined);
  const isOpen = overlay.isOpen;
  // An answer that arrives while the panel is closed shows a message with "Open". An answer seen in the open panel,
  // or a message that ended, does not show it again.
  const [seen, setSeen] = useState<string | undefined>(undefined);
  if (isOpen && live !== undefined && seen !== live.jobId) setSeen(live.jobId);
  const running = session.running;
  useEffect(() => {
    setAskRunning(running);
  }, [running]);
  useEffect(() => () => {
    setAskRunning(false);
  }, []);

  if (!overlay.isOpen) {
    if (live === undefined || seen === live.jobId) return null;
    const jobId = live.jobId;
    return (
      <AnswerToast
        key={jobId}
        text={live.text}
        onOpen={overlay.open}
        onEnd={() => {
          setSeen(jobId);
        }}
      />
    );
  }
  return (
    <Panel
      session={session}
      findingKey={findingKey}
      live={live?.text ?? ''}
      draft={draft}
      onDraft={setDraft}
      onClose={overlay.close}
    />
  );
}

const TOAST_MS = 10_000;

// The status message of an answer that arrived while the panel was closed. It does not take focus.
function AnswerToast({ text, onOpen, onEnd }: { text: string; onOpen: () => void; onEnd: () => void }) {
  const t = useT();
  const end = useRef(onEnd);
  useEffect(() => {
    end.current = onEnd;
  }, [onEnd]);
  useEffect(() => {
    const timer = setTimeout(() => {
      end.current();
    }, TOAST_MS);
    return () => {
      clearTimeout(timer);
    };
  }, []);
  return (
    <div
      className={toastStyles.message}
      role="status"
      onKeyDown={(event) => {
        if (event.key !== 'Escape') return;
        event.preventDefault();
        end.current();
      }}
    >
      <span>{text}</span>
      <button type="button" className={toastStyles.undo} onClick={onOpen}>
        {t('ask.open')}
      </button>
    </div>
  );
}

interface PanelProps {
  session: AskSession;
  findingKey: string | undefined;
  live: string;
  draft: string;
  onDraft: (text: string) => void;
  onClose: () => void;
}

function Panel({ session, findingKey, live, draft, onDraft, onClose }: PanelProps) {
  const t = useT();
  const search = useRawSearch();
  const status = session.status.data;
  // A press in the records drawer or the job details above the panel must not close the panel.
  const above = firstValue(search, 'records') !== undefined || firstValue(search, 'job') !== undefined;
  const ready = session.ready;

  // Focus goes to the question field when the panel is ready for a question.
  useEffect(() => {
    if (ready) document.getElementById(ASK_FIELD_ID)?.focus();
  }, [ready]);

  return (
    <Drawer
      title={t('ask.title')}
      meta={<PanelMeta status={status} session={session} />}
      className={styles.panel}
      onClose={onClose}
      closeOnOutsidePress={!above}
      footer={
        ready ? <Composer session={session} draft={draft} onDraft={onDraft} findingKey={findingKey} /> : undefined
      }
    >
      <p className="sr-only" role="status" aria-live="polite">
        {live}
      </p>
      {session.status.isPending ? (
        <p>{t('common.loading')}</p>
      ) : session.status.isError ? (
        <ProblemNote error={session.status.error} />
      ) : status === undefined ? null : !status.enabled ? (
        <AiOff />
      ) : !ready ? (
        <NotReady status={status} />
      ) : (
        <Conversation session={session} findingKey={findingKey} onDraft={onDraft} />
      )}
      {session.consent === undefined ? null : (
        <ConsentSheet
          preview={session.consent.preview}
          onCancel={session.closeConsent}
          onSend={() => {
            const question = session.consent?.question ?? '';
            session.closeConsent();
            void session.send(question, true).then((started) => {
              if (started) onDraft('');
              document.getElementById(ASK_FIELD_ID)?.focus();
            });
          }}
        />
      )}
    </Drawer>
  );
}

// Where the question goes, always in view, and "New conversation".
function PanelMeta({ status, session }: { status: AiStatus | undefined; session: AskSession }) {
  const t = useT();
  if (status === undefined) return null;
  const state = status.ready ? 'ready' : 'not_ready';
  const provider = !status.enabled
    ? t('ask.provider.off')
    : status.local
      ? t('ask.provider.local', { state })
      : t('ask.provider.hosted', { host: status.endpoint_host, state });
  const empty = session.turns.length === 0 && session.pending === undefined;
  return (
    <span className={styles.meta}>
      <span>{provider}</span>
      {session.ready ? (
        <button
          type="button"
          className="link-button"
          aria-disabled={empty || session.running}
          onClick={() => {
            if (empty) return;
            void session.startNew().then((started) => {
              if (started) document.getElementById(ASK_FIELD_ID)?.focus();
            });
          }}
        >
          {t('ask.newConversation')}
        </button>
      ) : null}
    </span>
  );
}

function AiOff() {
  const t = useT();
  return (
    <div className={styles.intro}>
      <p>{t('ask.off.intro')}</p>
      <p>{t('ask.off.needs')}</p>
      <p>
        <AppLink href={SETTINGS_HREF} className="button button-primary">
          {t('ask.off.setUp')}
        </AppLink>
      </p>
      <p className="small-note">{t('ask.off.rest')}</p>
    </div>
  );
}

// The assistant is on, but it has no model test for the current settings, or the model cannot give answers in the required format.
function NotReady({ status }: { status: AiStatus }) {
  const t = useT();
  const text = status.mode === 'not_available' ? t('ask.notAvailable') : t('ask.notTested');
  return (
    <div className={styles.intro}>
      <p>{status.reason ?? text}</p>
      {status.fix === undefined ? null : <p className="small-note">{status.fix}</p>}
      <p>
        <AppLink href={SETTINGS_HREF} className="button button-primary">
          {t('ask.openSettings')}
        </AppLink>
      </p>
    </div>
  );
}

interface ConversationProps {
  session: AskSession;
  findingKey: string | undefined;
  onDraft: (text: string) => void;
}

function Conversation({ session, findingKey, onDraft }: ConversationProps) {
  const t = useT();
  const actions = useEvidenceActions();
  const status = session.status.data;
  const pendingTurn = useRef<HTMLLIElement>(null);
  const lastTurn = useRef<HTMLLIElement>(null);
  const empty = session.turns.length === 0 && session.pending === undefined;
  const finding = useFinding(findingKey).data;
  const findingTitle = finding?.title;

  // A new question scrolls into view at the top of the panel, so its answer appears below it.
  const pendingJob = session.pending?.jobId;
  useEffect(() => {
    if (pendingJob !== undefined) pendingTurn.current?.scrollIntoView({ block: 'start' });
  }, [pendingJob]);
  // A new answer, and a panel that opens on a long conversation, show the latest turn from its question. A short
  // question at the end of the panel cannot scroll to the top, so without this the answer opens below the old one.
  const turnCount = session.turns.length;
  useEffect(() => {
    if (turnCount > 0) lastTurn.current?.scrollIntoView({ block: 'start' });
  }, [turnCount]);

  const sendAgain = (question: string) => {
    void session.send(question).then(() => {
      document.getElementById(ASK_FIELD_ID)?.focus();
    });
  };

  return (
    <>
      {status?.mode === 'guided' ? <p className={styles.providerNote}>{t('ask.guidedNote')}</p> : null}
      {empty ? (
        <section className={styles.intro} aria-labelledby="ask-try">
          <h3 id="ask-try" className={styles.partHeading}>
            {findingKey === undefined || findingTitle === undefined ? t('ask.try') : t('ask.tryFinding', { title: findingTitle })}
          </h3>
          <Suggestions session={session} findingKey={findingKey} savings={finding?.type === 'optimize'} onDraft={onDraft} />
          {/* The note can come after the suggestions show, so it goes below them and moves nothing. */}
          {session.ended ? <p className={styles.providerNote}>{t('ask.ended')}</p> : null}
        </section>
      ) : (
        <ol className={styles.conversation} aria-label={t('ask.conversation')}>
          {session.turns.map((turn, index) => {
            const latest = index === session.turns.length - 1 && session.pending === undefined;
            return (
              <li key={turn.log_id} ref={index === session.turns.length - 1 ? lastTurn : undefined} className={styles.turn}>
                <div className={styles.questionHead}>
                  <p className={styles.question}>{turn.question}</p>
                  <DataUsed periods={turn.periods} />
                </div>
                {/* The user can send only the latest question again, so an old failure does not offer an action that loses the place. */}
                <TurnResult
                  result={turn}
                  actions={actions}
                  onTryAgain={
                    latest
                      ? () => {
                          sendAgain(turn.question);
                        }
                      : undefined
                  }
                />
              </li>
            );
          })}
          {session.pending === undefined ? null : (
            <li ref={pendingTurn} className={styles.turn}>
              <div className={styles.questionHead}>
                {session.pending.question === undefined ? null : <p className={styles.question}>{session.pending.question}</p>}
                <DataUsed periods={session.pending.job?.ai_answer?.periods ?? []} />
              </div>
              <PendingResult
                job={session.pending.job}
                actions={actions}
                onStop={() => void session.stop()}
                onTryAgain={
                  session.pending.question === undefined
                    ? undefined
                    : () => {
                        sendAgain(session.pending?.question ?? '');
                      }
                }
              />
            </li>
          )}
        </ol>
      )}
      {session.loadError === null ? null : <ProblemNote error={session.loadError} />}
      {session.error === null ? null : <ProblemNote error={session.error} />}
    </>
  );
}

// The suggested questions. On a finding page they ask about that finding, and the question sends its key.
interface SuggestionsProps {
  session: AskSession;
  findingKey: string | undefined;
  savings: boolean;
  onDraft: (text: string) => void;
}

function Suggestions({ session, findingKey, savings, onDraft }: SuggestionsProps) {
  const t = useT();
  const suggestions = findingKey === undefined ? SUGGESTIONS : savings ? SAVINGS_FINDING_SUGGESTIONS : FINDING_SUGGESTIONS;
  return (
    <ul className={styles.suggestions}>
      {suggestions.map((id) => (
        <li key={id}>
          <button
            type="button"
            className={cx('button', styles.suggestion)}
            onClick={() => {
              void session.send(t(id)).then((started) => {
                if (started) onDraft('');
                document.getElementById(ASK_FIELD_ID)?.focus();
              });
            }}
          >
            {t(id)}
          </button>
        </li>
      ))}
    </ul>
  );
}

function PendingResult({
  job,
  actions,
  onStop,
  onTryAgain,
}: {
  job: Job | undefined;
  actions: EvidenceActions;
  onStop: () => void;
  onTryAgain: (() => void) | undefined;
}) {
  const t = useT();
  const focusAfter = useFocusAfterChange(job?.status);
  if (job === undefined || job.status === 'queued' || job.status === 'running') {
    return (
      <Progress
        job={job}
        onStop={() => {
          focusAfter(() => document.getElementById(ASK_FIELD_ID));
          onStop();
        }}
      />
    );
  }
  if (job.ai_answer !== undefined) return <TurnResult result={job.ai_answer} actions={actions} onTryAgain={onTryAgain} />;
  return (
    <div className={styles.answer}>
      {job.status === 'cancelled' ? <p>{t('ask.stopped')}</p> : job.error === undefined ? null : <JobErrorNote error={job.error} />}
      <TryAgain onTryAgain={onTryAgain} />
    </div>
  );
}

// Three fixed lines, so the block keeps its height while the steps change.
function Progress({ job, onStop }: { job: Job | undefined; onStop: () => void }) {
  const t = useT();
  const headingId = useId();
  const step = currentStep(job);
  return (
    <div className={styles.progress} role="group" aria-labelledby={headingId} aria-busy="true">
      <div className={styles.progressHead}>
        <span id={headingId}>{t('ask.running')}</span>
        <button type="button" className="button" onClick={onStop}>
          {t('ask.stop')}
        </button>
      </div>
      <ol className={styles.steps}>
        {ANSWER_STEPS.map((item, index) => {
          const state = index < step ? 'done' : index === step ? 'current' : 'waiting';
          return (
            <li
              key={item.message}
              className={cx(styles.step, state === 'done' && styles.stepDone, state === 'current' && styles.stepCurrent)}
              aria-current={state === 'current' ? 'step' : undefined}
            >
              <span className={styles.stepMark} aria-hidden="true" />
              <span>
                {t(item.label)}
                <span className="sr-only">{`, ${t(state === 'done' ? 'ask.step.done' : state === 'current' ? 'ask.step.current' : 'ask.step.waiting')}`}</span>
              </span>
            </li>
          );
        })}
      </ol>
    </div>
  );
}

function TurnResult({ result, actions, onTryAgain }: { result: AiAnswerResult; actions: EvidenceActions; onTryAgain: (() => void) | undefined }) {
  const t = useT();
  if (result.status === 'answered' && result.answer !== undefined) {
    return <AnswerView result={result} answer={result.answer} actions={actions} />;
  }
  return (
    <div className={styles.answer}>
      {result.status === 'invalid' ? (
        <p>{t('ask.invalid')}</p>
      ) : result.status === 'cancelled' ? (
        <p>{t('ask.stoppedSent')}</p>
      ) : (
        <div className={styles.failure} role="alert">
          <p>{result.error ?? t('ask.failed')}</p>
          {result.fix === undefined ? null : <p className="small-note">{result.fix}</p>}
          {/* The user fixes a failure of the AI provider, such as a wrong key or an address that does not answer, in Settings. */}
          <p>
            <AppLink href={SETTINGS_HREF}>{t('ask.openSettings')}</AppLink>
          </p>
        </div>
      )}
      <EvidenceList evidence={result.evidence} actions={actions} />
      <TryAgain onTryAgain={onTryAgain} />
    </div>
  );
}

function TryAgain({ onTryAgain }: { onTryAgain: (() => void) | undefined }) {
  const t = useT();
  if (onTryAgain === undefined) return null;
  return (
    <div>
      <button type="button" className="button" onClick={onTryAgain}>
        {t('ask.tryAgain')}
      </button>
    </div>
  );
}

// The questions about the finding stay at hand above the field. "New conversation" is in the header, once.
function FindingPrompt({ session, findingKey, onDraft }: { session: AskSession; findingKey: string; onDraft: (text: string) => void }) {
  const t = useT();
  const finding = useFinding(findingKey).data;
  const title = finding?.title;
  return (
    <div className={styles.findingPrompt}>
      <p className="small-note">{title === undefined ? t('ask.aboutFinding') : t('ask.aboutNamedFinding', { title })}</p>
      <Suggestions session={session} findingKey={findingKey} savings={finding?.type === 'optimize'} onDraft={onDraft} />
    </div>
  );
}

// The question field stays at the bottom of the panel. Enter sends, and Shift+Enter makes a new line.
function Composer({
  session,
  draft,
  onDraft,
  findingKey,
}: {
  session: AskSession;
  draft: string;
  onDraft: (text: string) => void;
  findingKey: string | undefined;
}) {
  const t = useT();
  const noteId = useId();
  const left = MAX_QUESTION_LENGTH - draft.length;
  const problem = session.fieldProblem;
  const help = left < COUNT_FROM ? t('ask.charactersLeft', { count: Math.max(0, left) }) : t('ask.fieldHelp');
  const empty = session.turns.length === 0 && session.pending === undefined;
  const full = session.conversationFull;
  const { asked, limit } = session.questionCount;
  const startNew = () => {
    void session.startNew().then((started) => {
      if (started) document.getElementById(ASK_FIELD_ID)?.focus();
    });
  };
  // A full conversation disables the field. When a new conversation enables it again, focus returns to it.
  const wasFull = useRef(full);
  useEffect(() => {
    if (wasFull.current && !full) document.getElementById(ASK_FIELD_ID)?.focus();
    wasFull.current = full;
  }, [full]);

  const submit = () => {
    void session.send(draft).then((started) => {
      if (started) onDraft('');
    });
  };
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key !== 'Enter' || event.shiftKey || event.nativeEvent.isComposing) return;
    event.preventDefault();
    submit();
  };

  return (
    <form
      className={styles.composer}
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
      noValidate
    >
      {/* After "Ask about this" on a finding, the questions about the finding stay at hand above the field. */}
      {findingKey === undefined || empty ? null : <FindingPrompt session={session} findingKey={findingKey} onDraft={onDraft} />}
      <label htmlFor={ASK_FIELD_ID} className="sr-only">
        {t('ask.field')}
      </label>
      <textarea
        id={ASK_FIELD_ID}
        className={cx('input', styles.field)}
        disabled={full}
        rows={3}
        maxLength={MAX_QUESTION_LENGTH}
        placeholder={t('ask.field')}
        value={draft}
        aria-invalid={problem !== undefined}
        aria-describedby={noteId}
        onKeyDown={onKeyDown}
        onChange={(event) => {
          onDraft(event.target.value);
          if (problem !== undefined) session.clearFieldProblem();
        }}
      />
      <div className={styles.composerRow}>
        {/* The help, the error, and the limit share one place of two lines, so the footer keeps its height. */}
        <div className={styles.fieldNote} id={noteId}>
          <div className={cx(styles.noteLines, (problem !== undefined || full) && styles.hiddenNote)}>
            <p className="small-note">{help}</p>
            <p className="small-note">{t('ask.questionCount', { number: Math.min(asked + 1, limit), limit })}</p>
          </div>
          {problem === undefined ? null : <p className="field-error">{t(problem)}</p>}
          <div className={cx(styles.noteLines, (!full || problem !== undefined) && styles.hiddenNote)} aria-hidden={!full}>
            <p className="small-note">{t('ask.full')}</p>
            <p className="small-note">{t('ask.fullCount', { limit })}</p>
          </div>
        </div>
        {/* A full conversation takes no more questions, so the place of Send starts a new one. */}
        {full ? (
          <button type="button" className={cx('button button-primary', styles.sendButton)} onClick={startNew}>
            {t('ask.newConversation')}
          </button>
        ) : (
          // aria-disabled keeps focus on the button while a question runs.
          <button type="submit" className={cx('button button-primary', styles.sendButton)} aria-disabled={session.sending || session.running}>
            {t('ask.send')}
          </button>
        )}
      </div>
    </form>
  );
}
