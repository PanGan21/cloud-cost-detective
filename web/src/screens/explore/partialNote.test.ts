import { createIntl } from 'react-intl';
import { describe, expect, test } from 'vitest';
import type { Coverage } from '../../api/types.ts';
import { messages } from '../../i18n/messages.ts';
import type { Translate } from '../../i18n/t.ts';
import { comparable, dataDays, partialNote } from './partialNote.ts';

const intl = createIntl({ locale: 'en-US', messages });
const t: Translate = (id, values) => intl.formatMessage({ id }, values);

const OCTOBER = { from: '2026-10-01', to: '2026-10-31' };

function coverage(first: string, end: string, missing: string[] = [], reference = end): Coverage {
  return {
    empty: false,
    first_date: first,
    data_end_date: end,
    reference_date: reference,
    settle_window_days: 2,
    provisional_days: 0,
    missing_days: missing,
    accounts: [],
    currencies: [],
    time_zones: [],
    tag_keys: [],
    rollup_tag_keys: [],
    purchases_not_spread: false,
    effective_cost_missing: false,
  };
}


describe('partialNote', () => {
  test('counts the days that are still to come as days so far, not as days with no data', () => {
    expect(partialNote(OCTOBER, 'October 2026', coverage('2026-09-01', '2026-10-10'), t)).toBe('October 2026 has 10 of 31 days so far.');
  });

  test('says provisional days and days with no data separately', () => {
    expect(partialNote(OCTOBER, 'October 2026', coverage('2026-09-01', '2026-10-10', ['2026-10-04'], '2026-10-08'), t)).toBe(
      'October 2026 has 10 of 31 days so far. October 2026 has 1 day with no data. The last 2 days are provisional.',
    );
  });

  test('names the period when it only has provisional days', () => {
    expect(partialNote(OCTOBER, 'October 2026', coverage('2026-09-01', '2026-10-31', [], '2026-10-29'), t)).toBe('In October 2026, the last 2 days are provisional.');
  });

  test('says nothing for a complete period, also when the filters match no records', () => {
    expect(partialNote(OCTOBER, 'October 2026', coverage('2026-09-01', '2026-11-02', [], '2026-10-31'), t)).toBeUndefined();
  });

  test('counts the days before the first date as days with no data', () => {
    expect(partialNote(OCTOBER, 'October 2026', coverage('2026-10-04', '2026-11-02', [], '2026-10-31'), t)).toBe('October 2026 has 3 days with no data.');
  });
});

describe('comparable', () => {
  const data = coverage('2026-09-01', '2026-10-31');
  test('compares periods of different lengths with full data', () => {
    expect(comparable(dataDays({ from: '2026-09-01', to: '2026-09-30' }, data), dataDays(OCTOBER, data))).toBe(true);
  });

  test('does not compare a period that has data on only some of its days', () => {
    const previous = dataDays({ from: '2026-08-27', to: '2026-09-28' }, data);
    expect(previous).toEqual({ elapsed: 33, withData: 28, total: 33 });
    expect(comparable(previous, dataDays({ from: '2026-09-29', to: '2026-10-31' }, data))).toBe(false);
  });
});
