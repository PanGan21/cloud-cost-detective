import { describe, expect, test } from 'vitest';
import { decimalText, MISSING_FILL, niceCeil, seriesFills } from './chartNumber.ts';

describe('seriesFills', () => {
  test('one entity gets the same color in two different series sets', () => {
    const first = seriesFills(['value:Test Compute', 'value:Object Storage', 'other:']);
    const second = seriesFills(['value:GPU', 'value:Test Compute', 'value:DNS', 'other:']);
    expect(first[0]).toBe(second[1]);
    expect(first[0]).toMatch(/^var\(--series-[1-6]\)$/);
  });

  test('keeps "Other" neutral and a single series quiet', () => {
    expect(seriesFills(['value:Compute', 'other:'])[1]).toBe('var(--series-other)');
    expect(seriesFills(['value:Compute'])).toEqual(['var(--bar-quiet)']);
  });

  test('two series with the same slot keep their colors when their order in the chart changes', () => {
    // "Compute" and "Storage" have the same hash slot.
    const byRank = seriesFills(['value:Storage', 'value:Compute', 'other:']);
    const byName = seriesFills(['value:Compute', 'value:Storage', 'other:']);
    expect(byRank[0]).toBe(byName[1]);
    expect(byRank[1]).toBe(byName[0]);
    expect(byRank[0]).not.toBe(byRank[1]);
  });

  test('gives each series of one chart its own slot', () => {
    const ids = ['a', 'b', 'c', 'd', 'e', 'f'].map((name) => `value:${name}`);
    const fills = seriesFills(ids);
    expect(new Set(fills).size).toBe(6);
    expect(fills.every((fill) => /^var\(--series-[1-6]\)$/.test(fill))).toBe(true);
    expect(seriesFills([...ids, 'value:g'])[6]).toBe('var(--series-other)');
  });
});

describe('seriesFills for missing values', () => {
  test('gives "(no resource ID)" a hatch that differs from "Other", also when the slots run out', () => {
    const ids = ['a', 'b', 'c', 'd', 'e', 'f'].map((name) => `value:${name}`);
    const fills = seriesFills([...ids, 'other:', 'missing:']);
    expect(fills[6]).toBe('var(--series-other)');
    expect(fills[7]).toBe(MISSING_FILL);
  });
});

describe('niceCeil', () => {
  test('rounds up to a round value', () => {
    expect(niceCeil(293.09)).toBe(300);
    expect(niceCeil(120.4)).toBe(150);
    expect(niceCeil(66)).toBe(80);
    expect(niceCeil(0.42)).toBe(0.5);
    expect(niceCeil(1000)).toBe(1000);
    expect(niceCeil(1001)).toBe(1200);
  });
});

test('decimalText never uses exponent notation', () => {
  expect(decimalText(niceCeil(0.00000042))).toBe('0.0000005');
  expect(decimalText(niceCeil(2.5e21))).toBe('2500000000000000000000');
});
