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
  if (key.kind === 'account') return t('dimension.accountTotal', { account: key.value ?? '' });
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

// "Service is Compute or Storage", or "Service is not Compute" for a filter that excludes values.
// The short form for the breadcrumbs is "Service: Compute or Storage".
export function filterText(
  filter: {
    dimension: string;
    values: readonly string[];
    missing: boolean;
    exclude?: boolean;
  },
  t: Translate,
  short = false,
): string {
  const values = [
    ...filter.values.map((value) => keyLabel(filter.dimension, { kind: 'value', value }, t)),
    ...(filter.missing ? [keyLabel(filter.dimension, { kind: 'missing' }, t)] : []),
  ].join(t('explore.or'));
  const dimension = dimensionHeading(filter.dimension, t);
  const exclude = filter.exclude === true;
  if (short)
    return t(exclude ? 'explore.crumbNot' : 'explore.crumb', {
      dimension,
      values,
    });
  return t(exclude ? 'explore.filterChipNot' : 'explore.filterChip', {
    dimension,
    values,
  });
}
