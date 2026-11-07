import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { Connection, ConnectionTest } from '../../api/types.ts';
import { aConnection, allConnectors, untested } from '../../test/connections.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ConnectionsSection } from './ConnectionsSection.tsx';

const PASSED: ConnectionTest = {
  ready: true,
  checks: [
    { state: 'passed', text: 'Connected to Prometheus at 127.0.0.1:9090.' },
    { state: 'passed', text: 'Query 1 (CPU): 12 series.' },
    { state: 'warning', text: 'Query 3 (GPU): no series. Without GPU nodes, this is normal.' },
  ],
};

beforeEach(() => {
  vi.spyOn(api, 'connectors').mockResolvedValue({ connectors: allConnectors });
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function panel(): HTMLElement {
  return screen.getByRole('dialog', { name: /connection|Edit/ });
}

test('with no connections, the section says what a connection does', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  renderWithApp(<ConnectionsSection />);
  expect(await screen.findByText('No connections yet. A connection fetches metrics, inventory, or allocated cost with no files.')).toBeDefined();
  expect(screen.getByRole('button', { name: 'Add connection' })).toBeDefined();
});

test('the table shows the name, the type, the place, the schedule, and the test of each connection', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({
    connections: [
      aConnection(),
      untested({ id: 'c2', connector: 'kubernetes', name: 'Kubernetes', target: 'Context prod-eks', interval_hours: 0, available: false, reason: 'Needs a server on 127.0.0.1.' }),
    ],
  });
  renderWithApp(<ConnectionsSection />);
  const row = (await screen.findByRole('rowheader', { name: 'Prometheus' })).closest('tr');
  expect(Array.from(row?.children ?? [], (cell) => cell.textContent)).toEqual([
    'Prometheus',
    'Prometheus',
    '127.0.0.1:9090',
    'Every 24 hours',
    'Passed Nov 7',
    'EditTestDelete',
  ]);
  const local = within(screen.getByRole('rowheader', { name: 'Kubernetes' }).closest('tr') as HTMLElement);
  expect(local.getByText('Only when you run it')).toBeDefined();
  expect(local.getByText('Needs a server on 127.0.0.1.')).toBeDefined();
  expect(local.queryByRole('button', { name: 'Test Kubernetes' })).toBeNull();
});

test('the address ?add=opencost opens the panel with OpenCost chosen and the focus on it', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  renderWithApp(<ConnectionsSection />, { path: '/settings?add=opencost' });
  const dialog = await screen.findByRole('dialog', { name: 'Add connection' });
  const openCost = within(dialog).getByRole('radio', { name: /OpenCost/ });
  expect((openCost as HTMLInputElement).checked).toBe(true);
  await waitFor(() => {
    expect(document.activeElement).toBe(openCost);
  });
  expect(within(dialog).getByLabelText('Address')).toHaveProperty('value', 'http://127.0.0.1:9003');
  expect(within(dialog).getByText('kubectl port-forward -n opencost service/opencost 9003')).toBeDefined();
  expect(within(dialog).getByText('The currency of your OpenCost configuration.')).toBeDefined();
  // A connector that this server cannot use is disabled, and its line says why.
  expect(within(dialog).getByRole<HTMLInputElement>('radio', { name: /^Kubernetes/ }).disabled).toBe(true);
  expect(within(dialog).getByText('Needs a server on 127.0.0.1.')).toBeDefined();
});

test('the panel shows what the tool reads, and the policy on request', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  vi.spyOn(api, 'connectorPolicy').mockResolvedValue({ file: 'prometheus.md', text: '# Prometheus\n\nGET /api/v1/query' });
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  expect(within(dialog).getByText('Query results of the 3 queries, through GET only')).toBeDefined();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Show the policy' }));
  expect(await within(dialog).findByText(/GET \/api\/v1\/query/)).toBeDefined();
  expect(within(dialog).getByRole('button', { name: 'Copy' })).toBeDefined();
});

test('Save and test saves the defaults, locks the fields during the test, and shows each line of the result', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  const create = vi.spyOn(api, 'createConnection').mockResolvedValue(untested());
  let finish: (test: ConnectionTest) => void = () => undefined;
  vi.spyOn(api, 'testConnection').mockReturnValue(
    new Promise((resolve) => {
      finish = resolve;
    }),
  );
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  expect(within(dialog).getByText('Queries: CPU, Memory, GPU')).toBeDefined();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));

  const busy = await within(dialog).findByRole('button', { name: 'Testing…' });
  expect(busy.getAttribute('aria-disabled')).toBe('true');
  expect(within(dialog).getByLabelText('Name').matches(':disabled')).toBe(true);
  expect(create).toHaveBeenCalledWith(
    expect.objectContaining({
      connector: 'prometheus',
      name: 'Prometheus',
      interval_hours: 24,
      config: expect.objectContaining({ url: 'http://127.0.0.1:9090', auth: 'none' }) as unknown,
    }),
  );
  await act(async () => {
    finish(PASSED);
    await Promise.resolve();
  });
  expect(await within(dialog).findByText('Saved and tested. The first fetch starts now.')).toBeDefined();
  const lines = within(dialog).getAllByRole('listitem').map((item) => item.textContent);
  expect(lines).toContain('Passed Connected to Prometheus at 127.0.0.1:9090.');
  expect(lines).toContain('Warning Query 3 (GPU): no series. Without GPU nodes, this is normal.');
  expect(within(dialog).getByLabelText('Name').matches(':disabled')).toBe(false);
});

test('a second save of the panel changes the saved connection, and a failed check says how to fix it', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  vi.spyOn(api, 'createConnection').mockResolvedValue(untested());
  const update = vi.spyOn(api, 'updateConnection').mockResolvedValue(untested({ interval_hours: 0 }));
  vi.spyOn(api, 'testConnection')
    .mockResolvedValueOnce({
      ready: false,
      checks: [{ state: 'failed', text: 'Nothing answers at 127.0.0.1:9090.', fix: 'Start the server, or start kubectl port-forward to it. Then test again.' }],
    })
    .mockResolvedValueOnce(PASSED);
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(await within(dialog).findByText('Start the server, or start kubectl port-forward to it. Then test again.')).toBeDefined();
  expect(within(dialog).getByText('Saved. Fix the failed checks, then test again.')).toBeDefined();
  await userEvent.selectOptions(within(dialog).getByLabelText('Fetch'), 'Only when you run it');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(await within(dialog).findByText('Saved and tested. Fetch it from the Data screen.')).toBeDefined();
  expect(update).toHaveBeenCalledWith('c1', expect.objectContaining({ interval_hours: 0 }));
});

test('a field error of the server shows at its field, and focus goes there', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  vi.spyOn(api, 'createConnection').mockRejectedValue(
    new ApiError('problem', 422, {
      type: 'connection-invalid',
      title: 'Unprocessable Entity',
      status: 422,
      detail: 'url must not contain a user name or a password.',
      errors: [{ location: 'body.config.url', message: 'url must not contain a user name or a password.' }],
    }),
  );
  const run = vi.spyOn(api, 'testConnection');
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  const address = within(dialog).getByLabelText('Address');
  await waitFor(() => {
    expect(document.activeElement).toBe(address);
  });
  expect(within(dialog).getByText('url must not contain a user name or a password.')).toBeDefined();
  expect(address.getAttribute('aria-invalid')).toBe('true');
  expect(run).not.toHaveBeenCalled();
});

test('a name in use shows the fix at the name field', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  vi.spyOn(api, 'createConnection').mockRejectedValue(
    new ApiError('problem', 409, { type: 'connection-name-taken', title: 'Conflict', status: 409, detail: 'A connection has this name.', fix: 'Use another name.' }),
  );
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(await within(dialog).findByText('A connection has this name. Use another name.')).toBeDefined();
});

test('a second connection of a connector gets a number in its name, and an empty name is not saved', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aConnection()] });
  const create = vi.spyOn(api, 'createConnection');
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  const name = within(dialog).getByLabelText('Name');
  expect(name).toHaveProperty('value', 'Prometheus 2');
  await userEvent.clear(name);
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(within(dialog).getByText('Enter a name with 1 to 64 characters.')).toBeDefined();
  expect(document.activeElement).toBe(name);
  expect(create).not.toHaveBeenCalled();
});

test('a password shows a secret field, which goes to its own request before the test', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  vi.spyOn(api, 'createConnection').mockResolvedValue(untested());
  const secret = vi.spyOn(api, 'setConnectionSecret').mockResolvedValue(untested({ secret_set: true, secret_store: 'keychain' }));
  vi.spyOn(api, 'testConnection').mockResolvedValue(PASSED);
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  expect(within(dialog).queryByLabelText('Password')).toBeNull();
  await userEvent.selectOptions(within(dialog).getByLabelText('Sign-in'), 'Password');
  await userEvent.type(within(dialog).getByLabelText('User name'), 'ccd');
  await userEvent.type(within(dialog).getByLabelText('Password'), 's3cret');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  await within(dialog).findByText('Saved and tested. The first fetch starts now.');
  expect(secret).toHaveBeenCalledWith('c1', 's3cret');
  expect(within(dialog).getByText('The keychain stores the password.')).toBeDefined();
  expect(within(dialog).getByLabelText('Password')).toHaveProperty('value', '');
});

test('a new address of a connection with a stored password says to add the password for it', async () => {
  const stored: Connection = aConnection({
    config: { ...aConnection().config, auth: 'basic', username: 'ccd' },
    secret_set: true,
    secret_store: 'file',
  });
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [stored] });
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Edit Prometheus' }));
  const dialog = panel();
  expect(within(dialog).getByText('A file on this computer stores the password.')).toBeDefined();
  const address = within(dialog).getByLabelText('Address');
  await userEvent.clear(address);
  await userEvent.type(address, 'https://prom.example.com');
  expect(within(dialog).getByText('Add the password for this address.')).toBeDefined();
});

test('Docker has the choices every hour and only when you run it, with the help for cron', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  await userEvent.click(within(dialog).getByRole('radio', { name: /Docker/ }));
  const fetch = within(dialog).getByLabelText('Fetch');
  expect(Array.from((fetch as HTMLSelectElement).options, (option) => option.text)).toEqual(['Every hour', 'Only when you run it']);
  await userEvent.selectOptions(fetch, 'Only when you run it');
  expect(
    within(dialog).getByText('Run ccd fetch each hour, for example from cron. A CPU sample needs a fetch at most 2 hours after the previous fetch.'),
  ).toBeDefined();
});

test('a schedule from the CLI that is not on the list shows as an extra choice', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aConnection({ interval_hours: 12 })] });
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Edit Prometheus' }));
  const fetch = within(panel()).getByLabelText<HTMLSelectElement>('Fetch');
  expect(Array.from(fetch.options, (option) => option.text)).toEqual(['Every hour', 'Every 6 hours', 'Every 12 hours', 'Every 24 hours', 'Only when you run it']);
  expect(fetch.value).toBe('12');
});

test('Test runs the test of the stored connection and shows its lines in the row', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aConnection()] });
  vi.spyOn(api, 'testConnection').mockResolvedValue(PASSED);
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Test Prometheus' }));
  const row = within(screen.getByRole('rowheader', { name: 'Prometheus' }).closest('tr') as HTMLElement);
  expect(await row.findByText('Query 1 (CPU): 12 series.')).toBeDefined();
});

test('Delete shows an undo message, and Undo restores the connection', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aConnection()] });
  const remove = vi.spyOn(api, 'deleteConnection').mockResolvedValue();
  const restore = vi.spyOn(api, 'restoreConnection').mockResolvedValue(aConnection());
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Delete Prometheus' }));
  expect(remove).toHaveBeenCalledWith('c1');
  expect(await screen.findByText('Deleted Prometheus. Its imports stay.')).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
  expect(restore).toHaveBeenCalledWith('c1');
});
