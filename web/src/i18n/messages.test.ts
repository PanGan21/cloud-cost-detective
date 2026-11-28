import { createIntl } from 'react-intl';
import { expect, test } from 'vitest';
import { messages, type MessageId } from './messages.ts';

test('every message is valid ICU MessageFormat in sentence case', () => {
  const errors: string[] = [];
  const intl = createIntl({
    locale: 'en',
    messages,
    onError: (error) => {
      errors.push(error.message);
    },
  });
  for (const id of Object.keys(messages) as MessageId[]) {
    // Each argument gets 1, which suits plural, select, and plain arguments.
    const names = Array.from(messages[id].matchAll(/\{(\w+)/g), (match) => match[1] ?? '');
    const text = intl.formatMessage({ id }, Object.fromEntries(names.map((name) => [name, 1])));
    expect(text, id).not.toBe(id);
    expect(text, id).not.toMatch(/\b[A-Z]{2,}\b(?<!SKU|CSV|HTML|JSON|PDF|ID|AWS|USD|EUR|UTC|MB|GB|FOCUS|S3|AI|API|SSH|CCD|KB|TB|CPU|GPU|ISO|SAS|CLI|YAML|WASM)/);
  }
  expect(errors).toEqual([]);
});

test('the overview link names the currency after the findings', () => {
  const intl = createIntl({ locale: 'en', messages });
  expect(intl.formatMessage({ id: 'overview.seeAll' }, { count: 1, currency: 'USD' })).toBe('See 1 finding in USD');
  expect(intl.formatMessage({ id: 'overview.seeAll' }, { count: 104, currency: 'USD' })).toBe('See all 104 findings in USD');
});
