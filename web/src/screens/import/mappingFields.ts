import type { BillingField, FieldMapping, Mapping } from '../../api/types.ts';
import type { MessageId } from '../../i18n/messages.ts';

export interface FieldSpec {
  field: BillingField;
  label: MessageId;
  // What the field enables, or what happens when the file does not have it.
  help: MessageId | undefined;
  // Shown when a required field has no column.
  error?: MessageId;
  // The user can give one value for all rows instead of a column.
  constant?: 'text' | 'currency' | 'costKind';
}

export const REQUIRED_FIELDS: readonly FieldSpec[] = [
  { field: 'ChargePeriodStart', label: 'mapping.field.chargeDate', help: undefined, error: 'mapping.error.chargeDate' },
  { field: 'BilledCost', label: 'mapping.field.cost', help: undefined, error: 'mapping.error.cost' },
  { field: 'BillingCurrency', label: 'mapping.field.currency', help: undefined, error: 'mapping.error.currency', constant: 'currency' },
  { field: 'ServiceName', label: 'mapping.field.service', help: undefined, error: 'mapping.error.service' },
];

export const OPTIONAL_FIELDS: readonly FieldSpec[] = [
  { field: 'ResourceId', label: 'mapping.field.resourceId', help: 'mapping.help.resourceId' },
  { field: 'ProviderName', label: 'mapping.field.provider', help: 'mapping.help.provider', error: 'mapping.error.provider', constant: 'text' },
  { field: 'BillingAccountId', label: 'mapping.field.account', help: 'mapping.help.account', error: 'mapping.error.account', constant: 'text' },
  { field: 'Tags', label: 'mapping.field.tags', help: 'mapping.help.tags' },
  { field: 'ChargeCategory', label: 'mapping.field.chargeType', help: 'mapping.help.chargeType' },
  { field: 'x_CostKind', label: 'mapping.field.costKind', help: 'mapping.help.costKind', constant: 'costKind' },
  { field: 'EffectiveCost', label: 'mapping.field.effectiveCost', help: 'mapping.help.effectiveCost' },
];

export const MORE_FIELDS: readonly FieldSpec[] = [
  { field: 'ChargePeriodEnd', label: 'mapping.field.chargeEnd', help: 'mapping.help.chargeEnd' },
  { field: 'ListCost', label: 'mapping.field.listCost', help: 'mapping.help.listCost' },
  { field: 'SubAccountId', label: 'mapping.field.subAccount', help: undefined },
  { field: 'ServiceCategory', label: 'mapping.field.serviceCategory', help: 'mapping.help.serviceCategory' },
  { field: 'ResourceName', label: 'mapping.field.resourceName', help: undefined },
  { field: 'RegionId', label: 'mapping.field.region', help: undefined },
  { field: 'SkuId', label: 'mapping.field.sku', help: undefined },
  { field: 'SkuPriceId', label: 'mapping.field.skuPrice', help: undefined },
  { field: 'PricingCategory', label: 'mapping.field.pricingCategory', help: undefined },
  { field: 'ConsumedQuantity', label: 'mapping.field.quantity', help: 'mapping.help.quantity' },
  { field: 'ConsumedUnit', label: 'mapping.field.unit', help: undefined },
  { field: 'ChargeFrequency', label: 'mapping.field.frequency', help: 'mapping.help.frequency' },
  { field: 'BillingPeriodStart', label: 'mapping.field.invoiceMonth', help: 'mapping.help.invoiceMonth' },
  { field: 'x_LineItemId', label: 'mapping.field.lineId', help: 'mapping.help.lineId' },
  { field: 'x_SourceTimeZone', label: 'mapping.field.timeZoneColumn', help: 'mapping.help.timeZoneColumn' },
];

// The source partition needs a provider and an account for each row. A file with no column for them gets
// one preset value for all rows, which the user can change (section 5.1.3).
const PARTITION_PRESETS: Partial<Record<BillingField, string>> = { ProviderName: 'Unknown', BillingAccountId: 'Unknown' };

export const ALL_FIELDS: readonly FieldSpec[] = [...REQUIRED_FIELDS, ...OPTIONAL_FIELDS, ...MORE_FIELDS];

export function fieldSpec(field: BillingField): FieldSpec | undefined {
  return ALL_FIELDS.find((spec) => spec.field === field);
}

export function fieldMapping(mapping: Mapping, field: BillingField): FieldMapping | undefined {
  return mapping.fields.find((item) => item.field === field);
}

export function withFieldMapping(mapping: Mapping, field: BillingField, next: FieldMapping | undefined): Mapping {
  const others = mapping.fields.filter((item) => item.field !== field);
  return { ...mapping, fields: next === undefined ? others : [...others, next] };
}

export function hasValue(item: FieldMapping | undefined): boolean {
  if (item === undefined) return false;
  return (item.columns ?? []).length > 0 || (item.constant ?? '') !== '' || (item.column_prefix ?? '') !== '';
}

// A field with an error message needs a value: the required fields and the fields of the source partition.
export function missingRequired(mapping: Mapping): BillingField[] {
  return ALL_FIELDS.filter((spec) => spec.error !== undefined && !hasValue(fieldMapping(mapping, spec.field))).map((spec) => spec.field);
}

// A file with no currency column needs one currency for all rows, so the field starts as a currency choice.
// A file with no provider or account column starts with a preset value. A mapping with no time zone uses UTC.
export function initialMapping(proposed: Mapping | undefined): Mapping {
  let mapping = proposed ?? { fields: [], source_time_zone: 'UTC' };
  if (mapping.source_time_zone === '') mapping = { ...mapping, source_time_zone: 'UTC' };
  if (fieldMapping(mapping, 'BillingCurrency') === undefined) {
    mapping = withFieldMapping(mapping, 'BillingCurrency', { field: 'BillingCurrency', constant: '' });
  }
  for (const [field, constant] of Object.entries(PARTITION_PRESETS) as [BillingField, string][]) {
    if (fieldMapping(mapping, field) === undefined) mapping = withFieldMapping(mapping, field, { field, constant });
  }
  return mapping;
}

// The server reads tags as a JSON object or as "key=value;key=value" text (section 5.1.3).
export function parsesAsTags(value: string): boolean {
  const text = value.trim();
  if (text === '') return true;
  if (text.startsWith('{')) {
    try {
      const parsed: unknown = JSON.parse(text);
      return typeof parsed === 'object' && parsed !== null && !Array.isArray(parsed);
    } catch {
      return false;
    }
  }
  return text.split(';').every((pair) => pair.trim() === '' || pair.includes('='));
}

const TAG_PREFIXES = ['tag:', 'tag_', 'tags.', 'label_', 'labels.', 'resourcetags/'];

// The usual prefix of columns that hold one tag each, if the file has such columns.
export function guessTagPrefix(columns: readonly string[]): string {
  const lower = columns.map((name) => name.toLowerCase());
  return TAG_PREFIXES.find((prefix) => lower.some((name) => name.length > prefix.length && name.startsWith(prefix))) ?? 'tag:';
}

// The columns whose names start with the prefix, compared without case like the server does.
export function tagColumns(columns: readonly string[], prefix: string): string[] {
  const lower = prefix.toLowerCase();
  return columns.filter((name) => prefix !== '' && name.length > prefix.length && name.toLowerCase().startsWith(lower));
}
