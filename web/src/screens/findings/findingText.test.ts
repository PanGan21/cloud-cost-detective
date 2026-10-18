import { expect, test } from 'vitest';
import type { ReviewEvent, Suppression } from '../../api/types.ts';
import { endSentence, repeatRequest } from './findingText.ts';

test('a sentence ends with one period, also after a note that ends with punctuation', () => {
  expect(endSentence('Dismissed: expected cost')).toBe('Dismissed: expected cost.');
  expect(endSentence('Dismissed: approved by finance.')).toBe('Dismissed: approved by finance.');
  expect(endSentence('Dismissed: really?')).toBe('Dismissed: really?');
});

const event = (patch: Partial<ReviewEvent>): ReviewEvent => ({ id: 'rev-1', at: '2026-10-12T08:00:00Z', action: 'dismiss', reason: 'expected', ...patch });
const resolve: ReviewEvent = { id: 'rev-1', at: '2026-10-12T08:00:00Z', action: 'resolve' };
const suppression = (expires?: string): Suppression => ({
  id: 'sup-1',
  rule_id: 'anomaly.spike',
  rule_name: 'Spikes',
  scope: {},
  reason: 'expected',
  created_at: '2026-10-12T08:00:00Z',
  ...(expires === undefined ? {} : { expires_at: expires }),
  source_finding_key: 'k',
  source_finding_title: 't',
  hidden_count: 0,
});

test('the undo of a reopen repeats the review with the nearest suppression duration', () => {
  expect(repeatRequest(resolve, undefined)).toEqual({ action: 'resolve' });
  expect(repeatRequest(event({}), undefined)).toEqual({ action: 'dismiss', reason: 'expected' });
  expect(repeatRequest(event({}), suppression('2026-11-11T08:00:00Z'))).toEqual({ action: 'dismiss', reason: 'expected', suppress: '30_days' });
  expect(repeatRequest(event({}), suppression('2027-01-10T08:00:00Z'))).toEqual({ action: 'dismiss', reason: 'expected', suppress: '90_days' });
  expect(repeatRequest(event({}), suppression())).toEqual({ action: 'dismiss', reason: 'expected', suppress: 'no_expiry' });
  expect(repeatRequest(event({ reason: 'other', note: 'Approved' }), undefined)).toEqual({ action: 'dismiss', reason: 'other', note: 'Approved' });
});
