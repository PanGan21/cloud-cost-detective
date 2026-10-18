import type { Grain } from '../api/types.ts';
import { decimalLiteral } from '../format/decimal.ts';

// The only conversion of an amount to a floating-point number. Charts use it to place marks.
// Labels and tables always show the decimal string from the API.
export function chartNumber(decimal: string): number {
  return Number(decimalLiteral(decimal));
}

export interface Domain {
  min: number;
  max: number;
}

export function domainOf(values: readonly number[]): Domain {
  const min = Math.min(0, ...values);
  const max = Math.max(0, ...values);
  return min === max ? { min, max: min + 1 } : { min, max };
}

const NICE_STEPS = [1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10];

// The smallest round value at or above a positive value, for example 300 for 293.09. Axis labels use it.
export function niceCeil(value: number): number {
  const power = 10 ** Math.floor(Math.log10(value));
  const step = NICE_STEPS.find((item) => item * power >= value * (1 - 1e-9)) ?? 10;
  return Number((step * power).toPrecision(12));
}

// A chart number as a plain decimal string, never in exponent notation, for the formatters of API decimals.
export function decimalText(value: number): string {
  return value.toLocaleString('en-US', { useGrouping: false, maximumFractionDigits: 20 });
}

// The position of a value inside the domain, from 0 to 100 percent.
export function percentOf(value: number, domain: Domain): number {
  return ((value - domain.min) / (domain.max - domain.min)) * 100;
}

const SERIES_SLOTS = 6;

// FNV-1a: a small, stable hash, so a series gets the same slot on every render and in every chart.
function slotOf(id: string): number {
  let hash = 0x811c9dc5;
  for (let index = 0; index < id.length; index += 1) {
    hash ^= id.charCodeAt(index);
    hash = Math.imul(hash, 0x01000193);
  }
  return (hash >>> 0) % SERIES_SLOTS;
}

// Cost with no value, such as "(no resource ID)", is a hatched neutral, so it never looks like "Other" or an entity.
// It is a CSS background. An SVG chart draws it with its own pattern.
export const MISSING_FILL = 'repeating-linear-gradient(-45deg, var(--series-other) 0 2px, transparent 2px 4px)';

// The fills of the series of one chart, in the order of the ids. A single series stays quiet. Several series
// take the validated categorical slots by a hash of their id, so the color follows the entity, not its rank.
// Two ids with the same slot in one chart: the later one takes the next free slot. "Other" is always neutral.
export function seriesFills(ids: readonly string[]): string[] {
  if (ids.length <= 1) return ids.map(() => 'var(--bar-quiet)');
  const taken = new Set<number>();
  return ids.map((id) => {
    if (id.startsWith('other:')) return 'var(--series-other)';
    if (id.startsWith('missing:')) return MISSING_FILL;
    const start = slotOf(id);
    for (let step = 0; step < SERIES_SLOTS; step += 1) {
      const slot = (start + step) % SERIES_SLOTS;
      if (!taken.has(slot)) {
        taken.add(slot);
        return `var(--series-${String(slot + 1)})`;
      }
    }
    return 'var(--series-other)';
  });
}

// The longest label of each grain fits this many times across a wide chart. Narrow screens show only the two ends.
const TICKS: Record<Grain, number> = { day: 7, week: 4, month: 6 };

// The buckets that get a date under the axis: the first, the last, and evenly spaced ones between them.
export function axisTicks(count: number, grain: Grain): number[] {
  if (count === 0) return [];
  const ticks = Math.min(count, TICKS[grain]);
  if (ticks === 1) return [0];
  const indexes = Array.from({ length: ticks }, (_, step) => Math.round((step * (count - 1)) / (ticks - 1)));
  return [...new Set(indexes)];
}
