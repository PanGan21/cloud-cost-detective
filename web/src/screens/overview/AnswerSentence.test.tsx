import { cleanup, screen } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';
import type { CompareGroup, CompareValues, Contributor, ContributorsGroup, PeriodStatus } from '../../api/types.ts';
import type { RecordsTarget } from '../../state/records.ts';
import { renderWithApp } from '../../test/render.tsx';
import { AnswerSentence, type AnswerSentenceProps } from './AnswerSentence.tsx';

afterEach(cleanup);

const usd = (amount: string) => ({ amount, currency: 'USD' });

function status(from: string, to: string, dayCount: number, daysWithData = dayCount, provisionalDays = 0): PeriodStatus {
  return {
    period: { from, to },
    day_count: dayCount,
    days_with_data: daysWithData,
    provisional_days: provisionalDays,
    partial: daysWithData < dayCount || provisionalDays > 0,
  };
}

const AUGUST = status('2026-08-01', '2026-08-31', 31);
const SEPTEMBER = status('2026-09-01', '2026-09-30', 30);

function values(a: string, b: string, change: string, relative: string | undefined, dailyChange = '0'): CompareValues {
  const result: CompareValues = {
    a: usd(a),
    b: usd(b),
    daily_average_a: usd('0'),
    daily_average_b: usd('0'),
    change: usd(change),
    daily_average_change: usd(dailyChange),
  };
  if (relative !== undefined) result.relative_change = relative;
  return result;
}

function group(total: CompareValues): CompareGroup {
  return { currency: 'USD', cost_kind: 'actual', total, rows: [] };
}

function contributor(change: string, share: string): Contributor {
  return {
    dimension: 'service',
    key: { kind: 'value', value: change },
    status: 'changed',
    a: usd('0'),
    b: usd('0'),
    change: usd(change),
    share_of_change: share,
    split: { available: false, reason: 'no_quantity' },
  };
}

function contributors(items: Contributor[]): ContributorsGroup {
  return { currency: 'USD', cost_kind: 'actual', total_a: usd('0'), total_b: usd('0'), change: usd('0'), contributors: items };
}

const target: RecordsTarget = {
  amount: usd('1'),
  costKind: 'actual',
  context: [],
  scope: {},
  periods: [{ from: '2026-09-01', to: '2026-09-30' }],
  measure: 'effective',
  tagValues: 'as_charged',
  ref: null,
};

async function sentence(overrides: Partial<AnswerSentenceProps>): Promise<string> {
  const props: AnswerSentenceProps = {
    group: group(values('3776.3', '4812.4', '1036.1', '0.2743')),
    periodA: SEPTEMBER,
    periodB: SEPTEMBER,
    names: { current: 'September', previous: 'August' },
    currentIsMonth: true,
    currentEnded: false,
    contributors: undefined,
    records: { total: target, change: target },
    ...overrides,
  };
  renderWithApp(
    <div data-testid="answer">
      <AnswerSentence {...props} />
    </div>,
  );
  const text = (await screen.findByTestId('answer')).textContent;
  return text.replace(/\s+/g, ' ').trim();
}

describe('AnswerSentence', () => {
  test('says how much was spent and how much more than before', async () => {
    expect(await sentence({})).toBe('You spent 4,812.40 USD in September. That is 1,036.10 USD more than August (+27.4 %).');
  });

  test('says "less than" for a decrease, with the minus sign', async () => {
    const text = await sentence({ group: group(values('4812.4', '3776.3', '-1036.1', '-0.2154')) });
    expect(text).toBe('You spent 3,776.30 USD in September. That is 1,036.10 USD less than August (−21.5 %).');
  });

  test('says "about the same" below a change of 2 %', async () => {
    const text = await sentence({ group: group(values('1000', '1019.9', '19.9', '0.0199')) });
    expect(text).toBe('You spent 1,019.90 USD in September. That is about the same as August.');
  });

  test('adds the daily average when the periods have different day counts', async () => {
    const text = await sentence({ periodA: AUGUST, group: group(values('3776.3', '4812.4', '1036.1', '0.2743', '38.6')) });
    expect(text).toBe(
      'You spent 4,812.40 USD in September. That is 1,036.10 USD more than August (+27.4 %), or 38.60 USD more each day.',
    );
  });

  test('takes the direction of the daily clause from the daily change, not from the total', async () => {
    const text = await sentence({
      periodA: status('2026-01-01', '2026-01-31', 31),
      periodB: status('2026-02-01', '2026-02-28', 28),
      names: { current: 'February', previous: 'January' },
      group: group(values('3100', '2900', '-200', '-0.0645161290', '3.57')),
    });
    expect(text).toBe(
      'You spent 2,900.00 USD in February. That is 200.00 USD less than January (−6.5 %), but 3.57 USD more each day.',
    );
  });

  test('says "but less each day" when the total grows over a longer period', async () => {
    const text = await sentence({
      periodA: status('2026-02-01', '2026-02-28', 28),
      periodB: status('2026-03-01', '2026-03-31', 31),
      names: { current: 'March', previous: 'February' },
      group: group(values('2900', '3000', '100', '0.0344827586', '-6.7972350230')),
    });
    expect(text).toBe(
      'You spent 3,000.00 USD in March. That is 100.00 USD more than February (+3.4 %), but 6.80 USD less each day.',
    );
  });

  test('says "less each day" when the total and the daily average both fall', async () => {
    const text = await sentence({ periodA: AUGUST, group: group(values('4812.4', '3776.3', '-1036.1', '-0.2154', '-29.36')) });
    expect(text).toBe(
      'You spent 3,776.30 USD in September. That is 1,036.10 USD less than August (−21.5 %), or 29.36 USD less each day.',
    );
  });

  test('compares the daily averages over the days with data when the current month is not complete', async () => {
    const text = await sentence({
      periodB: status('2026-10-01', '2026-10-31', 31, 10),
      names: { current: 'October', previous: 'September' },
      group: {
        ...group(values('4245.6', '1383.07', '-2862.53', '-0.6742', '-96.91')),
        data_day_averages: {
          days_a: 30,
          days_b: 10,
          a: usd('141.52'),
          b: usd('138.307'),
          change: usd('-3.213'),
          relative_change: '-0.0227',
        },
      },
      contributors: contributors([contributor('-2000', '0.7')]),
    });
    expect(text).toBe(
      'You spent 1,383.07 USD in October. On the days with data, that is 3.21 USD less each day than September (−2.3 %). This month is not complete. It has 10 of 31 days.',
    );
  });

  test('says "about the same" from the daily averages when the earlier period is not complete', async () => {
    const text = await sentence({
      periodA: status('2026-08-01', '2026-08-31', 31, 20),
      group: {
        ...group(values('3776.3', '4812.4', '1036.1', '0.2743', '38.6')),
        data_day_averages: {
          days_a: 20,
          days_b: 30,
          a: usd('160'),
          b: usd('161'),
          change: usd('1'),
          relative_change: '0.00625',
        },
      },
    });
    expect(text).toBe('You spent 4,812.40 USD in September. On the days with data, that is about the same each day as August. August has data on 20 of 31 days.');
  });

  test('asks for an import when the earlier period has no data', async () => {
    const text = await sentence({ periodA: status('2026-05-01', '2026-05-31', 31, 0), names: { current: 'June', previous: 'May' } });
    expect(text).toBe('You spent 4,812.40 USD in June. There is no data for May. Import it to compare.');
  });

  test('asks for an import when the current period has no data, and never says "−100 %"', async () => {
    const text = await sentence({
      periodB: status('2026-11-01', '2026-11-30', 30, 0),
      names: { current: 'November', previous: 'October' },
      group: group(values('4245.6', '0', '-4245.6', '-1')),
    });
    expect(text).toBe('You spent 0.00 USD in November. There is no data for November. Import it to compare.');
  });

  test('never falls back to the totals for a partial period without daily averages', async () => {
    const text = await sentence({ periodB: status('2026-10-01', '2026-10-31', 31, 10), group: group(values('4245.6', '1383.07', '-2862.53', '-0.6742')) });
    expect(text).not.toContain('less than');
    expect(text).not.toContain('%)');
  });

  test('says when the earlier period had no cost', async () => {
    const text = await sentence({ group: group(values('0', '190', '190', undefined)) });
    expect(text).toBe('You spent 190.00 USD in September. There was no cost in August.');
  });

  test('counts only the changes in the direction of the total change', async () => {
    const text = await sentence({
      contributors: contributors([
        contributor('612.4', '0.591'),
        contributor('-68.2', '-0.0658'),
        contributor('301.9', '0.2914'),
        contributor('103.6', '0.1'),
      ]),
    });
    expect(text).toContain('Three changes explain 98.2 % of the increase.');
  });

  test('says "all of the increase" when the largest changes add up to more than the change', async () => {
    const text = await sentence({ contributors: contributors([contributor('612.4', '0.6'), contributor('500', '0.5')]) });
    expect(text).toContain('Two changes explain all of the increase.');
  });

  test('gives the share when the largest changes explain part of the change', async () => {
    const text = await sentence({ contributors: contributors([contributor('612.4', '0.591'), contributor('301.9', '0.2589')]) });
    expect(text).toContain('Two changes explain 85.0 % of the increase.');
  });

  test('says when the month is not complete', async () => {
    const text = await sentence({ periodB: status('2026-10-01', '2026-10-31', 31, 10) });
    expect(text).toContain('This month is not complete. It has 10 of 31 days.');
  });

  test('says how many days have data in a past month with missing days', async () => {
    const text = await sentence({ periodB: status('2026-10-01', '2026-10-31', 31, 6), names: { current: 'October', previous: 'September' }, currentEnded: true });
    expect(text).toContain('October has data on 6 of 31 days.');
    expect(text).not.toContain('not complete');
  });

  test('notes that the service names of quick-start totals differ', async () => {
    const text = await sentence({ totalsNote: 'Service names of quick-start totals differ from the names in the bill.' });
    expect(text).toContain('Service names of quick-start totals differ from the names in the bill.');
  });

  test('with different day counts, says when the total is about the same but the cost each day is not', async () => {
    const total = {
      ...values('4271.25', '4247.45', '-23.8', '-0.0056', '3.80'),
      daily_average_a: usd('137.78'),
      daily_average_relative_change: '0.0276',
    };
    const text = await sentence({ periodA: AUGUST, group: group(total) });
    expect(text).toBe(
      'You spent 4,247.45 USD in September. That is about the same as August in total, but 3.80 USD more each day (+2.8 %).',
    );
  });

  test('leaves out the percent when the earlier amount is zero or negative, as the reports do', async () => {
    const credits = await sentence({ group: group(values('-50', '100', '150', '-3')) });
    expect(credits).toBe('You spent 100.00 USD in September. That is 150.00 USD more than August.');
    cleanup();
    const partial = await sentence({
      periodB: status('2026-10-01', '2026-10-31', 31, 10),
      group: {
        ...group(values('-50', '100', '150', '-3')),
        data_day_averages: { days_a: 30, days_b: 10, a: usd('-1'), b: usd('10'), change: usd('11'), relative_change: '-11' },
      },
    });
    expect(partial).toContain('On the days with data, that is 11.00 USD more each day than August.');
  });

  test('links the total change to its records, but not the daily amount, which the records do not add up to', async () => {
    const total = { ...values('3776.3', '4812.4', '1036.1', '0.2743', '38.6') };
    await sentence({ periodA: AUGUST, group: group(total) });
    const links = screen.getAllByRole('link').map((link) => link.textContent);
    expect(links).toContain('1,036.10 USD');
    expect(links).not.toContain('38.60 USD');
  });

  test('with different day counts, says when the total grows but the cost each day is about the same', async () => {
    const total = {
      ...values('3000', '3100', '100', '0.0333', '0.32'),
      daily_average_relative_change: '0.0033',
    };
    const text = await sentence({
      periodA: SEPTEMBER,
      periodB: status('2026-10-01', '2026-10-31', 31),
      names: { current: 'October', previous: 'September' },
      group: group(total),
    });
    expect(text).toBe('You spent 3,100.00 USD in October. That is 100.00 USD more than September (+3.3 %), but about the same each day.');
  });

  test('says that the daily averages do not include the provisional days', async () => {
    const text = await sentence({
      periodB: status('2026-10-01', '2026-10-31', 31, 10, 2),
      group: {
        ...group(values('4245.6', '1383.07', '-2862.53', '-0.6742')),
        data_day_averages: {
          days_a: 30,
          days_b: 8,
          a: usd('141'),
          b: usd('140'),
          change: usd('-1'),
          relative_change: '-0.007',
        },
      },
    });
    expect(text).toContain('The averages do not include the last 2 days, which can still change.');
    expect(text).not.toContain('The last 2 days can still change.');
  });

  test('never counts provisional days without the note', async () => {
    const text = await sentence({ periodB: status('2026-09-01', '2026-09-30', 30, 30, 2) });
    expect(text).toContain('The last 2 days can still change.');
  });
});
