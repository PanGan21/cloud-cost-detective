import { expect, test } from 'vitest';
import { answered } from '../../test/ai.ts';
import { answerPlainText, keepUnits, standIns } from './askText.ts';

const t = (id: string, values?: Record<string, string | number>) =>
  ({
    'ask.section.facts': 'From your data',
    'ask.section.causes': 'Possible causes',
    'ask.section.unknowns': 'Not known',
    'ask.section.steps': 'Next steps',
    'ask.testIt': 'Test it:',
    'ask.dataUsed': `Data used: ${String(values?.periods)}`,
    'ask.periodCompared': `${String(values?.period)} compared with ${String(values?.compare)}`,
  })[id] ?? id;
const format = { period: (p: { from: string }) => p.from.slice(0, 7), list: (items: readonly string[]) => items.join(', ') };

test('keepUnits keeps a number with its unit and formats amounts and percentages with the decimals of the model', () => {
  const de = (amount: string, decimals: number) =>
    new Intl.NumberFormat('de-DE', { minimumFractionDigits: decimals, maximumFractionDigits: decimals }).format(Number(amount));
  expect(keepUnits('Cost rose to 5447.45 USD (23.1 %).', de)).toBe('Cost rose to 5.447,45\u00a0USD (23,1\u00a0%).');
  expect(keepUnits('It grew 12%.', de)).toBe('It grew 12\u00a0%.');
  expect(keepUnits('It is 1,234.50 EUR and 3.0 %.')).toBe('It is 1,234.50\u00a0EUR and 3.0\u00a0%.');
  // Three capital letters that are not a currency stay as they are, and so does a number inside an ID.
  expect(keepUnits('It uses 4 CPU in E2 %.', de)).toBe('It uses 4 CPU in E2 %.');
  // A number with more decimals than Intl.NumberFormat accepts stays as the model wrote it.
  const long = `0.${'1'.repeat(25)}`;
  expect(keepUnits(`It is ${long} USD.`, de)).toBe(`It is ${long}\u00a0USD.`);
});

test('the copied answer has the question, the periods, and the labels of the evidence', () => {
  const result = answered();
  const text = answerPlainText(result, result.answer ?? { facts: [], possible_causes: [], unknowns: [], next_steps: [] }, t, format);
  expect(text.startsWith('Why did spending increase this month?\nData used: 2026-09 compared with 2026-08\n\nFrom your data\n')).toBe(true);
  expect(text).toContain('(E1: Total cost, September 2026; F1: Object Storage grew 42 % in 3 weeks)');
  expect(text).not.toContain('[E1]');
});

test('standIns finds each stand-in name once', () => {
  expect(standIns('Why did account-1 and resource-17 and account-1 cost more?')).toEqual(['account-1', 'resource-17']);
  expect(standIns('Why did prod cost more?')).toEqual([]);
});

test('standIns finds connection stand-in names', () => {
  expect(standIns('Why did connection-2 and account-1 send less data?')).toEqual(['connection-2', 'account-1']);
});
