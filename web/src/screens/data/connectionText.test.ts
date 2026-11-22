import { createIntl } from 'react-intl';
import { expect, test } from 'vitest';
import { messages } from '../../i18n/messages.ts';
import type { Translate } from '../../i18n/t.ts';
import { aConnection, programConnector } from '../../test/connections.ts';
import { connectorNameOf, fetchMonths, monthRanges, shortPlace } from './connectionText.ts';

const intl = createIntl({ locale: 'en-US', messages });
const t: Translate = (id, values) => intl.formatMessage({ id }, values);

test('the period of a billing fetch gives its oldest and its newest month', () => {
  expect(fetchMonths('2026-07-01T00:00:00Z', '2026-11-01T00:00:00Z')).toEqual({ from: '2026-07-01', to: '2026-10-01' });
  expect(fetchMonths('2026-12-01T00:00:00Z', '2027-01-01T00:00:00Z')).toEqual({ from: '2026-12-01', to: '2026-12-01' });
});

test('a long place is cut with an ellipsis', () => {
  expect(shortPlace('s3://my-billing/billing/ccd-focus')).toBe('s3://my-billing/billing/ccd-focus');
  expect(shortPlace('s3://my-billing-exports-of-the-company/billing/ccd-focus')).toHaveLength(36);
});

test('consecutive months make one range', () => {
  expect(monthRanges(['2026-11', '2026-08', '2026-09', '2026-12', '2027-01'])).toEqual([
    { from: '2026-08-01', to: '2026-09-01' },
    { from: '2026-11-01', to: '2027-01-01' },
  ]);
  expect(monthRanges([])).toEqual([]);
});

test('the connector name of a connection comes from the server, then from the connectors, then from the plugin', () => {
  const connection = aConnection({ connector: 'custom.cmdb' });
  expect(connectorNameOf({ ...connection, connector_name: 'CMDB' }, [], t)).toBe('CMDB');
  expect(connectorNameOf(connection, [{ ...programConnector, name: 'CMDB inventory' }], t)).toBe('CMDB inventory');
  expect(connectorNameOf(connection, [], t)).toBe('Plugin cmdb');
  expect(connectorNameOf(aConnection({ connector: 'unknown' }), [], t)).toBe('unknown');
});
