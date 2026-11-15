import { cleanup, screen } from '@testing-library/react';
import { afterEach, expect, test } from 'vitest';
import type { CompareValues, PeriodStatus } from '../../api/types.ts';
import type { RecordsTarget } from '../../state/records.ts';
import { renderWithApp } from '../../test/render.tsx';
import { AnswerSentence } from './AnswerSentence.tsx';
import shared from './answerCases.json';

// The report test in internal/reports reads the same cases, so the Overview and the report say the same words.
afterEach(cleanup);

function status(dayCount: number): PeriodStatus {
  return { period: { from: '2026-01-01', to: '2026-01-01' }, day_count: dayCount, days_with_data: dayCount, provisional_days: 0, partial: false };
}

test.each(shared.cases)('$name', async (item) => {
  const money = (amount: string) => ({ amount, currency: item.currency });
  const t = item.total;
  const total: CompareValues = {
    a: money(t.a),
    b: money(t.b),
    change: money(t.change),
    relative_change: t.relative_change,
    daily_average_a: money(t.daily_average_a),
    daily_average_b: money(t.daily_average_b),
    daily_average_change: money(t.daily_average_change),
    daily_average_relative_change: t.daily_average_relative_change,
  };
  const target: RecordsTarget = {
    amount: money('1'),
    costKind: 'actual',
    context: [],
    scope: {},
    periods: [],
    measure: 'effective',
    tagValues: 'as_charged',
    ref: null,
  };
  renderWithApp(
    <div data-testid="answer">
      <AnswerSentence
        group={{ currency: item.currency, cost_kind: 'actual', total, rows: [] }}
        periodA={status(item.day_count_a)}
        periodB={status(item.day_count_b)}
        names={{ current: 'September', previous: 'August' }}
        currentIsMonth
        currentEnded={false}
        contributors={{
          currency: item.currency,
          cost_kind: 'actual',
          total_a: money(t.a),
          total_b: money(t.b),
          change: money(t.change),
          contributors: item.contributors.map((c, index) => ({
            dimension: 'service',
            key: { kind: 'value' as const, value: `Service ${String(index)}` },
            status: 'changed' as const,
            a: money('0'),
            b: money('0'),
            change: money(c.change),
            share_of_change: c.share_of_change,
            split: { available: false, reason: 'no_quantity' as const },
          })),
        }}
        records={{ total: target, change: target }}
      />
    </div>,
  );
  const text = (await screen.findByTestId('answer')).textContent.replace(/\s+/g, ' ').trim();
  expect(text.endsWith(` ${item.sentence.replace('{previous}', 'August')}`), text).toBe(true);
});
