import { describe, expect, test } from 'vitest';
import {
  breadcrumbs,
  DEFAULT_EXPLORE_QUERY,
  drillDown,
  droppedParts,
  exploreSearch,
  filterForKey,
  parseExploreQuery,
  toScope,
  type ExploreQuery,
} from './exploreQuery.ts';
import { parseSearch, stringifySearch } from './url.ts';

function throughUrl(query: ExploreQuery): ExploreQuery {
  return parseExploreQuery(parseSearch(stringifySearch(exploreSearch(query))));
}

const DRILLED: ExploreQuery = {
  measure: 'billed',
  by: 'tag:team',
  period: '2026-09-01..2026-09-15',
  grain: 'week',
  compare: 'last-year',
  filters: [
    { dimension: 'service', values: ['Object Storage', 'Compute'], missing: false },
    { dimension: 'resource', values: ['arn:aws:s3:::logs=archive?eu&x'], missing: true },
    { dimension: 'tag:env', values: ['prod', '(empty)'], missing: false },
  ],
  costKinds: ['actual', 'allocated'],
  tagValues: 'latest',
  columns: { dailyAverage: true, usage: false, price: true },
};

describe('the Explore query in the URL', () => {
  test('round-trips every part of the sentence', () => {
    expect(throughUrl(DRILLED)).toEqual(DRILLED);
    expect(throughUrl(DEFAULT_EXPLORE_QUERY)).toEqual(DEFAULT_EXPLORE_QUERY);
  });

  test('round-trips each period and comparison form', () => {
    for (const period of ['last-7-days', 'last-30-days', 'last-90-days', 'this-month', 'last-month', '2026-02', '2026-02-01..2026-02-28']) {
      for (const compare of ['none', 'previous', 'last-year', '2025-02-01..2025-02-28']) {
        const query = { ...DEFAULT_EXPLORE_QUERY, period, compare };
        expect(throughUrl(query)).toEqual(query);
      }
    }
  });

  test('round-trips a filter that leaves values out, and the scope leaves them out', () => {
    const query: ExploreQuery = {
      ...DEFAULT_EXPLORE_QUERY,
      filters: [
        {
          dimension: 'service',
          values: ['Compute', 'GPU'],
          missing: true,
          exclude: true,
        },
      ],
    };
    expect(stringifySearch(exploreSearch(query))).toContain('filter=service%21%3DCompute');
    expect(throughUrl(query)).toEqual(query);
    expect(toScope(query.filters, [])).toEqual({
      filters: [
        {
          dimension: 'service',
          values: ['Compute', 'GPU'],
          missing: true,
          exclude: true,
        },
      ],
    });
    // One dimension holds one kind of filter, so the parser ignores a later "keep" parameter on it.
    expect(parseExploreQuery(parseSearch('?filter=service!=A&filter=service=B')).filters).toEqual([
      { dimension: 'service', values: ['A'], missing: false, exclude: true },
    ]);
  });

  test('names the parts of an address that are not valid', () => {
    const search = parseSearch('?by=Service&measure=net&grain=week&compare=sometime&filter=service=A&filter=nothing=x');
    expect(droppedParts(search, parseExploreQuery(search))).toEqual(['by', 'measure', 'compare', 'filter']);
    const valid = parseSearch('?by=service&filter=service!=A&filter=service!');
    expect(droppedParts(valid, parseExploreQuery(valid))).toEqual([]);
  });

  test('uses readable parameter names', () => {
    expect(stringifySearch(exploreSearch(DEFAULT_EXPLORE_QUERY))).toBe(
      '?measure=effective&by=service&period=last-30-days&grain=day&compare=previous',
    );
  });

  test('keeps the optional columns in the URL, and an old URL without them shows none', () => {
    expect(stringifySearch(exploreSearch({ ...DEFAULT_EXPLORE_QUERY, columns: { dailyAverage: true, usage: true, price: false } }))).toBe(
      '?measure=effective&by=service&period=last-30-days&grain=day&compare=previous&column=daily-average&column=usage',
    );
    expect(parseExploreQuery(parseSearch('?by=service&column=price&column=unknown')).columns).toEqual({
      dailyAverage: false,
      usage: false,
      price: true,
    });
    expect(parseExploreQuery(parseSearch('?by=service')).columns).toEqual(DEFAULT_EXPLORE_QUERY.columns);
  });

  test('falls back to defaults for parts that are not valid', () => {
    const query = parseExploreQuery(
      parseSearch('?measure=net&by=Service&period=2026-13&grain=hour&compare=sometime&filter=nothing=x&kind=real&tags=x'),
    );
    expect(query).toEqual(DEFAULT_EXPLORE_QUERY);
  });

  test('drills down from service to resource to SKU, and the breadcrumbs return to each step', () => {
    const service = drillDown(DEFAULT_EXPLORE_QUERY, { kind: 'value', value: 'Object Storage' });
    expect(service?.by).toBe('resource');
    const resource = service === undefined ? undefined : drillDown(service, { kind: 'missing' });
    expect(resource?.by).toBe('sku');
    expect(resource?.filters).toEqual([
      { dimension: 'service', values: ['Object Storage'], missing: false },
      { dimension: 'resource', values: [], missing: true },
    ]);
    if (resource === undefined) return;
    expect(drillDown(resource, { kind: 'value', value: 'STD' })).toBeUndefined();
    expect(drillDown(resource, { kind: 'other', other_count: 3 })).toBeUndefined();
    expect(breadcrumbs(resource).map((step) => [step.query.filters.length, step.query.by])).toEqual([
      [0, 'service'],
      [1, 'resource'],
      [2, 'sku'],
    ]);
    expect(throughUrl(resource)).toEqual(resource);
  });
});

describe('the row of an account total', () => {
  test('opens the records of the billing account, not of the dimension', () => {
    expect(filterForKey('service', { kind: 'account', value: '111122223333' })).toEqual({ dimension: 'billing_account', values: ['111122223333'], missing: false });
  });
});
