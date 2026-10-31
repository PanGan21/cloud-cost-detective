import type { BillingField, ValidationProblem } from '../../api/types.ts';
import type { MessageId } from '../../i18n/messages.ts';
import type { Translate } from '../../i18n/t.ts';
import { fieldSpec } from '../import/mappingFields.ts';

export type ProblemExample = ValidationProblem['examples'][number];

// The example rows of one line: up to 20 rows from the server, the count of all rows, and the field with the problem.
export interface ExampleRows {
  examples: ProblemExample[];
  total: number;
  field?: BillingField | undefined;
  // The heading of the value column when the value is not the field with the problem.
  valueLabel?: MessageId | undefined;
  // Set for rejected rows. The rows that the list does not show are in the rejected-rows file.
  rejectedOf?: string | undefined;
  // Set for changed rows. The rows that the list does not show are in the changed-rows file.
  changedOf?: string | undefined;
}

// Bad amounts with and without a separator hint are separate problems of the same code and field.
export function problemKey(problem: ValidationProblem): string {
  return `${problem.code}:${problem.field ?? ''}:${problem.decimal_hint ?? ''}`;
}

export function problemRows(problem: ValidationProblem, importId?: string): ExampleRows {
  return {
    examples: problem.examples,
    total: problem.row_count,
    field: problem.field,
    rejectedOf: problem.level === 'error' ? importId : undefined,
  };
}

// "Resource ID" becomes "resource ID" inside a sentence. A name that starts with an acronym, such as "SKU", stays.
function inSentence(label: string): string {
  const second = label.charAt(1);
  return second !== '' && second === second.toUpperCase() && second !== second.toLowerCase()
    ? label
    : label.charAt(0).toLowerCase() + label.slice(1);
}

function fieldName(problem: ValidationProblem, t: Translate): string {
  if (problem.field === undefined) return '';
  const spec = fieldSpec(problem.field);
  return spec === undefined ? problem.field : inSentence(t(spec.label));
}

// The lines of metrics and inventory that the server writes in full, with their own counts (sections 5.1.8 and 5.1.9).
const FULL_LINES: readonly ValidationProblem['code'][] = [
  'metric_name_unknown',
  'resource_type_unknown',
  'samples_sparse',
  'differs_from_workspace',
  'alias_unlinked',
  'outside_billing_dates',
];

function whatHappened(problem: ValidationProblem, t: Translate, options: SentenceOptions): string {
  if (FULL_LINES.includes(problem.code)) return problem.message;
  const count = problem.row_count;
  const field = fieldName(problem, t);
  switch (problem.code) {
    case 'required_field_empty':
    case 'optional_field_empty':
      return t('problems.noValue', { count, field });
    case 'amount_invalid': {
      const text = t('problems.notNumber', { count, field });
      return problem.decimal_hint === undefined ? text : `${text} ${t(`problems.hint.${problem.decimal_hint}`)}`;
    }
    case 'date_invalid':
      return problem.field === 'ChargePeriodEnd' ? t('problems.notEndDate', { count }) : t('problems.notDate', { count, field });
    case 'currency_invalid':
      return t('problems.notCurrency', { count });
    case 'value_invalid':
      if (problem.field === undefined) return t('problems.extraValues', { count });
      return problem.field === 'Tags' ? t('problems.badTags', { count }) : t('problems.unknownValue', { count, field });
    case 'charge_category_inferred':
      return t('problems.noChargeType', { count });
    case 'purchase_not_spread':
      return t('problems.purchaseNotSpread', { count });
    case 'charge_date_future':
      return problem.check_date === undefined
        ? t('problems.generic', { count, message: problem.message })
        : t('problems.future', { count, date: options.formatDate(problem.check_date) });
    case 'charge_period_spread':
      return t('problems.spread', { count });
    case 'charge_period_split':
      return t('problems.split', { count, zone: options.zone ?? 'UTC' });
    case 'value_too_large':
      return t('problems.tooLarge', { count, field });
    case 'tag_keys_merged':
      return t('problems.tagKeysMerged', { count });
    default:
      return t('problems.generic', { count, message: problem.message });
  }
}

export interface SentenceOptions {
  // The source time zone of the import, which the rows that cover two dates name.
  zone?: string | undefined;
  formatDate: (iso: string) => string;
}

// "12 rows have no resource ID. They still count in all totals." Each line says what the rows have, and then what
// the tool does with them, so that all lines read the same way.
export function problemSentence(problem: ValidationProblem, t: Translate, options: SentenceOptions): string {
  const text = whatHappened(problem, t, options);
  if (problem.level === 'error') return `${text} ${t('problems.rowsSkipped', { count: problem.row_count })}`;
  if (problem.code === 'optional_field_empty') return `${text} ${t('problems.rowsCounted', { count: problem.row_count })}`;
  return text;
}
