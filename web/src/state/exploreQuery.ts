import type { CostKind, DimensionKey, Filter, Grain, Measure, Scope, TagValues } from '../api/types.ts';
import { isDimension, nextDimension } from './dimensions.ts';
import { isComparisonToken, isPeriodToken } from './periods.ts';
import { allValues, firstValue, type RawSearch } from './url.ts';

export interface QueryFilter {
  dimension: string;
  values: string[];
  missing: boolean;
  // True when the filter keeps every record except these values, for example the "Other" part of a share bar.
  exclude?: boolean;
}

// The table columns that the column menu adds.
export interface OptionalColumns {
  dailyAverage: boolean;
  usage: boolean;
  price: boolean;
}

// The Explore question. The URL holds all of it: /explore?measure=&by=&period=&grain=&compare=&filter=&column=
export interface ExploreQuery {
  measure: Measure;
  by: string;
  period: string;
  grain: Grain;
  compare: string;
  filters: QueryFilter[];
  costKinds: CostKind[];
  tagValues: TagValues;
  columns: OptionalColumns;
}

export const MEASURES: readonly Measure[] = ['effective', 'billed', 'list'];
export const GRAINS: readonly Grain[] = ['day', 'week', 'month'];
export const COST_KINDS: readonly CostKind[] = ['actual', 'estimated', 'allocated'];
const TAG_VALUES: readonly TagValues[] = ['as_charged', 'latest'];
const COLUMN_PARAMS: Record<keyof OptionalColumns, string> = { dailyAverage: 'daily-average', usage: 'usage', price: 'price' };

export const DEFAULT_EXPLORE_QUERY: ExploreQuery = {
  measure: 'effective',
  by: 'service',
  period: 'last-30-days',
  grain: 'day',
  compare: 'previous',
  filters: [],
  costKinds: [],
  tagValues: 'as_charged',
  columns: { dailyAverage: false, usage: false, price: false },
};

function pick<T extends string>(allowed: readonly T[], value: string | undefined, fallback: T): T {
  return allowed.find((item) => item === value) ?? fallback;
}

// A filter parameter is "dimension=value". A dimension with no "=" selects the records with no value.
// "dimension!=value" and "dimension!" exclude those records. One dimension has one kind of filter.
function parseFilters(params: readonly string[]): QueryFilter[] {
  const filters: QueryFilter[] = [];
  for (const param of params) {
    const split = param.indexOf('=');
    const name = split === -1 ? param : param.slice(0, split);
    const exclude = name.endsWith('!');
    const dimension = exclude ? name.slice(0, -1) : name;
    if (!isDimension(dimension)) continue;
    let filter = filters.find((item) => item.dimension === dimension);
    if (filter === undefined) {
      filter = exclude ? { dimension, values: [], missing: false, exclude } : { dimension, values: [], missing: false };
      filters.push(filter);
    }
    if ((filter.exclude === true) !== exclude) continue;
    if (split === -1) {
      filter.missing = true;
    } else {
      const value = param.slice(split + 1);
      if (!filter.values.includes(value)) filter.values.push(value);
    }
  }
  return filters;
}

function filterParams(filters: readonly QueryFilter[]): string[] {
  return filters.flatMap((filter) => {
    const name = filter.exclude === true ? `${filter.dimension}!` : filter.dimension;
    return [...filter.values.map((value) => `${name}=${value}`), ...(filter.missing ? [name] : [])];
  });
}

export function parseExploreQuery(search: RawSearch): ExploreQuery {
  const by = firstValue(search, 'by');
  const period = firstValue(search, 'period');
  const compare = firstValue(search, 'compare');
  const kinds = allValues(search, 'kind');
  const columns = allValues(search, 'column');
  return {
    measure: pick(MEASURES, firstValue(search, 'measure'), DEFAULT_EXPLORE_QUERY.measure),
    by: by !== undefined && isDimension(by) ? by : DEFAULT_EXPLORE_QUERY.by,
    period: period !== undefined && isPeriodToken(period) ? period : DEFAULT_EXPLORE_QUERY.period,
    grain: pick(GRAINS, firstValue(search, 'grain'), DEFAULT_EXPLORE_QUERY.grain),
    compare: compare !== undefined && isComparisonToken(compare) ? compare : DEFAULT_EXPLORE_QUERY.compare,
    filters: parseFilters(allValues(search, 'filter')),
    costKinds: COST_KINDS.filter((kind) => kinds.includes(kind)),
    tagValues: pick(TAG_VALUES, firstValue(search, 'tags'), DEFAULT_EXPLORE_QUERY.tagValues),
    columns: {
      dailyAverage: columns.includes(COLUMN_PARAMS.dailyAverage),
      usage: columns.includes(COLUMN_PARAMS.usage),
      price: columns.includes(COLUMN_PARAMS.price),
    },
  };
}

// The parts of an address that the parser did not keep because they are not valid. Explore says so in a note.
// The period has its own note, because a period can also be in the future.
export function droppedParts(search: RawSearch, query: ExploreQuery): ('by' | 'measure' | 'grain' | 'compare' | 'filter')[] {
  const parts: ('by' | 'measure' | 'grain' | 'compare' | 'filter')[] = [];
  for (const key of ['by', 'measure', 'grain', 'compare'] as const) {
    const raw = firstValue(search, key);
    if (raw !== undefined && raw !== query[key]) parts.push(key);
  }
  const kept = filterParams(query.filters);
  if (allValues(search, 'filter').some((param) => !kept.includes(param))) parts.push('filter');
  return parts;
}

export function exploreSearch(query: ExploreQuery): RawSearch {
  const search: RawSearch = {
    measure: query.measure,
    by: query.by,
    period: query.period,
    grain: query.grain,
    compare: query.compare,
  };
  const filters = filterParams(query.filters);
  if (filters.length > 0) search.filter = filters;
  if (query.costKinds.length > 0) search.kind = [...query.costKinds];
  if (query.tagValues !== DEFAULT_EXPLORE_QUERY.tagValues) search.tags = query.tagValues;
  const columns = (Object.keys(COLUMN_PARAMS) as (keyof OptionalColumns)[]).filter((key) => query.columns[key]);
  if (columns.length > 0) search.column = columns.map((key) => COLUMN_PARAMS[key]);
  return search;
}

function toApiFilter(filter: QueryFilter): Filter {
  const apiFilter: Filter = { dimension: filter.dimension };
  if (filter.values.length > 0) apiFilter.values = [...filter.values];
  if (filter.missing) apiFilter.missing = true;
  if (filter.exclude === true) apiFilter.exclude = true;
  return apiFilter;
}

export function toScope(filters: readonly QueryFilter[], costKinds: readonly CostKind[]): Scope {
  const scope: Scope = {};
  if (filters.length > 0) scope.filters = filters.map(toApiFilter);
  if (costKinds.length > 0) scope.cost_kinds = [...costKinds];
  return scope;
}

export function filterForKey(dimension: string, key: DimensionKey): QueryFilter | undefined {
  if (key.kind === 'value' && key.value !== undefined) return { dimension, values: [key.value], missing: false };
  if (key.kind === 'missing') return { dimension, values: [], missing: true };
  // The row of an account with totals of a quick start in one period only holds all records of that account.
  if (key.kind === 'account' && key.value !== undefined) return { dimension: 'billing_account', values: [key.value], missing: false };
  return undefined;
}

// The filter that excludes the shown values of a dimension and the records with no value, which have a
// part of their own. It selects the "Other" part of a share bar or of a bridge.
export function otherFilter(dimension: string, shown: readonly DimensionKey[], missingShown: boolean): QueryFilter {
  const values = shown.flatMap((key) => (key.kind === 'value' && key.value !== undefined ? [key.value] : []));
  return { dimension, values, missing: missingShown, exclude: true };
}

export function withFilter(filters: readonly QueryFilter[], filter: QueryFilter): QueryFilter[] {
  return [...filters.filter((item) => item.dimension !== filter.dimension), filter];
}

// A click on a row keeps it as a filter and groups by the next useful dimension.
export function drillDown(query: ExploreQuery, key: DimensionKey): ExploreQuery | undefined {
  const filter = filterForKey(query.by, key);
  if (filter === undefined) return undefined;
  const filters = withFilter(query.filters, filter);
  const by = nextDimension(
    query.by,
    filters.map((item) => item.dimension),
  );
  if (by === undefined) return undefined;
  return { ...query, filters, by };
}

interface Breadcrumb {
  filter: QueryFilter | undefined;
  query: ExploreQuery;
}

// One step for "All costs" and one for each filter. Each step groups by the dimension that the next filter uses.
export function breadcrumbs(query: ExploreQuery): Breadcrumb[] {
  const steps: Breadcrumb[] = [];
  for (let index = 0; index <= query.filters.length; index += 1) {
    const next = query.filters[index];
    steps.push({
      filter: index === 0 ? undefined : query.filters[index - 1],
      query: { ...query, filters: query.filters.slice(0, index), by: next?.dimension ?? query.by },
    });
  }
  return steps;
}

export function savedQuerySearch(saved: Record<string, unknown>): RawSearch {
  const search: RawSearch = {};
  for (const [key, value] of Object.entries(saved)) {
    if (typeof value === 'string') search[key] = value;
    if (Array.isArray(value) && value.every((item) => typeof item === 'string')) search[key] = value;
  }
  return search;
}
