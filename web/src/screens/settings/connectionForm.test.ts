import { expect, test } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { aBillingConnection, aConnection, awsExportConnector, dockerConnector, lastFetch, prometheusConnector } from '../../test/connections.ts';
import {
  defaultName,
  draftOf,
  fieldShows,
  nextFetchAfterTest,
  problemsOf,
  requestOf,
  scheduleChoices,
  secretGoesAway,
  serverProblems,
  withoutQueryProblems,
} from './connectionForm.ts';

test('the schedule choices of Docker stop at 2 hours, and a value from the CLI shows in its order', () => {
  expect(scheduleChoices(prometheusConnector, 24)).toEqual([1, 6, 24, 0]);
  expect(scheduleChoices(prometheusConnector, 12)).toEqual([1, 6, 12, 24, 0]);
  expect(scheduleChoices(dockerConnector, 1)).toEqual([1, 0]);
  expect(scheduleChoices(dockerConnector, 2)).toEqual([1, 2, 0]);
});

test('a new name ignores case and takes the next free number', () => {
  expect(defaultName(prometheusConnector, [])).toBe('Prometheus');
  expect(defaultName(prometheusConnector, [aConnection({ name: 'prometheus' }), aConnection({ name: 'Prometheus 2' })])).toBe('Prometheus 3');
});

test('a list field takes commas or semicolons, and the request has no secret', () => {
  const draft = draftOf(prometheusConnector, []);
  const request = requestOf(prometheusConnector, { ...draft, secret: 'hidden', values: { ...draft.values, url: ' http://127.0.0.1:9090 ' } });
  expect(request.config).not.toHaveProperty('secret');
  expect(request.config?.url).toBe('http://127.0.0.1:9090');
  expect(request.interval_hours).toBe(24);
  expect(draftOf(dockerConnector, []).intervalHours).toBe(1);
});

test('an empty field of a query has its problem at that field', () => {
  const draft = draftOf(prometheusConnector, []);
  const queries = draft.queries.map((query, index) => (index === 1 ? { ...query, expression: ' ', alias_label: '' } : query));
  const problems = problemsOf(prometheusConnector, { ...draft, queries });
  expect(Object.keys(problems)).toEqual(['queries-1-expression', 'queries-1-alias_label']);
  expect(problems['queries-1-expression']).toEqual({ id: 'connections.error.required' });
  expect(problemsOf(prometheusConnector, { ...draft, queries: [] }).queries).toEqual({ id: 'connections.error.queries' });
});

test('a new list of queries removes the problems of the queries only', () => {
  expect(withoutQueryProblems({ name: 'A', queries: 'B', 'queries-0-label': 'C' }, 'queries')).toEqual({ name: 'A' });
});

test('the next fetch after a test is one interval after the last fetch, and none before the first fetch', () => {
  expect(nextFetchAfterTest(aConnection())).toBeUndefined();
  expect(nextFetchAfterTest(aConnection({ interval_hours: 6, last_fetch: lastFetch({ started_at: '2026-11-07T10:00:00Z' }) }))).toBe('2026-11-07T16:00:00.000Z');
  // A failed fetch runs again after 1 hour.
  expect(nextFetchAfterTest(aConnection({ interval_hours: 24, last_fetch: lastFetch({ status: 'failed', started_at: '2026-11-07T10:00:00Z' }) }))).toBe(
    '2026-11-07T11:00:00.000Z',
  );
});

test('the user name is necessary only for a password', () => {
  const draft = draftOf(prometheusConnector, []);
  expect(problemsOf(prometheusConnector, draft).username).toBeUndefined();
  expect(problemsOf(prometheusConnector, { ...draft, values: { ...draft.values, auth: 'basic' } }).username).toEqual({ id: 'connections.error.required' });
});

test('a new address or a change between password and token removes the stored secret', () => {
  const stored = aConnection({ config: { url: 'http://127.0.0.1:9090', auth: 'basic' }, secret_set: true, secret_store: 'keychain' });
  const draft = draftOf(prometheusConnector, [], stored);
  expect(secretGoesAway(stored, draft)).toBe(false);
  expect(secretGoesAway(stored, { ...draft, values: { ...draft.values, url: 'https://prom.example.com' } })).toBe(true);
  expect(secretGoesAway(stored, { ...draft, values: { ...draft.values, auth: 'bearer' } })).toBe(true);
  // A secret from the environment goes to each address.
  expect(secretGoesAway({ ...stored, secret_store: 'env' }, { ...draft, values: { ...draft.values, url: 'https://x.example.com' } })).toBe(false);
});

test('a server error names its field, and a name in use belongs to the name field', () => {
  const invalid = new ApiError('problem', 422, {
    type: 'connection-invalid',
    title: 'Unprocessable Entity',
    status: 422,
    detail: 'queries: Query 2 has no alias label.',
    errors: [
      { location: 'body.config.queries[1].alias_label', message: 'Query 2 has no alias label.' },
      { location: 'body.interval_hours', message: 'The interval must be 0, 1, or 2 hours for Docker.' },
    ],
  });
  const shown = ['name', 'interval_hours', 'url', 'queries'];
  expect(serverProblems(invalid, shown)).toEqual({ 'queries-1-alias_label': 'Query 2 has no alias label.', interval_hours: 'The interval must be 0, 1, or 2 hours for Docker.' });
  const taken = new ApiError('problem', 409, { type: 'connection-name-taken', title: 'Conflict', status: 409, detail: 'A connection has this name.', fix: 'Use another name.' });
  expect(serverProblems(taken, shown)).toEqual({ name: 'A connection has this name. Use another name.' });
  expect(serverProblems(new ApiError('network', 0), shown)).toBeUndefined();
});

test('a server error of a field that does not show goes to the general error note', () => {
  const invalid = new ApiError('problem', 422, {
    type: 'connection-invalid',
    title: 'Unprocessable Entity',
    status: 422,
    detail: 'config: The configuration is not valid.',
    errors: [{ location: 'body.config', message: 'The configuration is not valid.' }],
  });
  expect(serverProblems(invalid, ['name', 'interval_hours', 'url'])).toBeUndefined();
  const hidden = new ApiError('problem', 422, {
    type: 'connection-invalid',
    title: 'Unprocessable Entity',
    status: 422,
    detail: 'username: Add a user name.',
    errors: [{ location: 'body.config.username', message: 'Add a user name.' }],
  });
  expect(serverProblems(hidden, ['name', 'interval_hours', 'url'])).toBeUndefined();
});

test('a billing connection keeps its secret only for the same sign-in, access key ID, account, and container', () => {
  const stored = aBillingConnection();
  const draft = draftOf(awsExportConnector, [], stored);
  expect(secretGoesAway(stored, draft)).toBe(false);
  expect(secretGoesAway(stored, { ...draft, values: { ...draft.values, bucket: 'other' } })).toBe(false);
  expect(secretGoesAway(stored, { ...draft, values: { ...draft.values, access_key_id: 'AKIAOTHER' } })).toBe(true);
  expect(secretGoesAway(stored, { ...draft, values: { ...draft.values, auth: 'profile' } })).toBe(true);
});

test('a field with "when" shows only for its values, and a number goes to the server as a number', () => {
  const draft = draftOf(awsExportConnector, []);
  const field = (name: string) => {
    const found = awsExportConnector.fields.find((item) => item.name === name);
    if (found === undefined) throw new Error(`No field ${name}.`);
    return found;
  };
  expect(fieldShows(field('profile'), draft)).toBe(true);
  expect(fieldShows(field('secret'), draft)).toBe(false);
  const withKey = { ...draft, values: { ...draft.values, auth: 'access_key' } };
  expect(fieldShows(field('secret'), withKey)).toBe(true);
  expect(requestOf(awsExportConnector, withKey).config).toEqual(expect.objectContaining({ history_months: 3 }));
  expect(problemsOf(awsExportConnector, { ...draft, values: { ...draft.values, history_months: '2.5' } }).history_months).toEqual({
    id: 'connections.error.number',
    values: { min: 0, max: 36 },
  });
});

test('a server that does not bind to 127.0.0.1 gives a new connection the sign-in with a stored secret', () => {
  expect(draftOf(awsExportConnector, [], undefined, true).values.auth).toBe('profile');
  expect(draftOf(awsExportConnector, [], undefined, false).values.auth).toBe('access_key');
});
