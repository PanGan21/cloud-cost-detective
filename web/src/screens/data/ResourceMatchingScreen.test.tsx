import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { BillingResource, IdentityLink, IdentityPattern, UnlinkedAlias } from '../../api/types.ts';
import { findingsCoverage, usd } from '../../test/findings.ts';
import { renderWithApp } from '../../test/render.tsx';
import { ResourceMatchingScreen } from './ResourceMatchingScreen.tsx';

const exporter: UnlinkedAlias = {
  alias_source: 'metrics',
  alias: '10.0.3.4:9100',
  samples: 1680,
  last_sample: '2026-10-10T12:00:00Z',
  match_method: 'none',
  reason: 'No billing resource matches.',
  candidates: [],
};
const cache: UnlinkedAlias = {
  ...exporter,
  alias: 'api-cache',
  samples: 720,
  reason: 'Matches 2 billing resources',
  candidates: ['i-api-cache-a', 'i-api-cache-b'],
};
const link: IdentityLink = { alias_source: 'metrics', alias: 'i-web-2:9100', billing_resource_id: 'i-web-2', match_method: 'suffix' };
const resource: BillingResource = { id: 'i-api-3', service: 'Compute', billing_account_id: 'prod-main', cost_30_days: [usd('412.2')] };

beforeEach(() => {
  vi.spyOn(api, 'coverage').mockResolvedValue(findingsCoverage);
  vi.spyOn(api, 'unlinkedAliases').mockResolvedValue({ aliases: [exporter, cache] });
  vi.spyOn(api, 'identityLinks').mockResolvedValue({ links: [link] });
  vi.spyOn(api, 'billingResources').mockResolvedValue({ resources: [resource] });
  vi.spyOn(api, 'patterns').mockResolvedValue({ patterns: [] });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test('says how many resources have no link, and lists them with their reason', async () => {
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  expect(await screen.findByText('2 resources have no link to the bill. Rules cannot use them.')).toBeDefined();
  const tabs = screen.getByRole('navigation', { name: 'Resource lists' });
  expect(within(tabs).getByRole('link', { name: 'No link 2' }).getAttribute('aria-current')).toBe('page');
  expect(within(tabs).getByRole('link', { name: 'Linked 1' }).getAttribute('href')).toBe('/data/resources?tab=linked');
  const rows = within(screen.getByRole('table')).getAllByRole('row').slice(1);
  expect(Array.from(rows[0]?.children ?? [], (cell) => cell.textContent)).toEqual(['10.0.3.4:9100', 'Metrics', '1,680', 'Oct 10, 2026', 'No match', 'Choose…']);
  expect(rows[1]?.children[4]?.textContent).toBe('Matches 2');
  expect(screen.getByRole('button', { name: 'Save links (0)' }).getAttribute('aria-disabled')).toBe('true');
});

test('a choice saves nothing, and "Save links" saves all choices in one request with one undo', async () => {
  const update = vi
    .spyOn(api, 'updateIdentity')
    .mockResolvedValueOnce({ earlier: [{ alias_source: 'metrics', alias: '10.0.3.4:9100', method: 'automatic' }, { alias_source: 'metrics', alias: 'api-cache', method: 'automatic' }] })
    .mockResolvedValue({ earlier: [] });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Billing resource for 10.0.3.4:9100: Choose…' }));
  expect(document.activeElement).toBe(screen.getByRole('searchbox', { name: 'Search resources' }));
  await userEvent.click(await screen.findByRole('button', { name: /^i-api-3/ }));
  expect(screen.getByRole('button', { name: 'Billing resource for 10.0.3.4:9100: i-api-3' })).toBeDefined();

  // A candidate of "Matches 2" goes into the picker of its row.
  await userEvent.click(screen.getByRole('button', { name: 'Matches 2' }));
  await userEvent.click(screen.getByRole('button', { name: 'i-api-cache-b' }));
  expect(screen.getByRole('button', { name: 'Billing resource for api-cache: i-api-cache-b' })).toBeDefined();
  expect(update).not.toHaveBeenCalled();

  await userEvent.click(screen.getByRole('button', { name: 'Save links (2)' }));
  expect(update).toHaveBeenCalledWith([
    { alias_source: 'metrics', alias: '10.0.3.4:9100', method: 'manual', billing_resource_id: 'i-api-3' },
    { alias_source: 'metrics', alias: 'api-cache', method: 'manual', billing_resource_id: 'i-api-cache-b' },
  ]);
  expect(await screen.findByText('Linked 2 resources. Findings update after the analysis.')).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
  expect(update).toHaveBeenLastCalledWith([
    { alias_source: 'metrics', alias: '10.0.3.4:9100', method: 'automatic' },
    { alias_source: 'metrics', alias: 'api-cache', method: 'automatic' },
  ]);
});

test('"Not a billing resource" stores no link', async () => {
  const update = vi.spyOn(api, 'updateIdentity').mockResolvedValue({ earlier: [] });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Billing resource for 10.0.3.4:9100: Choose…' }));
  await userEvent.click(screen.getByRole('button', { name: 'Not a billing resource' }));
  await userEvent.click(screen.getByRole('button', { name: 'Save links (1)' }));
  expect(update).toHaveBeenCalledWith([{ alias_source: 'metrics', alias: '10.0.3.4:9100', method: 'none_manual' }]);
  expect(await screen.findByText('Saved the choice for 1 resource. Findings update after the analysis.')).toBeDefined();
});

test('Escape closes the picker and returns focus to it', async () => {
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  const picker = await screen.findByRole('button', { name: 'Billing resource for 10.0.3.4:9100: Choose…' });
  await userEvent.click(picker);
  await userEvent.keyboard('{Escape}');
  expect(screen.queryByRole('searchbox')).toBeNull();
  expect(document.activeElement).toBe(picker);
});

test('the Linked tab shows the method in words, and "Unlink" stores no link with an undo', async () => {
  const update = vi.spyOn(api, 'updateIdentity').mockResolvedValue({
    earlier: [{ alias_source: 'metrics', alias: 'i-web-2:9100', method: 'automatic' }],
  });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources?tab=linked' });
  const row = (await screen.findByRole('rowheader', { name: 'i-web-2:9100' })).closest('tr');
  expect(Array.from(row?.children ?? [], (cell) => cell.textContent)).toEqual(['i-web-2:9100', 'Metrics', 'i-web-2', 'End of ID', 'Unlink']);
  await userEvent.click(screen.getByRole('button', { name: 'Unlink i-web-2:9100' }));
  expect(update).toHaveBeenCalledWith([{ alias_source: 'metrics', alias: 'i-web-2:9100', method: 'none_manual' }]);
  expect(await screen.findByText('Removed the link of i-web-2:9100. Findings update after the analysis.')).toBeDefined();
});

test('with no metrics or inventory, the screen says how to add them', async () => {
  vi.spyOn(api, 'unlinkedAliases').mockResolvedValue({ aliases: [] });
  vi.spyOn(api, 'identityLinks').mockResolvedValue({ links: [] });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  expect(await screen.findByText(/No metrics or inventory yet\. Import a file to match resources\./)).toBeDefined();
  expect(screen.getByRole('link', { name: 'Import a file' }).getAttribute('href')).toBe('/import');
});

test('with all resources linked, the No link tab says so', async () => {
  vi.spyOn(api, 'unlinkedAliases').mockResolvedValue({ aliases: [] });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  expect(await screen.findByText('All resources have a link.')).toBeDefined();
});

test('a pattern needs one * in each text, shows a preview, and saves with the patterns that exist', async () => {
  const existing = { source: 'metrics' as const, from: '*:9100', to: '*' };
  vi.spyOn(api, 'patterns').mockResolvedValue({ patterns: [existing] });
  const preview = vi.spyOn(api, 'previewPattern').mockResolvedValue({ links: [{ alias_source: 'metrics', alias: 'i-web-2:9200', billing_resource_id: 'i-web-2', match_method: 'pattern' }] });
  const save = vi.spyOn(api, 'updatePatterns').mockResolvedValue({ patterns: [] });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Add a pattern' }));
  const panel = screen.getByRole('dialog', { name: 'Add a pattern' });
  expect(within(panel).getByText('*:9100')).toBeDefined();

  await userEvent.type(within(panel).getByLabelText('Name pattern'), 'nostar');
  await userEvent.click(within(panel).getByRole('button', { name: 'Add pattern' }));
  expect(within(panel).getAllByText('Use exactly one * in each text.')).toHaveLength(2);
  expect(save).not.toHaveBeenCalled();

  await userEvent.clear(within(panel).getByLabelText('Name pattern'));
  await userEvent.type(within(panel).getByLabelText('Name pattern'), '*:9200');
  await userEvent.type(within(panel).getByLabelText('Billing ID pattern'), '*');
  expect(await within(panel).findByText('This links 1 resource.')).toBeDefined();
  expect(preview).toHaveBeenLastCalledWith({ source: 'metrics', from: '*:9200', to: '*' });
  await userEvent.click(within(panel).getByRole('button', { name: 'Add pattern' }));
  await waitFor(() => {
    expect(save).toHaveBeenCalledWith([existing, { source: 'metrics', from: '*:9200', to: '*' }]);
  });
});

test('after a pattern delete, the focus goes to the next Delete button, or to the name pattern', async () => {
  const first = { source: 'metrics' as const, from: '*:9100', to: '*' };
  const second = { source: 'metrics' as const, from: '*:9200', to: '*' };
  let saved: IdentityPattern[] = [first, second];
  vi.spyOn(api, 'patterns').mockImplementation(() => Promise.resolve({ patterns: saved }));
  vi.spyOn(api, 'updatePatterns').mockImplementation((next) => {
    saved = next;
    return Promise.resolve({ patterns: next });
  });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Add a pattern' }));
  const panel = screen.getByRole('dialog', { name: 'Add a pattern' });
  await userEvent.click(within(panel).getByRole('button', { name: 'Delete the pattern *:9100 to *' }));
  await waitFor(() => {
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Delete the pattern *:9200 to *' }));
  });
  await userEvent.click(within(panel).getByRole('button', { name: 'Delete the pattern *:9200 to *' }));
  await waitFor(() => {
    expect(document.activeElement).toBe(within(panel).getByLabelText('Name pattern'));
  });
});

test('the arrow keys move between the search field and the options, and a press outside gives the focus back to the picker', async () => {
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  const picker = await screen.findByRole('button', { name: 'Billing resource for 10.0.3.4:9100: Choose…' });
  await userEvent.click(picker);
  await screen.findByRole('button', { name: /^i-api-3/ });
  await userEvent.keyboard('{ArrowDown}');
  expect(document.activeElement).toBe(screen.getByRole('button', { name: /^i-api-3/ }));
  await userEvent.keyboard('{ArrowDown}');
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Not a billing resource' }));
  await userEvent.keyboard('{ArrowUp}{ArrowUp}');
  expect(document.activeElement).toBe(screen.getByRole('searchbox', { name: 'Search resources' }));
  await userEvent.click(screen.getByText('2 resources have no link to the bill. Rules cannot use them.'));
  await waitFor(() => {
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Billing resource for 10.0.3.4:9100: Choose…' }));
  });
});
