import type { ReactNode } from 'react';
import { FormattedMessage } from 'react-intl';
import type { MessageId } from './messages.ts';

// A message whose values can be elements, for example an Amount inside a sentence.
export function Msg({ id, values }: { id: MessageId; values: Record<string, ReactNode> }) {
  return <FormattedMessage id={id} values={values} />;
}
