import { cleanup, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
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

test('an empty log says what will appear and offers to ask a question', async () => {
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [], count: 0, size_bytes: 0 });
  const { router } = renderWithApp(<AiLogScreen />, { path: '/settings/ai-log' });
  expect(await screen.findByText('The AI log is empty. Questions that you ask in the Ask panel appear here.')).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Ask a question' }));
  expect(router.state.location.search).toEqual({ ask: '1' });
});

test('a stopped question says that part of it was sent', async () => {
  vi.spyOn(api, 'aiLog').mockResolvedValue({ entries: [{ ...SUMMARY, status: 'cancelled' }], count: 1, size_bytes: 2048 });
  renderWithApp(<AiLogScreen />, { path: '/settings/ai-log' });
  const question = await screen.findByText('Why did spending increase?');
  expect(question.parentElement?.textContent).toContain('Question, on this computer, stopped, part of the question was already sent, Oct 24');
});
