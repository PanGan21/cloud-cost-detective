import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { AiConversation, Job } from '../../api/types.ts';
import { decodeRecordsTarget, decodeSamplesTarget } from '../../state/records.ts';
import { AI_OFF, aiStatus, answered, answerJob, conversation, text } from '../../test/ai.ts';
import { retentionDetail } from '../../test/findings.ts';
import { renderWithApp } from '../../test/render.tsx';
import { RecordsDrawer } from '../RecordsDrawer.tsx';
import { AskPanel } from './AskPanel.tsx';

beforeEach(() => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus());
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [] });
  vi.spyOn(api, 'createAiConversation').mockResolvedValue(conversation());
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation());
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [], count: 0, size_bytes: 0 });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function renderPanel(path = '/?ask=1') {
  return renderWithApp(
    <>
      <AskPanel />
      <RecordsDrawer />
    </>,
    { path },
  );
}

async function field(): Promise<HTMLTextAreaElement> {
  return screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'Ask a question about your costs' });
}

// The job of the question runs, then ends with `done`.
function answerFlow(done: Partial<Job>) {
  const ask = vi.spyOn(api, 'askAi').mockImplementation(() => {
    // From now on the server lists the conversation with its question.
    vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 1 })] });
    return Promise.resolve({ job: answerJob() });
  });
  let state: Job = answerJob();
  vi.spyOn(api, 'job').mockImplementation(() => Promise.resolve(state));
  return {
    ask,
    finish: () => {
      state = answerJob({ status: 'succeeded', progress: 100, message: 'Done', ...done });
    },
  };
}

test('when AI is off, explains the feature and links to Settings', async () => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(AI_OFF);
  renderPanel();
  const link = await screen.findByRole('link', { name: 'Configure AI in Settings' });
  expect(link.getAttribute('href')).toBe('/settings#ai');
  expect(screen.getByText('Everything else works without it.')).toBeDefined();
  expect(screen.getByText('AI is off')).toBeDefined();
  expect(screen.queryByRole('textbox')).toBeNull();
});

test('an untested model says why and links to Settings', async () => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(
    aiStatus({ ready: false, mode: 'not_tested', reason: 'The model is not tested.', fix: 'Save and test the model in Settings.' }),
  );
  renderPanel();
  expect(await screen.findByText('The model is not tested.')).toBeDefined();
  expect(screen.getByText('Save and test the model in Settings.')).toBeDefined();
  expect(screen.getByRole('link', { name: 'Open AI settings' }).getAttribute('href')).toBe('/settings#ai');
  expect(screen.queryByRole('textbox')).toBeNull();
});

test('the empty panel shows where questions go, the guided note, and the suggested questions', async () => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus({ local: false, endpoint_host: 'api.example.com', mode: 'guided' }));
  renderPanel();
  expect(await screen.findByText('Hosted: api.example.com')).toBeDefined();
  expect(screen.getByText('This model cannot get data itself. The tool gives it the data for each type of question.')).toBeDefined();
  for (const question of [
    'Why did spending change last month?',
    'Which services explain the change?',
    'What should I check first?',
    'What data is missing?',
    'Where can we save money?',
  ]) {
    expect(screen.getByRole('button', { name: question })).toBeDefined();
  }
  await waitFor(() => {
    expect(document.activeElement?.id).toBe('ask-question');
  });
});

test('on a finding page, offers the questions about the finding and sends its key', async () => {
  const { ask, finish } = answerFlow({});
  renderPanel('/findings/abc123?ask=1');
  expect(await screen.findByText('On this computer: on')).toBeDefined();
  expect(screen.queryByRole('button', { name: 'What data is missing?' })).toBeNull();
  await userEvent.click(screen.getByRole('button', { name: 'Why did this happen?' }));
  await waitFor(() => {
    expect(ask).toHaveBeenCalledWith('c1', { question: 'Why did this happen?', finding_key: 'abc123' });
  });
  expect(document.activeElement?.id).toBe('ask-question');
  finish();
});

test('Shift+Enter makes a new line, Enter sends, and focus stays in the field', async () => {
  const { ask } = answerFlow({});
  renderPanel();
  const input = await field();
  await userEvent.type(input, 'Why{Shift>}{Enter}{/Shift}now');
  expect(input.value).toBe('Why\nnow');
  expect(ask).not.toHaveBeenCalled();
  await userEvent.keyboard('{Enter}');
  await waitFor(() => {
    expect(ask).toHaveBeenCalledWith('c1', { question: 'Why\nnow' });
  });
  expect(input.value).toBe('');
  expect(document.activeElement).toBe(input);
});

test('an empty question is not sent and the field says why', async () => {
  const ask = vi.spyOn(api, 'askAi');
  renderPanel();
  const input = await field();
  await userEvent.type(input, '   {Enter}');
  expect(ask).not.toHaveBeenCalled();
  expect(screen.getByText('Type a question first.')).toBeDefined();
  expect(input.getAttribute('aria-invalid')).toBe('true');
});

test('shows the three steps while the answer runs, and Stop cancels the job', async () => {
  const { ask } = answerFlow({});
  const cancel = vi.spyOn(api, 'cancelJob').mockResolvedValue(answerJob({ status: 'cancelled' }));
  renderPanel();
  await userEvent.type(await field(), 'Why did spending increase?{Enter}');
  await waitFor(() => {
    expect(ask).toHaveBeenCalled();
  });
  const progress = await screen.findByRole('group', { name: 'Working on the answer' });
  const steps = within(progress).getAllByRole('listitem');
  expect(steps.map((step) => step.textContent)).toEqual([
    'Getting evidence, Done',
    'Waiting for the model, In progress',
    'Validating the answer, Not started',
  ]);
  expect(screen.getByText('Why did spending increase?')).toBeDefined();
  await userEvent.click(within(progress).getByRole('button', { name: 'Stop' }));
  expect(cancel).toHaveBeenCalledWith('job-1');
  expect(await screen.findByText('Stopped. There is no answer.')).toBeDefined();
  expect(screen.getByRole('button', { name: 'Try again' })).toBeDefined();
});

test('the answer replaces the progress block with the four sections, marks, and the live message', async () => {
  const { finish } = answerFlow({ ai_answer: answered() });
  renderPanel();
  await userEvent.type(await field(), 'Why did spending increase this month?{Enter}');
  await screen.findByRole('group', { name: 'Working on the answer' });
  finish();
  expect(await screen.findByRole('heading', { name: 'From your data' }, { timeout: 3000 })).toBeDefined();
  expect(screen.queryByRole('group', { name: 'Working on the answer' })).toBeNull();
  for (const heading of ['Possible causes', 'Not known']) {
    expect(screen.getByRole('heading', { name: heading })).toBeDefined();
  }
  // A section with no items does not show.
  expect(screen.queryByRole('heading', { name: 'Next steps' })).toBeNull();
  // The question says which months the answer compares.
  expect(screen.getByText('Data used: September 2026 compared with August 2026')).toBeDefined();
  // A number stays on one line with its unit.
  expect(screen.getByText('312.00\u00a0USD', { normalizer: (value) => value })).toBeDefined();
  // The mark is visible as a tag after the number, for touch and keyboard users too, and a legend explains it.
  const tag = screen.getByText('not in evidence');
  expect(tag.parentElement?.textContent).toBe('+18\u00a0% not in evidence');
  expect(screen.getByText(/A number marked “not in evidence” does not match/)).toBeDefined();
  expect(screen.getByText('The tool removed 1 statement. It did not cite valid evidence.')).toBeDefined();
  expect(screen.getByText('Log volume may be growing.').closest('li')?.textContent).toContain('Test it: compare stored bytes by week.');
  expect(within(screen.getByRole('dialog', { name: 'Ask' })).getByRole('status').textContent).toBe('Answer ready.');
  expect(screen.getByRole('button', { name: 'Open finding F1: Object Storage grew 42 % in 3 weeks' })).toBeDefined();
});

test('an E-link opens the records above the panel, and Escape gives focus back to the link', async () => {
  vi.spyOn(api, 'records').mockResolvedValue({ records: [], sources: [], total_count: 0, query_ref: { function: 'records', params: {} } });
  const turn = answered();
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 1 })] });
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation({ question_count: 1, turns: [turn] }));
  const { router } = renderPanel();
  const chips = await screen.findAllByRole('button', { name: 'Open evidence E1: Total cost, September 2026' });
  const chip = chips[0];
  if (chip === undefined) throw new Error('No E1 link.');
  await userEvent.click(chip);
  expect(router.state.location.search).toMatchObject({ ask: '1' });
  expect(typeof (router.state.location.search as Record<string, unknown>).records).toBe('string');
  expect(await screen.findByRole('heading', { name: 'Total cost, September 2026' })).toBeDefined();
  // A press inside the records drawer does not close the panel under it.
  await userEvent.click(screen.getByText('No active cost records in this period.'));
  expect(router.state.location.search).toMatchObject({ ask: '1' });
  await userEvent.keyboard('{Escape}');
  await waitFor(() => {
    expect(router.state.location.search).toEqual({ ask: '1' });
  });
  expect(document.activeElement).toBe(chip);
  expect(screen.getByRole('dialog', { name: 'Ask' })).toBeDefined();
});

test('E-links of metric samples and of a unit cost open the same records as on the finding page', async () => {
  vi.spyOn(api, 'metricSamples').mockResolvedValue({ samples: [], total_count: 0 } as never);
  vi.spyOn(api, 'records').mockResolvedValue({ records: [], sources: [], total_count: 0, query_ref: { function: 'records', params: {} } });
  const period = { from: '2026-09-01', to: '2026-09-30' };
  const scope = { currencies: ['USD'], filters: [{ dimension: 'charge_category', values: ['usage'] }, { dimension: 'resource', values: ['chat-prod'] }] };
  const turn = answered({
    answer: { facts: [{ ...text('The CPU p95 is 18 % and a token costs 1.56 USD.'), evidence: ['E1', 'E2'] }], possible_causes: [], unknowns: [], next_steps: [] },
    evidence: [
      {
        id: 'E1',
        label: 'cpu_utilization_pct of i-web-2, Sep 1 to 30, 2026',
        value: 'p95 18 %',
        query_ref: { function: 'metric_samples', params: { resource: 'i-web-2', metric: 'cpu_utilization_pct', period, limit: 100 } },
      },
      {
        id: 'E2',
        label: 'Cost per 1 million tokens, Sep 1 to 30, 2026, in USD',
        value: '1.56 USD per 1 million tokens',
        query_ref: { function: 'unit_cost', params: { scope, period, driver: 'inference_tokens' } },
      },
    ],
  });
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 1 })] });
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation({ question_count: 1, turns: [turn] }));
  const { router } = renderPanel();
  const records = () => String((router.state.location.search as Record<string, unknown>).records);
  await userEvent.click(await screen.findByRole('button', { name: 'Open evidence E1: cpu_utilization_pct of i-web-2, Sep 1 to 30, 2026' }));
  expect(decodeSamplesTarget(records())).toMatchObject({ kind: 'metric_samples', request: { resource: 'i-web-2', metric: 'cpu_utilization_pct', period } });
  await userEvent.keyboard('{Escape}');
  await waitFor(() => {
    expect(router.state.location.search).toEqual({ ask: '1' });
  });
  await userEvent.click(screen.getByRole('button', { name: 'Open evidence E2: Cost per 1 million tokens, Sep 1 to 30, 2026, in USD' }));
  expect(decodeRecordsTarget(records())).toMatchObject({ scope, periods: [period] });
});

test('a model with no valid answer shows the error, the evidence, and Try again', async () => {
  const turn = answered({ status: 'invalid', error: 'The answer was not valid JSON.' });
  delete turn.answer;
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 1 })] });
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation({ question_count: 1, turns: [turn] }));
  const { ask } = answerFlow({});
  renderPanel();
  expect(
    await screen.findByText('The model did not return a valid answer. The evidence is below. Try again or rephrase the question.'),
  ).toBeDefined();
  expect(screen.getByText('Total cost, September 2026')).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
  await waitFor(() => {
    expect(ask).toHaveBeenCalledWith('c1', { question: 'Why did spending increase this month?' });
  });
});

test('before the first question to a new hosted endpoint, the consent sheet shows what is sent', async () => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus({ local: false, endpoint_host: 'api.example.com', consent_needed: true }));
  const preview = vi.spyOn(api, 'previewAiQuestion').mockResolvedValue({
    endpoint_host: 'api.example.com',
    local: false,
    consent_needed: true,
    mode: 'tool',
    question: 'Why did account-1 cost more?',
    sends: ['Aggregated costs by service for 2 periods (14 rows)'],
    not_sent: ['Billing rows', 'Account IDs (shown as account-1)'],
    tools: [
      { name: 'get_breakdown', label: 'Cost split by service', sends: 'Rows with a key and an amount' },
      { name: 'get_trend', label: 'Cost for each day', sends: 'Cost for each day, at most 50 points' },
    ],
  });
  const { ask } = answerFlow({});
  renderPanel();
  await userEvent.type(await field(), 'Why did 123456789012 cost more?{Enter}');
  const sheet = await screen.findByRole('dialog', { name: 'Before you send' });
  expect(preview).toHaveBeenCalledWith({ question: 'Why did 123456789012 cost more?' });
  expect(ask).not.toHaveBeenCalled();
  expect(within(sheet).getByText('This question sends the following to api.example.com:')).toBeDefined();
  expect(within(sheet).getByText('Question: “Why did account-1 cost more?”', { exact: false })).toBeDefined();
  expect(within(sheet).getByText('account-1 stand for names that the tool does not share.')).toBeDefined();
  expect(within(sheet).getByText('Billing rows')).toBeDefined();
  await userEvent.click(within(sheet).getByRole('button', { name: 'Show full data' }));
  // Each item says what the model can ask for, once.
  expect(within(sheet).getByText('Rows with a key and an amount')).toBeDefined();
  expect(within(sheet).queryByText(/Cost split by service/)).toBeNull();
  await userEvent.click(within(sheet).getByRole('button', { name: 'Send' }));
  await waitFor(() => {
    expect(ask).toHaveBeenCalledWith('c1', { question: 'Why did 123456789012 cost more?', accept_provider: true });
  });
  expect(screen.queryByRole('dialog', { name: 'Before you send' })).toBeNull();
});

test('Cancel on the consent sheet sends nothing and keeps the question', async () => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus({ local: false, endpoint_host: 'api.example.com', consent_needed: true }));
  vi.spyOn(api, 'previewAiQuestion').mockResolvedValue({
    endpoint_host: 'api.example.com',
    local: false,
    consent_needed: true,
    mode: 'guided',
    question: 'What data is missing?',
    sends: ['Coverage of the data'],
    not_sent: [],
    tools: [],
    evidence: '{"E1":"coverage"}',
  });
  const ask = vi.spyOn(api, 'askAi');
  renderPanel();
  const input = await field();
  await userEvent.type(input, 'What data is missing?{Enter}');
  const sheet = await screen.findByRole('dialog', { name: 'Before you send' });
  await userEvent.click(within(sheet).getByRole('button', { name: 'Show full data' }));
  expect(within(sheet).getByText('{"E1":"coverage"}')).toBeDefined();
  await userEvent.keyboard('{Escape}');
  expect(screen.queryByRole('dialog', { name: 'Before you send' })).toBeNull();
  expect(ask).not.toHaveBeenCalled();
  expect(input.value).toBe('What data is missing?');
  // The panel stays open under the sheet.
  expect(screen.getByRole('dialog', { name: 'Ask' })).toBeDefined();
});

test('a consent-required answer from the server shows the sheet too', async () => {
  vi.spyOn(api, 'askAi').mockRejectedValue(
    new ApiError('problem', 409, { type: 'consent-required', title: 'Conflict', status: 409, detail: 'Consent needed.' }),
  );
  const preview = vi.spyOn(api, 'previewAiQuestion').mockResolvedValue({
    endpoint_host: 'api.example.com',
    local: false,
    consent_needed: true,
    mode: 'tool',
    question: 'Why?',
    sends: [],
    not_sent: [],
    tools: [],
  });
  renderPanel();
  await userEvent.type(await field(), 'Why?{Enter}');
  expect(await screen.findByRole('dialog', { name: 'Before you send' })).toBeDefined();
  expect(preview).toHaveBeenCalled();
});

test('a full conversation asks for a new one, and New conversation starts it', async () => {
  const full: AiConversation = conversation({ question_count: 10, turns: [answered()] });
  const fresh = conversation({ id: 'c2' });
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [full] });
  vi.spyOn(api, 'aiConversation').mockImplementation((id) => Promise.resolve(id === 'c2' ? fresh : full));
  const created = vi.spyOn(api, 'createAiConversation').mockResolvedValue(fresh);
  const ask = vi.spyOn(api, 'askAi');
  renderPanel();
  const input = await field();
  // The limit takes the place of the help under the field, so the footer keeps its height.
  const limit = await screen.findByText('This conversation is full.');
  expect(limit.closest('[id]')?.id).toBe(input.getAttribute('aria-describedby'));
  // The field takes no more questions, and the place of Send starts a new conversation.
  expect(input.disabled).toBe(true);
  expect(screen.queryByRole('button', { name: 'Send' })).toBeNull();
  const form = input.closest('form');
  if (form === null) throw new Error('No question form.');
  await userEvent.click(within(form).getByRole('button', { name: 'New conversation' }));
  expect(ask).not.toHaveBeenCalled();
  expect(created).toHaveBeenCalled();
  expect(await screen.findByRole('button', { name: 'What data is missing?' })).toBeDefined();
  expect(input.disabled).toBe(false);
  expect(document.activeElement).toBe(input);
});

test('Escape closes the panel, and the URL loses ask', async () => {
  const { router } = renderPanel();
  await field();
  await userEvent.keyboard('{Escape}');
  await waitFor(() => {
    expect(router.state.location.search).toEqual({});
  });
  expect(screen.queryByRole('dialog', { name: 'Ask' })).toBeNull();
});

test('a press outside closes the panel', async () => {
  const { router } = renderWithApp(
    <>
      <p>Page</p>
      <AskPanel />
    </>,
    { path: '/?ask=1' },
  );
  await field();
  await act(async () => {
    await userEvent.click(screen.getByText('Page'));
  });
  await waitFor(() => {
    expect(router.state.location.search).toEqual({});
  });
});

test('a change of model ends the conversation: the old question goes, and the suggestions come back', async () => {
  const { finish } = answerFlow({ ai_answer: answered({ log_id: 'log-9' }) });
  renderPanel();
  await userEvent.type(await field(), 'Why did spending increase this month?{Enter}');
  await screen.findByRole('group', { name: 'Working on the answer' });
  // The server ends the conversation, for example after a change of model in Settings.
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 1, ended_at: '2026-10-24T09:05:00Z' })] });
  finish();
  expect(await screen.findByRole('button', { name: 'What data is missing?' }, { timeout: 3000 })).toBeDefined();
  expect(screen.queryByText('Why did spending increase this month?', { selector: 'p' })).toBeNull();
  expect(screen.queryByRole('heading', { name: 'From your data' })).toBeNull();
});

test('a second answer is read again in the live region', async () => {
  const { ask, finish } = answerFlow({ ai_answer: answered({ log_id: 'log-1' }) });
  renderPanel();
  const panel = within(await screen.findByRole('dialog', { name: 'Ask' }));
  await userEvent.type(await field(), 'First?{Enter}');
  finish();
  await waitFor(
    () => {
      expect(panel.getByRole('status').textContent).toBe('Answer ready.');
    },
    { timeout: 3000 },
  );
  let state: Job = answerJob({ id: 'job-2' });
  ask.mockResolvedValue({ job: state });
  vi.spyOn(api, 'job').mockImplementation(() => Promise.resolve(state));
  await userEvent.type(await field(), 'Second?{Enter}');
  await waitFor(() => {
    expect(panel.getByRole('status').textContent).toBe('');
  });
  state = answerJob({ id: 'job-2', status: 'succeeded', ai_answer: answered({ log_id: 'log-2', question: 'Second?' }) });
  await waitFor(
    () => {
      expect(panel.getByRole('status').textContent).toBe('Answer ready.');
    },
    { timeout: 3000 },
  );
});

test('two fast Enter presses send one question in one new conversation', async () => {
  const created = vi.spyOn(api, 'createAiConversation');
  const { ask } = answerFlow({});
  renderPanel();
  const input = await field();
  await userEvent.type(input, 'Why?');
  await userEvent.keyboard('{Enter}{Enter}');
  await waitFor(() => {
    expect(ask).toHaveBeenCalledTimes(1);
  });
  expect(created).toHaveBeenCalledTimes(1);
});

test('while the conversations load, Enter keeps the question in the field', async () => {
  vi.spyOn(api, 'aiConversations').mockReturnValue(new Promise(() => undefined));
  const ask = vi.spyOn(api, 'askAi');
  renderPanel();
  const input = await field();
  await userEvent.type(input, 'Why?{Enter}');
  expect(ask).not.toHaveBeenCalled();
  expect(input.value).toBe('Why?');
});

test('a question keeps running while the panel is closed, and shows again when the panel opens', async () => {
  const { finish } = answerFlow({ ai_answer: answered() });
  const { router } = renderPanel();
  await userEvent.type(await field(), 'Why did spending increase this month?{Enter}');
  await screen.findByRole('group', { name: 'Working on the answer' });
  await userEvent.keyboard('{Escape}');
  await waitFor(() => {
    expect(screen.queryByRole('dialog', { name: 'Ask' })).toBeNull();
  });
  await act(async () => {
    await router.navigate({ to: '/', search: { ask: '1' } });
  });
  expect(await screen.findByRole('group', { name: 'Working on the answer' })).toBeDefined();
  expect(screen.getByText('Why did spending increase this month?')).toBeDefined();
  finish();
  expect(await screen.findByRole('heading', { name: 'From your data' }, { timeout: 3000 })).toBeDefined();
});

test('a question stopped after its first request says that part of it was sent', async () => {
  const { finish } = answerFlow({ status: 'cancelled', ai_answer: answered({ status: 'cancelled', log_id: 'log-5' }) });
  renderPanel();
  await userEvent.type(await field(), 'Why?{Enter}');
  await screen.findByRole('group', { name: 'Working on the answer' });
  finish();
  expect(await screen.findByText('Stopped. The tool already sent part of the question.', {}, { timeout: 3000 })).toBeDefined();
  expect(screen.getByRole('button', { name: 'Try again' })).toBeDefined();
});

test('a change of the sharing settings ends the conversation: the next question gets a conflict and the panel starts again', async () => {
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 1 })] });
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation({ question_count: 1, turns: [answered()] }));
  vi.spyOn(api, 'askAi').mockImplementation(() => {
    vi.spyOn(api, 'aiConversations').mockResolvedValue({
      conversations: [conversation({ question_count: 1, ended_at: '2026-10-24T09:10:00Z' })],
    });
    return Promise.reject(
      new ApiError('problem', 409, {
        type: 'about:blank',
        title: 'Conflict',
        status: 409,
        detail: 'A change to the AI settings ended this conversation.',
        fix: 'Start a new conversation.',
      }),
    );
  });
  renderPanel();
  expect(await screen.findByRole('heading', { name: 'From your data' })).toBeDefined();
  await userEvent.type(await field(), 'And now?{Enter}');
  expect(await screen.findByText('A change to the AI settings ended this conversation.')).toBeDefined();
  expect(await screen.findByRole('button', { name: 'What data is missing?' })).toBeDefined();
  expect(screen.queryByRole('heading', { name: 'From your data' })).toBeNull();
  expect((await field()).value).toBe('And now?');
});

test('a stopped question shows once, after the conversation lists it as a turn', async () => {
  const { finish } = answerFlow({ status: 'cancelled' });
  renderPanel();
  await userEvent.type(await field(), 'Why so much?{Enter}');
  await screen.findByRole('group', { name: 'Working on the answer' });
  // The server logs the stopped question as a turn with no answer of the job.
  const stopped = answered({ log_id: 'log-7', question: 'Why so much?', status: 'cancelled' });
  delete stopped.answer;
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation({ question_count: 1, turns: [stopped] }));
  finish();
  expect(await screen.findByText('Stopped. The tool already sent part of the question.', {}, { timeout: 3000 })).toBeDefined();
  await waitFor(() => {
    expect(screen.queryByText('Stopped. There is no answer.')).toBeNull();
  });
  expect(screen.getAllByText('Why so much?')).toHaveLength(1);
});

test('a conversation that ends while the panel shows it says so and offers the suggestions again', async () => {
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 1 })] });
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation({ question_count: 1, turns: [answered()] }));
  const { client } = renderPanel();
  expect(await screen.findByRole('heading', { name: 'From your data' })).toBeDefined();
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus({ model: 'qwen2.5:7b' }));
  await act(() => client.invalidateQueries());
  expect(await screen.findByText('The AI settings changed, so this conversation ended. Your next question starts a new one.')).toBeDefined();
  expect(screen.getByRole('button', { name: 'What data is missing?' })).toBeDefined();
  expect(screen.queryByRole('heading', { name: 'From your data' })).toBeNull();
});

test('a fresh panel does not say that a conversation it never showed ended', async () => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus({ model: 'qwen2.5:7b' }));
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 1 })] });
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation({ question_count: 1, turns: [answered()] }));
  renderPanel();
  expect(await screen.findByRole('button', { name: 'What data is missing?' })).toBeDefined();
  expect(screen.queryByText('The AI settings changed, so this conversation ended. Your next question starts a new one.')).toBeNull();
});

test('on a finding page with an earlier conversation, the finding questions stay above the field', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue({ title: 'Object Storage grew 42 % in 3 weeks' } as never);
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 1 })] });
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation({ question_count: 1, turns: [answered()] }));
  const { ask } = answerFlow({});
  renderPanel('/findings/abc123?ask=1');
  const form = (await field()).closest('form');
  if (form === null) throw new Error('No question form.');
  expect(await within(form).findByText('About “Object Storage grew 42 % in 3 weeks”')).toBeDefined();
  // "New conversation" shows once, in the header.
  expect(screen.getAllByRole('button', { name: 'New conversation' })).toHaveLength(1);
  await userEvent.click(within(form).getByRole('button', { name: 'What should I check first?' }));
  await waitFor(() => {
    expect(ask).toHaveBeenCalledWith('c1', { question: 'What should I check first?', finding_key: 'abc123' });
  });
});

test('the header says when the assistant is not ready', async () => {
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus({ ready: false, mode: 'not_tested' }));
  renderPanel();
  expect(await screen.findByText('On this computer: not ready')).toBeDefined();
});

test('an answer that arrives while the panel is closed shows a message with Open', async () => {
  const { finish } = answerFlow({ ai_answer: answered() });
  const { router } = renderPanel();
  await userEvent.type(await field(), 'Why?{Enter}');
  await screen.findByRole('group', { name: 'Working on the answer' });
  await userEvent.keyboard('{Escape}');
  await waitFor(() => {
    expect(router.state.location.search).toEqual({});
  });
  finish();
  const open = await screen.findByRole('button', { name: 'Open' }, { timeout: 3000 });
  expect(screen.getByText('Answer ready.')).toBeDefined();
  await userEvent.click(open);
  expect(router.state.location.search).toEqual({ ask: '1' });
  expect(await screen.findByRole('heading', { name: 'From your data' })).toBeDefined();
  expect(screen.queryByRole('button', { name: 'Open' })).toBeNull();
});

test('a failed question folds its evidence, and only the latest question offers Try again', async () => {
  const failed = answered({ log_id: 'log-1', status: 'failed', error: 'The AI provider had an error (500).', fix: 'Try again later.' });
  delete failed.answer;
  const later = answered({ log_id: 'log-2', turn: 2, status: 'invalid', question: 'Which services?' });
  delete later.answer;
  // A question with no answer does not count, so "Try again" does not use one of the 10 questions.
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 0 })] });
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation({ question_count: 0, turns: [failed, later] }));
  renderPanel();
  expect(await screen.findByText('The AI provider had an error (500).')).toBeDefined();
  const folds = screen.getAllByText('Evidence (2)');
  expect(folds).toHaveLength(2);
  expect(folds[0]?.closest('details')?.open).toBe(false);
  expect(screen.getAllByRole('button', { name: 'Try again' })).toHaveLength(1);
  expect(screen.getByText('Question 1 of 10')).toBeDefined();
});

test('a unit cost answer is one line, and next steps say that the tool changes nothing', async () => {
  const fixed = answered({
    question_type: 'unit_cost',
    answer: { facts: [], possible_causes: [], next_steps: [], unknowns: [{ text: 'Unit cost needs metrics data.', parts: [{ text: 'Unit cost needs metrics data.' }] }] },
  });
  const steps = answered({
    log_id: 'log-2',
    turn: 2,
    answer: { facts: [], possible_causes: [], unknowns: [], next_steps: [{ text: 'Open finding F1.', parts: [{ text: 'Open finding F1.' }] }] },
  });
  vi.spyOn(api, 'aiConversations').mockResolvedValue({ conversations: [conversation({ question_count: 2 })] });
  vi.spyOn(api, 'aiConversation').mockResolvedValue(conversation({ question_count: 2, turns: [fixed, steps] }));
  renderPanel();
  expect(await screen.findByText('Unit cost needs metrics data.')).toBeDefined();
  expect(screen.queryByRole('heading', { name: 'Not known' })).toBeNull();
  expect(screen.getByRole('heading', { name: 'Next steps' })).toBeDefined();
  expect(screen.getByText('This tool does not change your infrastructure.')).toBeDefined();
});

test('a failed read of the job after Stop shows no error, because the stop worked', async () => {
  answerFlow({});
  vi.spyOn(api, 'cancelJob').mockImplementation(() => {
    vi.spyOn(api, 'job').mockRejectedValue(new ApiError('network', 0));
    return Promise.resolve(answerJob());
  });
  renderPanel();
  await userEvent.type(await field(), 'Why so much?{Enter}');
  const progress = await screen.findByRole('group', { name: 'Working on the answer' });
  await userEvent.click(within(progress).getByRole('button', { name: 'Stop' }));
  await new Promise((resolve) => setTimeout(resolve, 300));
  expect(screen.queryByRole('alert')).toBeNull();
});

test('on an optimization finding, the panel also asks how the savings were estimated', async () => {
  vi.spyOn(api, 'finding').mockResolvedValue(retentionDetail);
  renderPanel(`/findings/${retentionDetail.key}?ask=1`);
  expect(await screen.findByRole('button', { name: 'How did you estimate the savings?' })).toBeDefined();
  expect(screen.getByRole('button', { name: 'Why did this happen?' })).toBeDefined();
});

