import type { BillingField, ValidationProblem } from '../../api/types.ts';
import type { MessageId } from '../../i18n/messages.ts';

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
