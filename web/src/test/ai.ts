import type { AiAnswerResult, AiConversation, AiSettingsResponse, AiStatus, Job } from '../api/types.ts';

export function aiStatus(patch: Partial<AiStatus> = {}): AiStatus {
  return {
    ready: true,
    enabled: true,
    local: true,
    endpoint_host: '127.0.0.1:11434',
    model: 'llama3.1:8b',
    mode: 'tool',
    tested_at: '2026-10-20T09:00:00Z',
    api_key_store: 'none',
    api_key_other_host: false,
    consent_needed: false,
    ...patch,
  };
}

export const AI_OFF: AiStatus = aiStatus({
  ready: false,
  enabled: false,
  mode: 'not_tested',
  model: '',
  reason: 'The AI assistant is off.',
});

export function aiSettings(patch: Partial<AiSettingsResponse> = {}): AiSettingsResponse {
  return {
    enabled: false,
    endpoint: 'http://127.0.0.1:11434/v1',
    model: '',
    share_account_ids: false,
    share_resource_ids: false,
    tag_keys: ['env', 'environment', 'team', 'project', 'app', 'application'],
    ask_before_new_provider: true,
    context_tokens: 8192,
    answer_tokens: 1024,
    request_timeout_seconds: 120,
    api_key_set: false,
    api_key_store: 'none',
    api_key_other_host: false,
    ...patch,
  };
}

export function conversation(patch: Partial<AiConversation> = {}): AiConversation {
  return {
    id: 'c1',
    created_at: '2026-10-24T09:00:00Z',
    endpoint_host: '127.0.0.1:11434',
    model: 'llama3.1:8b',
    mode: 'tool',
    question_count: 0,
    question_limit: 10,
    turns: [],
    ...patch,
  };
}

export const text = (value: string) => ({ text: value, parts: [{ text: value }] });

export function answered(patch: Partial<AiAnswerResult> = {}): AiAnswerResult {
  return {
    log_id: 'log-1',
    conversation_id: 'c1',
    turn: 1,
    at: '2026-10-24T09:01:00Z',
    question: 'Why did spending increase this month?',
    sent_question: 'Why did spending increase this month?',
    mode: 'tool',
    status: 'answered',
    left_out: 1,
    answer: {
      facts: [
        {
          text: 'Cost rose 312.00 USD (+18 %).',
          parts: [{ text: 'Cost rose ' }, { text: '312.00 USD' }, { text: ' (' }, { text: '+18 %', not_in_evidence: true }, { text: ').' }],
          evidence: ['E1', 'F1'],
        },
      ],
      possible_causes: [{ ...text('Log volume may be growing.'), evidence: ['E1'], test: text('compare stored bytes by week.') }],
      unknowns: [text('The retention setting of the bucket.')],
      next_steps: [],
    },
    evidence: [
      {
        id: 'E1',
        label: 'Total cost, September 2026',
        value: '2,045.00 USD',
        query_ref: {
          function: 'summary',
          params: { period: { from: '2026-09-01', to: '2026-09-30' }, measure: 'effective', scope: { currencies: ['USD'] } },
        },
      },
      { id: 'F1', label: 'Object Storage grew 42 % in 3 weeks', finding_key: 'abc123' },
    ],
    periods: [{ period: { from: '2026-09-01', to: '2026-09-30' }, compared_with: { from: '2026-08-01', to: '2026-08-31' } }],
    ...patch,
  };
}

export function answerJob(patch: Partial<Job> = {}): Job {
  return {
    id: 'job-1',
    kind: 'ai_answer',
    status: 'running',
    progress: 40,
    message: 'Waiting for the model',
    created_at: '2026-10-24T09:00:30Z',
    ...patch,
  };
}
