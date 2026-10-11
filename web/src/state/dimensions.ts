import type { DimensionKey } from '../api/types.ts';

export const FIXED_DIMENSIONS = [
  'provider',
  'billing_account',
  'sub_account',
  'service_category',
  'service',
  'resource',
  'region',
  'sku',
  'charge_category',
  'charge_frequency',
  'pricing_category',
] as const;
type FixedDimension = (typeof FIXED_DIMENSIONS)[number];

// The first dimensions of the Explore menu. The others are under "More".
export const MAIN_DIMENSIONS: readonly FixedDimension[] = [
  'provider',
  'billing_account',
  'sub_account',
  'service_category',
  'service',
  'resource',
  'region',
  'sku',
];

const TAG_PREFIX = 'tag:';

function isFixedDimension(value: string): value is FixedDimension {
  return (FIXED_DIMENSIONS as readonly string[]).includes(value);
}

export function tagKeyOf(dimension: string): string | undefined {
  return dimension.startsWith(TAG_PREFIX) ? dimension.slice(TAG_PREFIX.length) : undefined;
}

export function tagDimension(key: string): string {
  return `${TAG_PREFIX}${key}`;
}

export function isDimension(value: string): boolean {
  if (isFixedDimension(value)) return true;
  const key = tagKeyOf(value);
  return key !== undefined && key !== '' && key === key.trim().toLowerCase();
}

const DRILL_CHAIN: readonly FixedDimension[] = ['service', 'resource', 'sku'];

// After a drill-down, Explore groups by the next useful dimension: service, then resource, then SKU.
export function nextDimension(current: string, filtered: readonly string[]): string | undefined {
  const position = DRILL_CHAIN.indexOf(current as FixedDimension);
  return DRILL_CHAIN.slice(position + 1).find((dimension) => !filtered.includes(dimension));
}

export function sameKey(a: DimensionKey | undefined, b: DimensionKey | undefined): boolean {
  if (a === undefined || b === undefined) return a === b;
  return a.kind === b.kind && (a.kind !== 'value' || a.value === b.value);
}
