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

// The fills of the series of one chart, in the order of the ids. A single series stays quiet. Several series
// take the validated categorical slots by a hash of their id, so the color follows the entity, not its rank.
// Two ids with the same slot in one chart: the later one takes the next free slot. "Other" is always neutral.
export function seriesFills(ids: readonly string[]): string[] {
  if (ids.length <= 1) return ids.map(() => 'var(--bar-quiet)');
  const taken = new Set<number>();
  return ids.map((id) => {
    if (id.startsWith('other:')) return 'var(--series-other)';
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
