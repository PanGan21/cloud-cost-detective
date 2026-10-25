import { createIntl } from 'react-intl';
import { describe, expect, test } from 'vitest';
import type { Job } from '../api/types.ts';
import { messages, type MessageId } from '../i18n/messages.ts';
import type { Translate } from '../i18n/t.ts';
import { jobText } from './jobText.ts';

const intl = createIntl({ locale: 'en-US', messages });
const t: Translate = (id: MessageId, values) => intl.formatMessage({ id }, values);

const job: Job = {
  id: 'job-1',
  kind: 'import_commit',
  status: 'running',
  message: 'Importing rows',
  progress: 42,
  created_at: '2026-10-11T10:00:00Z',
};

describe('jobText', () => {
  test('gives the percent of a running job', () => {
    expect(jobText(job, t)).toBe('Importing rows, 42 %');
  });

  test('gives only the message of a finished job', () => {
    expect(jobText({ ...job, status: 'cancelled', message: 'Cancelled. The tool wrote nothing.' }, t)).toBe('Cancelled. The tool wrote nothing.');
  });
});
