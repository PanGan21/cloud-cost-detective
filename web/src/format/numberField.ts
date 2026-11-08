import type { Translate } from '../i18n/t.ts';
import type { NumberRead } from './number.ts';
import type { Formatters } from './useFormat.ts';

// The error of a number field that the user typed, with the examples in the number format of the user.
export function numberProblem(read: NumberRead, t: Translate, format: Formatters): string | undefined {
  const example = format.decimal('3.5');
  switch (read.problem) {
    case undefined:
      return undefined;
    case 'grouped':
      return t('settings.paramErrorGrouped', { example });
    case 'separator':
      return t('settings.paramErrorSeparator', { separator: format.decimalSeparator, example });
    case 'invalid':
      return t('settings.paramErrorNumber', { example });
  }
}
