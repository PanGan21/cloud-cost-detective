import { describe, expect, test } from 'vitest';
import { seriesFills } from './chartNumber.ts';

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

  test('gives each series of one chart its own slot', () => {
    const ids = ['a', 'b', 'c', 'd', 'e', 'f'].map((name) => `value:${name}`);
    const fills = seriesFills(ids);
    expect(new Set(fills).size).toBe(6);
    expect(fills.every((fill) => /^var\(--series-[1-6]\)$/.test(fill))).toBe(true);
    expect(seriesFills([...ids, 'value:g'])[6]).toBe('var(--series-other)');
  });
});
