import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { Connection, ConnectionTest } from '../../api/types.ts';
import { aConnection, allConnectors, lastFetch, untested } from '../../test/connections.ts';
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
  expect(await screen.findByText('No connections yet. A connection fetches billing data, metrics, inventory, or allocated cost with no files.')).toBeDefined();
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
  // A screen reader reads the line as one text, so a space keeps the text and the fix apart.
  expect(within(dialog).getByRole('status').querySelector('li')?.textContent).toBe(
    'Failed Nothing answers at 127.0.0.1:9090. Start the server, or start kubectl port-forward to it. Then test again.',
  );
  // The status box of the panel reads the result. No second status message reads it again.
  expect(screen.getAllByText('Saved. Fix the failed checks, then test again.')).toHaveLength(1);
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

test('Test opens the panel and runs the test of the stored connection, with no save', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aConnection()] });
  let answer: (test: typeof PASSED) => void = () => undefined;
  const run = vi.spyOn(api, 'testConnection').mockReturnValue(
    new Promise((resolve) => {
      answer = resolve;
    }),
  );
  const update = vi.spyOn(api, 'updateConnection');
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Test Prometheus' }));
  const busy = await screen.findByRole('button', { name: 'Testing…' });
  expect(busy).toBe(document.activeElement);
  answer(PASSED);
  const dialog = panel();
  expect(await within(dialog).findByText('Query 1 (CPU): 12 series.')).toBeDefined();
  expect(within(dialog).getByRole('button', { name: 'Save and test connection' })).toBeDefined();
  expect(within(dialog).queryByText(/^Saved and tested/)).toBeNull();
  expect(run).toHaveBeenCalledTimes(1);
  expect(update).not.toHaveBeenCalled();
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

test('the row of a deleted connection keeps its place while Undo shows, so Undo does not move the rows below', async () => {
  const list = vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aConnection()] });
  vi.spyOn(api, 'deleteConnection').mockImplementation(() => {
    list.mockResolvedValue({ connections: [] });
    return Promise.resolve();
  });
  vi.spyOn(api, 'restoreConnection').mockImplementation(() => {
    list.mockResolvedValue({ connections: [aConnection()] });
    return Promise.resolve(aConnection());
  });
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Delete Prometheus' }));
  await screen.findByText('Deleted Prometheus. Its imports stay.');
  await waitFor(() => {
    expect(list).toHaveBeenCalledTimes(2);
  });
  // The hidden row stays in the table, and the empty state does not show.
  const row = screen.getByText('Prometheus', { selector: 'th' }).closest('tr');
  expect(row?.className).toMatch(/hiddenRow/);
  expect(row?.id).toBe('');
  expect(screen.queryByText(/^No connections yet/)).toBeNull();
  await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
  await waitFor(() => {
    expect(screen.getByText('Prometheus', { selector: 'th' }).closest('tr')?.className).toBe('');
  });
  // The focus goes to the restored row.
  await waitFor(() => {
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Edit Prometheus' }));
  });
});

test('a passed test after an edit of a connection with fetches gives the next fetch, not a first fetch', async () => {
  const fetched = aConnection({ last_fetch: lastFetch({ status: 'succeeded', started_at: '2099-11-09T10:00:00Z', finished_at: '2099-11-09T10:01:00Z' }) });
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [fetched] });
  vi.spyOn(api, 'updateConnection').mockResolvedValue(fetched);
  vi.spyOn(api, 'testConnection').mockResolvedValue(PASSED);
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Edit Prometheus' }));
  const dialog = panel();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(await within(dialog).findByText('Saved and tested. Next fetch Nov 10 at 10:00 AM.')).toBeDefined();
  expect(within(dialog).queryByText(/first fetch/)).toBeNull();
});

test('an empty field of a query opens the queries, takes the focus, and shows its error', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  const create = vi.spyOn(api, 'createConnection');
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  await userEvent.click(within(dialog).getByText('Queries: CPU, Memory, GPU'));
  const expressions = within(dialog).getAllByLabelText('Expression');
  await userEvent.clear(expressions[1] as HTMLElement);
  await userEvent.click(within(dialog).getByText('Queries: CPU, Memory, GPU'));
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  const expression = within(dialog).getAllByLabelText('Expression')[1] as HTMLElement;
  expect(document.activeElement).toBe(expression);
  expect(expression.getAttribute('aria-invalid')).toBe('true');
  expect(document.getElementById(expression.getAttribute('aria-describedby') ?? '')?.textContent).toBe('Enter a value. This field is necessary.');
  expect(create).not.toHaveBeenCalled();
});

test('Remove moves the focus to the next query, else to Add query, and clears the old query errors', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  await userEvent.click(within(dialog).getByText('Queries: CPU, Memory, GPU'));
  await userEvent.clear(within(dialog).getAllByLabelText('Label')[2] as HTMLElement);
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(within(dialog).getByText('Enter a value. This field is necessary.')).toBeDefined();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Remove query 1' }));
  expect(document.activeElement).toBe(within(dialog).getByRole('button', { name: 'Remove query 1' }));
  expect(within(dialog).queryByText('Enter a value. This field is necessary.')).toBeNull();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Remove query 2' }));
  await userEvent.click(within(dialog).getByRole('button', { name: 'Remove query 1' }));
  expect(document.activeElement).toBe(within(dialog).getByRole('button', { name: 'Add query' }));
  await userEvent.click(within(dialog).getByRole('button', { name: 'Save and test connection' }));
  expect(within(dialog).getByText('Add a query. A connection needs 1 to 20 queries.')).toBeDefined();
});

test('Add query stops at 20 queries and says why', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add connection' }));
  const dialog = panel();
  await userEvent.click(within(dialog).getByText('Queries: CPU, Memory, GPU'));
  const add = within(dialog).getByRole('button', { name: 'Add query' });
  for (let count = 3; count < 22; count += 1) await userEvent.click(add);
  expect(within(dialog).getAllByRole('button', { name: /^Remove query/ })).toHaveLength(20);
  expect(add.getAttribute('aria-disabled')).toBe('true');
  expect(document.getElementById(add.getAttribute('aria-describedby') ?? '')?.textContent).toBe('A connection can have at most 20 queries.');
  expect(within(dialog).getAllByText('A PromQL expression with at most 4,000 characters.')).toHaveLength(20);
});

// A program connection whose plugin is off: the connector list has no program, and the server says why.
function programOff(patch: Partial<Connection> = {}): Connection {
  return untested({
    id: 'p1',
    connector: 'custom.static_inventory',
    name: 'Static inventory',
    config: { path: '/srv/inventory.json' },
    target: '',
    available: false,
    reason: 'Needs the plugin static_inventory. Enable it in Settings > Plugins.',
    ...patch,
  });
}

function pluginList(state: 'off' | 'changed') {
  return {
    folder: '/home/ana/.cloud-cost-detective/plugins',
    plugins: [
      {
        name: 'static_inventory',
        type: 'connector_program' as const,
        version: '1.0.0',
        description: 'Reads servers from a file.',
        state,
        sha256: 'cc'.repeat(32),
        reason: '',
        problems: [],
        connector_id: 'custom.static_inventory',
        trust_text: '',
      },
    ],
    problems: [],
  };
}

test('a program connection whose plugin is off names the plugin as its type and opens Edit with the reason', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [programOff()] });
  vi.spyOn(api, 'plugins').mockResolvedValue(pluginList('off'));
  renderWithApp(<ConnectionsSection />);
  const row = (await screen.findByRole('rowheader', { name: 'Static inventory' })).closest('tr') as HTMLElement;
  expect(Array.from(row.children, (cell) => cell.textContent).slice(1, 3)).toEqual(['Plugin static_inventory', 'Not known']);
  await userEvent.click(within(row).getByRole('button', { name: 'Edit Static inventory' }));
  const dialog = await screen.findByRole('dialog', { name: 'Edit Static inventory' });
  expect(within(dialog).getByText(/^Needs the plugin/).textContent).toBe('Needs the plugin static_inventory. Enable it in Settings > Plugins.');
  expect(within(dialog).getByRole('link', { name: 'Settings > Plugins' }).getAttribute('href')).toBe('/settings#plugins');
  expect(dialog.contains(document.activeElement)).toBe(true);
  await userEvent.keyboard('{Escape}');
  expect(screen.queryByRole('dialog')).toBeNull();
});

test('a program connection whose plugin files changed opens Edit with the text of a changed plugin, and Delete still works', async () => {
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [programOff({ name: 'Servers', target: '/srv/inventory.json' })] });
  vi.spyOn(api, 'plugins').mockResolvedValue(pluginList('changed'));
  const remove = vi.spyOn(api, 'deleteConnection').mockResolvedValue();
  renderWithApp(<ConnectionsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Edit Servers' }));
  const dialog = await screen.findByRole('dialog', { name: 'Edit Servers' });
  expect(within(dialog).getByText(/^The plugin files changed/).textContent).toBe('The plugin files changed. Enable the plugin again in Settings > Plugins.');
  await userEvent.click(within(dialog).getByRole('link', { name: 'Settings > Plugins' }));
  expect(screen.queryByRole('dialog')).toBeNull();
  await userEvent.click(screen.getByRole('button', { name: 'Delete Servers' }));
  expect(remove).toHaveBeenCalledWith('p1');
});
