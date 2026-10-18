import type { BillingField, ValidationProblem } from '../../api/types.ts';
import type { MessageId } from '../../i18n/messages.ts';
import type { Translate } from '../../i18n/t.ts';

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
}

export function problemRows(problem: ValidationProblem, importId?: string): ExampleRows {
  return {
    examples: problem.examples,
    total: problem.row_count,
    field: problem.field,
    rejectedOf: problem.level === 'error' ? importId : undefined,
  };
}

// "2 rows: Cost is not a number. The rows are skipped." The server says what happened, and the UI says what the
// tool does, so that the words fit the number of rows.
// zone is the source time zone of the import, which the rows that cover two dates name.
export function problemSentence(problem: ValidationProblem, t: Translate, zone = 'UTC'): string {
  const values = { count: problem.row_count, message: problem.message };
  if (problem.level === 'error') return t('problems.skipped', values);
  if (problem.code === 'charge_period_spread') return t('problems.spread', values);
  if (problem.code === 'charge_period_split') return t('problems.split', { count: problem.row_count, zone });
  if (problem.code === 'optional_field_empty') return t('problems.counted', values);
  return t('problems.generic', values);
}
