import type { Grain, TrendPoint } from '../api/types.ts';
import { dayCount, monthOf } from '../format/dates.ts';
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
// If two ids in one chart have the same slot, the later id in sorted order takes the next free slot. Thus the
// order of the series in the chart does not change a color. "Other" is always neutral.
export function seriesFills(ids: readonly string[]): string[] {
  if (ids.length <= 1) return ids.map(() => 'var(--bar-quiet)');
  const taken = new Set<number>();
  const fills = new Map<string, string>();
  for (const id of [...ids].sort()) fills.set(id, fillOf(id, taken));
  return ids.map((id) => fills.get(id) ?? 'var(--series-other)');
}

function fillOf(id: string, taken: Set<number>): string {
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
}

// The longest label of each grain fits this many times across a wide chart. Narrow screens show only the two ends.
const TICKS: Record<Grain, number> = { day: 7, week: 4, month: 6 };

// The buckets that get a date under the axis: the first, the last, and buckets between them at one fixed step.
// The axis omits a middle date closer to the last date than half a step, so no two dates crowd each other.
export function axisTicks(count: number, grain: Grain): number[] {
  if (count === 0) return [];
  const ticks = Math.min(count, TICKS[grain]);
  if (ticks === 1) return [0];
  const last = count - 1;
  const step = Math.ceil(last / (ticks - 1));
  const indexes: number[] = [];
  for (let index = 0; index < last && last - index >= step / 2; index += step) indexes.push(index);
  return [...indexes, last];
}

// The points do not carry their grain, so the longest bucket tells it: a week has at most 7 days.
export function grainOf(points: readonly TrendPoint[]): Grain {
  const longest = Math.max(0, ...points.map((point) => point.day_count));
  if (longest > 7) return 'month';
  return longest > 1 ? 'week' : 'day';
}

export function fullDays(point: TrendPoint, grain: Grain): number {
  if (grain === 'month') return dayCount(monthOf(point.start));
  return grain === 'week' ? 7 : 1;
}

// A bucket is partial when it has fewer days than its week or month, or when some of its days can still change.
export function isPartial(point: TrendPoint, grain: Grain): boolean {
  return point.provisional || point.day_count < fullDays(point, grain);
}

// The buckets between the first and the last complete bucket. A partial bucket at an end would look like a fall in cost.
export function completeBuckets(points: readonly TrendPoint[]): TrendPoint[] {
  const grain = grainOf(points);
  const complete = points.map((point) => !isPartial(point, grain));
  const first = complete.indexOf(true);
  return first < 0 ? [] : points.slice(first, complete.lastIndexOf(true) + 1);
}
