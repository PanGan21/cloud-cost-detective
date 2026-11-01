import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import { keys, useAiStatus, useJob } from '../../api/queries.ts';
import { isJobDone, type AiConversation, type AiConversationList, type AiPreview, type Job } from '../../api/types.ts';
import type { MessageId } from '../../i18n/messages.ts';
import { MAX_QUESTION_LENGTH, QUESTION_LIMIT } from './askText.ts';

// A question that this window sent. Its job holds the answer until the conversation lists it as a turn.
// A question that runs after a reload has no text here, so the panel shows its progress only.
export interface Pending {
  question: string | undefined;
  jobId: string;
  conversationId: string;
  // The turns of the conversation when the question started. A stopped question has no answer to match, so a new
  // turn after the end of its job is its turn.
  turnsBefore: number;
}

export interface Consent {
  question: string;
  preview: AiPreview;
}

// After Stop, the panel reads the job this many times, this many milliseconds apart, until it ends.
const STOP_READS = 10;
const STOP_READ_MS = 100;

export type FieldProblem = Extract<MessageId, 'ask.error.empty' | 'ask.error.tooLong' | 'ask.conversationFull' | 'ask.error.running'>;

function isConsentRequired(error: unknown): boolean {
  return error instanceof ApiError && error.status === 409 && error.problem?.type === 'consent-required';
}

function withConversation(list: AiConversationList | undefined, conversation: AiConversation): AiConversationList {
  const others = (list?.conversations ?? []).filter((item) => item.id !== conversation.id);
  return { conversations: [conversation, ...others] };
}

// The state of the Ask panel: the AI status, the latest conversation, and the question that runs. It lives in the
// app shell, so a closed panel keeps the conversation and a running question (section 13.5.7).
// `active` is false until the panel opens the first time, so a page with no panel asks the server for nothing.
export function useAskSession(active: boolean, findingKey: string | undefined) {
  const client = useQueryClient();
  const status = useAiStatus(active);
  const ready = status.data?.ready === true;
  const conversations = useQuery({ queryKey: keys.aiConversations, queryFn: api.aiConversations, enabled: active && ready });
  const latest = conversations.data?.conversations[0];
  // A change to the AI settings ends a conversation. The next question then starts a new one. A conversation with
  // another provider, model, or mode than the status has ended too, also before the server marks it.
  const settings = status.data;
  const ended =
    latest !== undefined &&
    (latest.ended_at !== undefined ||
      (settings !== undefined &&
        (latest.endpoint_host !== settings.endpoint_host || latest.model !== settings.model || latest.mode !== settings.mode)));
  const current = ended ? undefined : latest;
  // The note that a conversation ended is only for a conversation that this panel showed. A fresh panel just starts a new one.
  const [shownId, setShownId] = useState<string | undefined>(undefined);
  if (current !== undefined && current.id !== shownId) setShownId(current.id);
  const endedShown = ended && latest.id === shownId;
  const conversation = useQuery({
    queryKey: keys.aiConversation(current?.id ?? ''),
    queryFn: () => api.aiConversation(current?.id ?? ''),
    enabled: current !== undefined,
  });
  const turns = conversation.data?.turns ?? [];

  const [pending, setPending] = useState<Pending | undefined>(undefined);
  const [consent, setConsent] = useState<Consent | undefined>(undefined);
  const [sending, setSending] = useState(false);
  const inFlight = useRef(false);
  const [error, setError] = useState<unknown>(null);
  const [fieldProblem, setFieldProblem] = useState<FieldProblem | undefined>(undefined);

  // A question of a conversation that ended, for example after a change of model, no longer shows.
  const ownPending = pending !== undefined && pending.conversationId === current?.id ? pending : undefined;
  const runningJobId = ownPending?.jobId ?? current?.running_job_id;
  const job = useJob(runningJobId).data;
  const jobDone = job !== undefined && isJobDone(job);
  const running = runningJobId !== undefined && !jobDone;
  // The turn of the pending question, once the conversation lists it. Until then the job result shows.
  const listed =
    jobDone &&
    (turns.some((turn) => turn.log_id === job.ai_answer?.log_id) || (ownPending !== undefined && turns.length > ownPending.turnsBefore));
  const shownPending: (Pending & { job: Job | undefined }) | undefined =
    runningJobId === undefined || listed
      ? undefined
      : { question: ownPending?.question, jobId: runningJobId, conversationId: current?.id ?? '', turnsBefore: ownPending?.turnsBefore ?? 0, job };

  // When the answer is in, the conversation and the AI log have a new turn.
  useEffect(() => {
    if (!jobDone) return;
    void client.invalidateQueries({ queryKey: keys.aiConversations });
    void client.invalidateQueries({ queryKey: keys.aiLog });
  }, [jobDone, client]);

  const conversationFull = current !== undefined && current.question_count >= current.question_limit;
  // The questions of the conversation so far, also one that runs now and is not a turn yet. A question with no answer
  // does not count, so that "Try again" does not use one of the questions (section 5.8.5).
  const answered = turns.filter((turn) => turn.status === 'answered').length;
  const questionCount = {
    asked: Math.max(current?.question_count ?? 0, answered + (shownPending === undefined ? 0 : 1)),
    limit: current?.question_limit ?? QUESTION_LIMIT,
  };

  const ask = async (question: string, accept: boolean): Promise<boolean> => {
    let target = current;
    let turnsBefore = turns.length;
    if (target === undefined) {
      turnsBefore = 0;
      const created = await api.createAiConversation();
      client.setQueryData<AiConversationList>(keys.aiConversations, (list) => withConversation(list, created));
      client.setQueryData(keys.aiConversation(created.id), created);
      target = created;
    }
    const accepted = await api.askAi(target.id, {
      question,
      ...(findingKey === undefined ? {} : { finding_key: findingKey }),
      ...(accept ? { accept_provider: true } : {}),
    });
    client.setQueryData(keys.job(accepted.job.id), accepted.job);
    setPending({ question, jobId: accepted.job.id, conversationId: target.id, turnsBefore });
    if (accept) await client.invalidateQueries({ queryKey: keys.aiStatus });
    return true;
  };

  const showConsent = async (question: string): Promise<boolean> => {
    const preview = await api.previewAiQuestion({ question, ...(findingKey === undefined ? {} : { finding_key: findingKey }) });
    if (!preview.consent_needed) return ask(question, false);
    setConsent({ question, preview });
    return false;
  };

  // Sends a question. It gives true when the question runs now, so the panel can clear the field.
  // A second Enter before the first send ends must not start a second conversation, so the flag is a ref.
  // Until the conversations load, the panel cannot know the conversation, so the question waits in the field.
  const send = async (text: string, accept = false): Promise<boolean> => {
    const question = text.trim();
    setFieldProblem(undefined);
    if (inFlight.current || conversations.isPending) return false;
    if (question === '') return problem('ask.error.empty');
    if (question.length > MAX_QUESTION_LENGTH) return problem('ask.error.tooLong');
    if (running) return problem('ask.error.running');
    if (conversationFull) return problem('ask.conversationFull');
    inFlight.current = true;
    setSending(true);
    setError(null);
    try {
      if (!accept && status.data?.consent_needed === true) return await showConsent(question);
      return await ask(question, accept);
    } catch (failure) {
      if (!accept && isConsentRequired(failure)) {
        try {
          return await showConsent(question);
        } catch (previewFailure) {
          setError(previewFailure);
          return false;
        }
      }
      // A conflict can mean that a change of settings ended the conversation. The list then shows it, and the next
      // question starts a new conversation.
      if (failure instanceof ApiError && failure.status === 409) void client.invalidateQueries({ queryKey: keys.aiConversations });
      setError(failure);
      return false;
    } finally {
      inFlight.current = false;
      setSending(false);
    }
  };

  function problem(id: FieldProblem): false {
    setFieldProblem(id);
    return false;
  }

  // A stopped job ends within moments. The panel reads it again at once, and does not wait for the next poll. The stop
  // worked when the cancel answered, so a failed read only leaves the job to the usual poll.
  const stop = async () => {
    if (runningJobId === undefined) return;
    let stopped: Job;
    try {
      stopped = await api.cancelJob(runningJobId);
    } catch (failure) {
      setError(failure);
      return;
    }
    client.setQueryData(keys.job(runningJobId), stopped);
    for (let tries = 0; !isJobDone(stopped) && tries < STOP_READS; tries += 1) {
      await new Promise((resolve) => setTimeout(resolve, STOP_READ_MS));
      try {
        stopped = await api.job(runningJobId);
      } catch {
        return;
      }
      client.setQueryData(keys.job(runningJobId), stopped);
    }
  };

  const startNew = async () => {
    if (running) return problem('ask.error.running');
    setError(null);
    setFieldProblem(undefined);
    try {
      const created = await api.createAiConversation();
      client.setQueryData<AiConversationList>(keys.aiConversations, (list) => withConversation(list, created));
      client.setQueryData(keys.aiConversation(created.id), created);
      setPending(undefined);
      return true;
    } catch (failure) {
      setError(failure);
      return false;
    }
  };

  return {
    status,
    ready,
    conversation,
    turns,
    pending: shownPending,
    running,
    sending,
    consent,
    closeConsent: () => {
      setConsent(undefined);
    },
    conversationFull,
    questionCount,
    ended: endedShown,
    loadError: conversations.error ?? conversation.error,
    error,
    fieldProblem,
    clearFieldProblem: () => {
      setFieldProblem(undefined);
    },
    send,
    stop,
    startNew,
  };
}

export type AskSession = ReturnType<typeof useAskSession>;
