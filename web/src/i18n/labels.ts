import type { CostKind, DimensionKey, Measure } from '../api/types.ts';
import { tagKeyOf } from '../state/dimensions.ts';
import type { MessageId } from './messages.ts';
import type { Translate } from './t.ts';

export const MEASURE_LABELS: Record<Measure, MessageId> = {
  effective: 'measure.effective',
  billed: 'measure.billed',
  list: 'measure.list',
};

export const MEASURE_HELP: Record<Measure, MessageId> = {
  effective: 'measure.effective.help',
  billed: 'measure.billed.help',
  list: 'measure.list.help',
};

// The measure inside the Explore sentence: "Show effective cost by service".
export const MEASURE_IN_SENTENCE: Record<Measure, MessageId> = {
  effective: 'explore.measure.effective',
  billed: 'explore.measure.billed',
  list: 'explore.measure.list',
};

export const COST_KIND_LABELS: Record<CostKind, MessageId> = {
  actual: 'costKind.actual',
  estimated: 'costKind.estimated',
  allocated: 'costKind.allocated',
};

function selector(dimension: string): { dimension: string; key: string } {
  const key = tagKeyOf(dimension);
  return key === undefined ? { dimension, key: '' } : { dimension: 'tag', key };
}

// "service", "tag env". For use inside sentences.
export function dimensionName(dimension: string, t: Translate): string {
  return t('dimension.name', selector(dimension));
}

// "Service", "Tag env". For column headings and menu items.
export function dimensionHeading(dimension: string, t: Translate): string {
  return t('dimension.heading', selector(dimension));
}

export function keyLabel(dimension: string, key: DimensionKey, t: Translate): string {
  if (key.kind === 'missing') return t('dimension.missing', selector(dimension));
  if (key.kind === 'other') return t('dimension.other', { count: key.other_count ?? 0 });
  const value = key.value ?? '';
  switch (dimension) {
    case 'charge_category':
      return t('value.chargeCategory', { value });
    case 'charge_frequency':
      return t('value.chargeFrequency', { value });
    case 'pricing_category':
      return t('value.pricingCategory', { value });
    default:
      return key.label ?? value;
  }
}

export function restLabel(dimension: string, count: number, t: Translate): string {
  return t('dimension.rest', { ...selector(dimension), count });
}
