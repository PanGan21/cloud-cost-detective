import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { Plugin, PluginList } from '../../api/types.ts';
import { aConnection } from '../../test/connections.ts';
import { renderWithApp } from '../../test/render.tsx';
import { PluginsSection } from './PluginsSection.tsx';

const FOLDER = '/home/ana/.cloud-cost-detective/plugins';
const RULE_TRUST = 'This rule runs in a sandbox. It can read your cost data but cannot send it anywhere.';
const PROGRAM_TRUST =
  'This program is third-party code. It runs with your user permissions and can send data over the network. The tool cannot limit its requests.';

const mapping: Plugin = {
  name: 'acme_billing',
  type: 'mapping',
  version: '1.0.0',
  description: 'Reads the billing CSV of the Acme cloud.',
  state: 'on',
  sha256: 'aa'.repeat(32),
  reason: '',
  problems: [],
  trust_text: '',
  profile_id: 'custom.acme_billing',
  profile_name: 'Acme billing',
};

const yamlRule: Plugin = {
  name: 'nat_gateway_cost',
  type: 'yaml_rule',
  version: '1.0.0',
  description: 'Finds NAT gateways that cost more than their traffic.',
  state: 'off',
  sha256: '3fa2c1d09e4b'.padEnd(64, '0'),
  reason: '',
  problems: [],
  rule_id: 'custom.nat_gateway_cost',
  trust_text: RULE_TRUST,
};

const wasmRule: Plugin = {
  name: 'weekend_cost',
  type: 'wasm_rule',
  version: '0.2.0',
  description: 'Finds costs that do not drop on weekends.',
  state: 'changed',
  reason: 'The files of this plugin changed after you enabled it. Enable it again to trust the new files.',
  sha256: 'bb'.repeat(32),
  problems: [],
  rule_id: 'custom.weekend_cost',
  trust_text: RULE_TRUST,
};

const program: Plugin = {
  name: 'cmdb',
  type: 'connector_program',
  version: '1.2.0',
  description: 'Reads servers and volumes from the CMDB.',
  state: 'on',
  sha256: 'cc'.repeat(32),
  reason: '',
  problems: [],
  connector_id: 'custom.cmdb',
  permissions: ['The server list of the CMDB API'],
  produces: ['inventory'],
  trust_text: PROGRAM_TRUST,
};

const invalid: Plugin = {
  name: 'broken',
  type: 'yaml_rule',
  version: '1.0.0',
  description: 'A rule with a typo.',
  state: 'invalid',
  reason: 'plugin.yaml has the unknown key rule.querry.',
  problems: [{ text: 'plugin.yaml has the unknown key rule.querry.', fix: 'Remove the key or correct its name.' }],
  sha256: '',
  rule_id: 'custom.broken',
  trust_text: RULE_TRUST,
};

function list(plugins: Plugin[], problems: PluginList['problems'] = []): PluginList {
  return { folder: FOLDER, plugins, problems };
}

function row(name: string): HTMLElement {
  return screen.getByRole('rowheader', { name }).closest('tbody') as HTMLElement;
}

beforeEach(() => {
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [] });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test('with no plugins, the section says where to put one', async () => {
  vi.spyOn(api, 'plugins').mockResolvedValue(list([]));
  renderWithApp(<PluginsSection />);
  const empty = await screen.findByText(/^No plugins yet\./);
  expect(empty.textContent).toBe(`No plugins yet. Put a plugin folder in ${FOLDER}, or run ccd plugins install PATH.`);
  expect(screen.queryByRole('table')).toBeNull();
});

test('the table shows the type, the version, the state, and the actions of each plugin', async () => {
  vi.spyOn(api, 'plugins').mockResolvedValue(list([mapping, invalid, program, yamlRule, wasmRule]));
  renderWithApp(<PluginsSection />);
  await screen.findByRole('table');
  const cells = (name: string) => Array.from(row(name).querySelector('tr')?.children ?? [], (cell) => cell.textContent);
  expect(cells('acme_billing')).toEqual(['acme_billing', 'Mapping profile', '1.0.0', 'On', 'Remove']);
  expect(cells('nat_gateway_cost')).toEqual(['nat_gateway_cost', 'YAML rule', '1.0.0', 'Off', 'EnableRemove']);
  expect(cells('weekend_cost')).toEqual(['weekend_cost', 'WASM rule', '0.2.0', 'Off: the files changed', 'EnableRemove']);
  expect(cells('cmdb')).toEqual(['cmdb', 'Connection program', '1.2.0', 'On', 'DisableRemove']);
  expect(cells('broken')).toEqual(['broken', 'YAML rule', '1.0.0', 'Not valid', 'Remove']);
  // A changed plugin shows its reason, and an invalid plugin its first problem and fix, under the row.
  expect(within(row('weekend_cost')).getByText(wasmRule.reason)).toBeDefined();
  expect(within(row('broken')).getByText('plugin.yaml has the unknown key rule.querry.')).toBeDefined();
  expect(within(row('broken')).getByText('Remove the key or correct its name.')).toBeDefined();
  expect(screen.getByText(FOLDER)).toBeDefined();
});

test('the problems of the folder show under the table with their fixes', async () => {
  vi.spyOn(api, 'plugins').mockResolvedValue(
    list([mapping], [{ path: 'notes.txt', text: 'notes.txt is not a plugin. A plugin needs its own folder with a plugin.yaml file.', fix: 'Remove the file.' }]),
  );
  renderWithApp(<PluginsSection />);
  expect(await screen.findByText('notes.txt is not a plugin. A plugin needs its own folder with a plugin.yaml file.')).toBeDefined();
  expect(screen.getByText('Remove the file.')).toBeDefined();
});

test('the enable dialog shows the fingerprint and the trust text, starts on Cancel, and sends the hash that it shows', async () => {
  vi.spyOn(api, 'plugins').mockResolvedValue(list([yamlRule]));
  const enable = vi.spyOn(api, 'enablePlugin').mockResolvedValue({ plugin: { ...yamlRule, state: 'on' } });
  renderWithApp(<PluginsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Enable nat_gateway_cost' }));
  const dialog = screen.getByRole('dialog', { name: 'Enable nat_gateway_cost?' });
  expect(within(dialog).getByText('YAML rule')).toBeDefined();
  expect(within(dialog).getByText('1.0.0')).toBeDefined();
  expect(within(dialog).getByText(yamlRule.description)).toBeDefined();
  expect(within(dialog).getByText('3fa2c1d09e4b')).toBeDefined();
  expect(within(dialog).getByText(RULE_TRUST)).toBeDefined();
  expect(document.activeElement).toBe(within(dialog).getByRole('button', { name: 'Cancel' }));
  await userEvent.click(within(dialog).getByRole('button', { name: 'Enable plugin' }));
  expect(enable).toHaveBeenCalledWith('nat_gateway_cost', yamlRule.sha256);
  expect(await screen.findByText('Enabled nat_gateway_cost. An analysis run starts now.')).toBeDefined();
  expect(screen.queryByRole('dialog')).toBeNull();
});

test('the enable dialog of a program shows the full hash and what the program reads, and the result links to Connections', async () => {
  const off = { ...program, state: 'off' as const };
  vi.spyOn(api, 'plugins').mockResolvedValue(list([off]));
  vi.spyOn(api, 'enablePlugin').mockResolvedValue({ plugin: program });
  renderWithApp(<PluginsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Enable cmdb' }));
  const dialog = screen.getByRole('dialog', { name: 'Enable cmdb?' });
  expect(within(dialog).getByText('cc'.repeat(32))).toBeDefined();
  expect(within(dialog).getByText('The program says it reads:')).toBeDefined();
  expect(within(dialog).getByText('The server list of the CMDB API')).toBeDefined();
  expect(within(dialog).getByText(PROGRAM_TRUST)).toBeDefined();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Enable plugin' }));
  const status = await screen.findByText(/^Enabled cmdb\./);
  expect(status.textContent).toBe('Enabled cmdb. Add a connection in Connections.');
  expect(within(status).getByRole('link', { name: 'Connections' }).getAttribute('href')).toBe('#connections');
});

test('a 409 shows its text and fix in the dialog and loads the new details', async () => {
  vi.spyOn(api, 'plugins').mockResolvedValue(list([yamlRule]));
  const changed = { ...yamlRule, version: '1.0.1', sha256: '9d8e7f6a5b4c'.padEnd(64, '1') };
  vi.spyOn(api, 'plugin').mockResolvedValue(changed);
  const enable = vi
    .spyOn(api, 'enablePlugin')
    .mockRejectedValueOnce(
      new ApiError('problem', 409, {
        type: 'plugin-changed',
        title: 'Conflict',
        status: 409,
        detail: 'The plugin files changed after you opened this dialog.',
        fix: 'Read the new details, then enable the plugin again.',
      }),
    )
    .mockResolvedValueOnce({ plugin: { ...changed, state: 'on' } });
  renderWithApp(<PluginsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Enable nat_gateway_cost' }));
  const dialog = screen.getByRole('dialog');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Enable plugin' }));
  expect(await within(dialog).findByText('The plugin files changed after you opened this dialog.')).toBeDefined();
  expect(within(dialog).getByText('Read the new details, then enable the plugin again.')).toBeDefined();
  expect(await within(dialog).findByText('9d8e7f6a5b4c')).toBeDefined();
  expect(within(dialog).getByText('1.0.1')).toBeDefined();
  // The focus goes back to Cancel, so a second Enter does not trust files that the user did not read.
  const cancel = within(dialog).getByRole('button', { name: 'Cancel' });
  expect(document.activeElement).toBe(cancel);
  expect(cancel.getAttribute('aria-describedby')).not.toBeNull();
  expect(document.getElementById(cancel.getAttribute('aria-describedby') ?? '')?.textContent).toBe(
    'The plugin files changed after you opened this dialog.Read the new details, then enable the plugin again.',
  );
  await userEvent.click(within(dialog).getByRole('button', { name: 'Enable plugin' }));
  expect(enable).toHaveBeenLastCalledWith('nat_gateway_cost', changed.sha256);
  await waitFor(() => {
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});

test('the enable of a program that has connections does not say to add one', async () => {
  vi.spyOn(api, 'plugins').mockResolvedValue(list([{ ...program, state: 'off' }]));
  vi.spyOn(api, 'connections').mockResolvedValue({ connections: [aConnection({ connector: 'custom.cmdb', name: 'CMDB prod' })] });
  vi.spyOn(api, 'enablePlugin').mockResolvedValue({ plugin: program });
  renderWithApp(<PluginsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Enable cmdb' }));
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Enable plugin' }));
  expect((await screen.findByText(/^Enabled cmdb\./)).textContent).toBe('Enabled cmdb.');
});

test('Disable needs no dialog and keeps the focus on the button', async () => {
  const on = { ...yamlRule, state: 'on' as const };
  const plugins = vi.spyOn(api, 'plugins').mockResolvedValue(list([on]));
  vi.spyOn(api, 'disablePlugin').mockImplementation(() => {
    plugins.mockResolvedValue(list([yamlRule]));
    return Promise.resolve({ plugin: yamlRule });
  });
  renderWithApp(<PluginsSection />);
  const button = await screen.findByRole('button', { name: 'Disable nat_gateway_cost' });
  await userEvent.click(button);
  expect(await screen.findByText('Disabled nat_gateway_cost. Its findings stay in the list.')).toBeDefined();
  expect(screen.queryByRole('dialog')).toBeNull();
  await screen.findByRole('button', { name: 'Enable nat_gateway_cost' });
  expect(document.activeElement).toBe(button);
});

test('the remove dialog of a program names its connections, and the removal says what it deleted', async () => {
  const plugins = vi.spyOn(api, 'plugins').mockResolvedValue(list([program]));
  vi.spyOn(api, 'connections').mockResolvedValue({
    connections: [aConnection({ id: 'c1', connector: 'custom.cmdb', name: 'CMDB prod' }), aConnection({ id: 'c2', connector: 'custom.cmdb', name: 'CMDB test' }), aConnection({ id: 'c3' })],
  });
  const remove = vi.spyOn(api, 'removePlugin').mockImplementation(() => {
    plugins.mockResolvedValue(list([]));
    return Promise.resolve({ deleted_connections: 2 });
  });
  renderWithApp(<PluginsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Remove cmdb' }));
  const dialog = screen.getByRole('dialog', { name: 'Remove cmdb?' });
  expect(within(dialog).getByText('The tool deletes the plugin folder. The tool deletes its 2 connections. Their imports stay.')).toBeDefined();
  expect(document.activeElement).toBe(within(dialog).getByRole('button', { name: 'Cancel' }));
  await userEvent.click(within(dialog).getByRole('button', { name: 'Remove plugin' }));
  expect(remove).toHaveBeenCalledWith('cmdb');
  expect(await screen.findByText('Removed cmdb. Deleted 2 connections. Their imports stay.')).toBeDefined();
  expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'Plugins' }));
});

test('the remove dialog of a rule says that its findings stay', async () => {
  vi.spyOn(api, 'plugins').mockResolvedValue(list([yamlRule]));
  renderWithApp(<PluginsSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Remove nat_gateway_cost' }));
  const dialog = screen.getByRole('dialog', { name: 'Remove nat_gateway_cost?' });
  expect(within(dialog).getByText('The tool deletes the plugin folder. Its findings stay in the list.')).toBeDefined();
  await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByRole('dialog')).toBeNull();
});
