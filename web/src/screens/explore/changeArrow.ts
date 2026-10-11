import type { CompareValues } from '../../api/types.ts';
import { absDecimal, compareDecimals, decimalSign } from '../../format/decimal.ts';

// Changes larger than this ratio get an arrow next to the amount.
const ARROW_LIMIT = '0.1';

// The API sends no relative change when the previous amount is zero, but any change from zero is larger than the limit.
export function changeArrow(values: CompareValues): '▲' | '▼' | undefined {
  const sign = decimalSign(values.change.amount);
  if (sign === 0) return undefined;
  const relative = values.relative_change;
  const large = relative === undefined ? decimalSign(values.a.amount) === 0 : compareDecimals(absDecimal(relative), ARROW_LIMIT) > 0;
  if (!large) return undefined;
  return sign > 0 ? '▲' : '▼';
}
