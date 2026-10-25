import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import { AI_OFF, aiStatus } from '../../test/ai.ts';
import { renderWithApp } from '../../test/render.tsx';
import { AiLogScreen } from './AiLogScreen.tsx';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const SUMMARY = {
  id: 'log-1',
  conversation_id: 'c1',
  source: 'ask' as const,
  turn: 1,
  at: '2026-10-24T09:01:00Z',
  question: 'Why did spending increase?',
  status: 'answered' as const,
  prompt_version: '1',
  duration_ms: 4200,
  endpoint_host: '127.0.0.1:11434',
  local: true,
};

test('lists the questions and shows what was sent when one opens', async () => {
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [SUMMARY], count: 1, size_bytes: 2048 });
  const entry = vi.spyOn(api, 'aiLogEntry').mockResolvedValue({
    ...SUMMARY,
    requests: [{ model: 'llama3.1:8b', messages: [{ role: 'user', content: 'Why?' }] }],
    responses: [{ choices: [] }],
    evidence: [],
    shown_evidence: [],
    validation_result: {
      retried: true,
      errors: ['Not JSON.'],
      left_out: 0,
      unmatched_numbers: ['18'],
      unknown_names: [],
      sent_question: 'Why?',
    },
  });
  renderWithApp(<AiLogScreen />, { path: '/settings/ai-log' });
  expect(await screen.findByRole('heading', { name: 'AI log' })).toBeDefined();
  const question = await screen.findByText('Why did spending increase?');
  expect(question.parentElement?.textContent).toContain('Question, on this computer, answered, Oct 24');
  await userEvent.click(question);
  expect(entry).toHaveBeenCalledWith('log-1');
  await userEvent.click(await screen.findByRole('button', { name: 'Show what was sent' }));
  expect((await screen.findByRole('region', { name: 'What was sent' })).textContent).toContain('"content": "Why?"');
  expect(screen.getByText('Took 4.2 seconds. Instructions version 1.')).toBeDefined();
  expect(screen.getByText('Not in evidence: 18')).toBeDefined();
  expect(screen.getByLabelText('Response 1')).toBeDefined();
});

test('the readable answer has the real names, the periods, and evidence links', async () => {
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [SUMMARY], count: 1, size_bytes: 2048 });
  const fact = (value: string) => ({ text: value, parts: [{ text: value }], evidence: ['E1', 'F1'] });
  vi.spyOn(api, 'aiLogEntry').mockResolvedValue({
    ...SUMMARY,
    requests: [],
    responses: [],
    answer: { facts: [fact('account-1 grew.')], possible_causes: [], unknowns: [], next_steps: [] },
    shown_answer: { facts: [fact('prod-main grew.')], possible_causes: [], unknowns: [], next_steps: [] },
    evidence: [{ id: 'E1', label: 'account-1, September 2026', value: '10.00 USD' }],
    shown_evidence: [
      {
        id: 'E1',
        label: 'prod-main, September 2026',
        value: '10.00 USD',
        query_ref: { function: 'summary', params: { period: { from: '2026-09-01', to: '2026-09-30' }, measure: 'effective', scope: {} } },
      },
      { id: 'F1', label: 'prod-main grew', finding_key: 'abc123' },
    ],
    validation_result: {
      retried: false,
      errors: [],
      left_out: 0,
      unmatched_numbers: [],
      unknown_names: [],
      sent_question: 'Why?',
      periods: [{ period: { from: '2026-09-01', to: '2026-09-30' }, compared_with: { from: '2026-08-01', to: '2026-08-31' } }],
    },
  });
  const { router } = renderWithApp(<AiLogScreen />, { path: '/settings/ai-log' });
  await userEvent.click(await screen.findByText('Why did spending increase?'));
  expect(await screen.findByText('prod-main grew.')).toBeDefined();
  expect(screen.queryByText('account-1 grew.')).toBeNull();
  expect(screen.getByText('Data used: September 2026 compared with August 2026')).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Open finding F1: prod-main grew' }));
  expect(router.state.location.pathname).toBe('/findings/abc123');
});

const WORKSPACE = { name: 'demo', path: '/tmp/demo', version: '0.3.0', empty: false, local_path_imports: false };

test('an empty log says what will appear and offers to ask a question', async () => {
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [], count: 0, size_bytes: 0 });
  vi.spyOn(api, 'workspace').mockResolvedValue(WORKSPACE);
  vi.spyOn(api, 'aiStatus').mockResolvedValue(aiStatus());
  const { router } = renderWithApp(<AiLogScreen />, { path: '/settings/ai-log' });
  expect(await screen.findByText('The AI log is empty. Questions that you ask in the Ask panel appear here.')).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Ask a question' }));
  expect(router.state.location.search).toEqual({ ask: '1' });
});

test('an empty log in an empty workspace offers an import, not a question', async () => {
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [], count: 0, size_bytes: 0 });
  vi.spyOn(api, 'workspace').mockResolvedValue({ ...WORKSPACE, empty: true });
  vi.spyOn(api, 'aiStatus').mockResolvedValue(AI_OFF);
  renderWithApp(<AiLogScreen />, { path: '/settings/ai-log' });
  expect(await screen.findByText('The AI log is empty. Import billing data first. Then questions that you ask in the Ask panel appear here.')).toBeDefined();
  expect(screen.getByRole('link', { name: 'Import a billing file' }).getAttribute('href')).toBe('/import');
  expect(screen.queryByRole('button', { name: 'Ask a question' })).toBeNull();
});

test('an empty log with AI off offers to set up AI', async () => {
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [], count: 0, size_bytes: 0 });
  vi.spyOn(api, 'workspace').mockResolvedValue(WORKSPACE);
  vi.spyOn(api, 'aiStatus').mockResolvedValue(AI_OFF);
  renderWithApp(<AiLogScreen />, { path: '/settings/ai-log' });
  expect(await screen.findByText('The AI log is empty. Configure AI first. Then questions that you ask in the Ask panel appear here.')).toBeDefined();
  expect(screen.getByRole('link', { name: 'Configure AI' }).getAttribute('href')).toBe('/settings#ai');
  expect(screen.queryByRole('button', { name: 'Ask a question' })).toBeNull();
});

test('a stopped question says that part of it was sent', async () => {
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [{ ...SUMMARY, status: 'cancelled' }], count: 1, size_bytes: 2048 });
  renderWithApp(<AiLogScreen />, { path: '/settings/ai-log' });
  const question = await screen.findByText('Why did spending increase?');
  expect(question.parentElement?.textContent).toContain('Question, on this computer, stopped, the tool already sent part of the question, Oct 24');
});
