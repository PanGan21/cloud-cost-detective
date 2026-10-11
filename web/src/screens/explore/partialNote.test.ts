import { createIntl } from 'react-intl';
import { describe, expect, test } from 'vitest';
import type { PeriodStatus } from '../../api/types.ts';
import { messages } from '../../i18n/messages.ts';
import type { Translate } from '../../i18n/t.ts';
import { partialNote } from './partialNote.ts';

const intl = createIntl({ locale: 'en-US', messages });
const t: Translate = (id, values) => intl.formatMessage({ id }, values);

const OCTOBER = { from: '2026-10-01', to: '2026-10-31' };

function status(days_with_data: number, provisional_days: number, period = OCTOBER): PeriodStatus {
  return { period, day_count: 31, days_with_data, provisional_days, partial: true };
}

describe('partialNote', () => {
  test('counts the days that are still to come as days so far, not as days with no data', () => {
    expect(partialNote(status(10, 0), 'October 2026', '2026-10-10', t)).toBe('October 2026 has 10 of 31 days so far.');
  });

  test('says provisional days and days with no data separately', () => {
    expect(partialNote(status(9, 2), 'October 2026', '2026-10-10', t)).toBe(
      'October 2026 has 10 of 31 days so far. October 2026 has 1 day with no data. The last 2 days are provisional.',
    );
  });

  test('names the period when it only has provisional days', () => {
    expect(partialNote(status(31, 2), 'October 2026', '2026-10-31', t)).toBe('In October 2026, the last 2 days are provisional.');
  });

  test('says nothing for a complete period', () => {
    expect(partialNote({ ...status(31, 0), partial: false }, 'October 2026', '2026-11-02', t)).toBeUndefined();
  });
});
