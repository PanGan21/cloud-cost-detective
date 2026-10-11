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
  { field: 'BillingAccountId', label: 'mapping.field.account', help: 'mapping.help.account', constant: 'text' },
  { field: 'Tags', label: 'mapping.field.tags', help: 'mapping.help.tags' },
  { field: 'ChargeCategory', label: 'mapping.field.chargeType', help: 'mapping.help.chargeType' },
  { field: 'x_CostKind', label: 'mapping.field.costKind', help: 'mapping.help.costKind', constant: 'costKind' },
  { field: 'EffectiveCost', label: 'mapping.field.effectiveCost', help: 'mapping.help.effectiveCost' },
];

export const MORE_FIELDS: readonly FieldSpec[] = [
  { field: 'ChargePeriodEnd', label: 'mapping.field.chargeEnd', help: 'mapping.help.chargeEnd' },
  { field: 'ListCost', label: 'mapping.field.listCost', help: 'mapping.help.listCost' },
  { field: 'ProviderName', label: 'mapping.field.provider', help: 'mapping.help.provider', constant: 'text' },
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

export function fieldMapping(mapping: Mapping, field: BillingField): FieldMapping | undefined {
  return mapping.fields.find((item) => item.field === field);
}

export function withFieldMapping(mapping: Mapping, field: BillingField, next: FieldMapping | undefined): Mapping {
  const others = mapping.fields.filter((item) => item.field !== field);
  return { ...mapping, fields: next === undefined ? others : [...others, next] };
}

function hasValue(item: FieldMapping | undefined): boolean {
  if (item === undefined) return false;
  return (item.columns ?? []).length > 0 || (item.constant ?? '') !== '';
}

export function missingRequired(mapping: Mapping): BillingField[] {
  return REQUIRED_FIELDS.filter((spec) => !hasValue(fieldMapping(mapping, spec.field))).map((spec) => spec.field);
}
