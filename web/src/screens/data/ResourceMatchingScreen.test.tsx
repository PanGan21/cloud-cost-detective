import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { api } from '../../api/endpoints.ts';
import type { BillingResource, BillingResourceList, IdentityLink, IdentityPattern, UnlinkedAlias } from '../../api/types.ts';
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
  vi.spyOn(api, 'billingResources').mockResolvedValue({ resources: [resource], total: 1 });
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
  const preview = vi
    .spyOn(api, 'previewPattern')
    .mockResolvedValue({ links: [{ alias_source: 'metrics', alias: 'i-web-2:9200', billing_resource_id: 'i-web-2', match_method: 'pattern' }], manual_decisions: 1 });
  const save = vi.spyOn(api, 'updatePatterns').mockResolvedValue({ patterns: [] });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Add a pattern' }));
  const panel = screen.getByRole('dialog', { name: 'Add a pattern' });
  expect(within(panel).getByText('*:9100')).toBeDefined();

  // The panel starts at its first field.
  expect(document.activeElement).toBe(within(panel).getByLabelText('Source'));

  await userEvent.type(within(panel).getByLabelText('Name pattern'), 'nostar');
  expect(within(panel).getByText('Type both patterns to see the resources that they link.')).toBeDefined();
  await userEvent.click(within(panel).getByRole('button', { name: 'Add pattern' }));
  expect(within(panel).getAllByText('Use exactly one * in each text.')).toHaveLength(2);
  expect(save).not.toHaveBeenCalled();
  await userEvent.type(within(panel).getByLabelText('Billing ID pattern'), '*');
  expect(within(panel).getByText('Each text needs exactly one *.')).toBeDefined();

  // A pattern with two equal texts changes no name, and a pattern of the list is there already.
  await userEvent.clear(within(panel).getByLabelText('Name pattern'));
  await userEvent.type(within(panel).getByLabelText('Name pattern'), '*');
  expect(within(panel).getByText('The name pattern and the billing ID pattern are the same, so no name changes.')).toBeDefined();
  await userEvent.type(within(panel).getByLabelText('Name pattern'), ':9100');
  expect(within(panel).getByText('The list already has this pattern.')).toBeDefined();
  await userEvent.click(within(panel).getByRole('button', { name: 'Add pattern' }));
  expect(within(panel).getByText('The list already has this pattern. Change one of the texts.')).toBeDefined();
  expect(document.activeElement).toBe(within(panel).getByLabelText('Billing ID pattern'));
  expect(save).not.toHaveBeenCalled();

  await userEvent.clear(within(panel).getByLabelText('Name pattern'));
  await userEvent.type(within(panel).getByLabelText('Name pattern'), '*:9200');
  expect(await within(panel).findByText('This links 1 resource.')).toBeDefined();
  expect(within(panel).getByText('1 resource has your decision, so the pattern does not change it.')).toBeDefined();
  expect(preview).toHaveBeenLastCalledWith({ source: 'metrics', from: '*:9200', to: '*' });
  await userEvent.click(within(panel).getByRole('button', { name: 'Add pattern' }));
  await waitFor(() => {
    expect(save).toHaveBeenCalledWith([existing, { source: 'metrics', from: '*:9200', to: '*' }]);
  });
});

test('a pattern delete has an undo that puts the pattern back in its place', async () => {
  const first = { source: 'metrics' as const, from: '*:9100', to: '*' };
  const second = { source: 'metrics' as const, from: '*:9200', to: '*' };
  let saved: IdentityPattern[] = [first, second];
  vi.spyOn(api, 'patterns').mockImplementation(() => Promise.resolve({ patterns: saved }));
  const update = vi.spyOn(api, 'updatePatterns').mockImplementation((next) => {
    saved = next;
    return Promise.resolve({ patterns: next });
  });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Add a pattern' }));
  const panel = screen.getByRole('dialog', { name: 'Add a pattern' });
  await userEvent.click(within(panel).getByRole('button', { name: 'Delete the pattern *:9100 to *' }));
  expect(await within(panel).findByText('Deleted the pattern. Findings update after the analysis.')).toBeDefined();
  expect(update).toHaveBeenLastCalledWith([second]);
  await waitFor(() => {
    expect(document.activeElement).toBe(within(panel).getByRole('button', { name: 'Undo' }));
  });

  // Each of two quick deletes has its own undo.
  await userEvent.click(within(panel).getByRole('button', { name: 'Delete the pattern *:9200 to *' }));
  await waitFor(() => {
    expect(update).toHaveBeenLastCalledWith([]);
  });
  await userEvent.click(within(panel).getByRole('button', { name: 'Undo' }));
  await waitFor(() => {
    expect(update).toHaveBeenLastCalledWith([second]);
  });
  await userEvent.click(await within(panel).findByRole('button', { name: 'Undo' }));
  await waitFor(() => {
    expect(update).toHaveBeenLastCalledWith([first, second]);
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

test('a picker shows no options while the results are for an earlier search, so a fast Enter chooses nothing old', async () => {
  let answer: (list: BillingResourceList) => void = () => undefined;
  vi.spyOn(api, 'billingResources').mockImplementation((search) =>
    search === ''
      ? Promise.resolve({ resources: [resource], total: 1 })
      : new Promise((resolve) => {
          answer = resolve;
        }),
  );
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Billing resource for 10.0.3.4:9100: Choose…' }));
  const searchbox = screen.getByRole('searchbox', { name: 'Search resources' });
  const list = (await screen.findByRole('button', { name: /^i-api-3/ })).closest('ul');
  await userEvent.type(searchbox, 'db');
  expect(list?.hasAttribute('inert')).toBe(true);
  expect(screen.getByText('Loading…')).toBeDefined();
  await userEvent.keyboard('{ArrowDown}{Enter}');
  expect(document.activeElement).toBe(searchbox);

  act(() => {
    answer({ resources: [{ ...resource, id: 'db-main' }], total: 1 });
  });
  await waitFor(() => {
    expect(list?.hasAttribute('inert')).toBe(false);
  });
  await userEvent.keyboard('{ArrowDown}');
  expect(document.activeElement).toBe(screen.getByRole('button', { name: /^db-main/ }));
});

test('the picker of an ambiguous row lists its candidates first, and says when it shows only some resources', async () => {
  // The limit cut the results to 1 of 2. The 2 candidates outside the results do not hide that.
  vi.spyOn(api, 'billingResources').mockResolvedValue({ resources: [resource], total: 2 });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Billing resource for api-cache: Choose…' }));
  await screen.findByRole('button', { name: /^i-api-3/ });
  const options = screen.getAllByRole('button').filter((button) => button.hasAttribute('data-option'));
  expect(options.map((option) => option.textContent)).toEqual(['i-api-cache-a', 'i-api-cache-b', expect.stringMatching(/^i-api-3/), 'Not a billing resource']);
  // The note compares only the results of the search with their total.
  expect(screen.getByText('Showing 1 of 2. Type to see more.')).toBeDefined();
});

test('"Use automatic matching" deletes a decision, in the picker and in the Linked tab', async () => {
  const byYou: UnlinkedAlias = { ...exporter, alias: 'web-17', match_method: 'none_manual', reason: 'Not linked by you' };
  const manual: IdentityLink = { ...link, alias: 'web-18', billing_resource_id: 'i-web-18', match_method: 'manual' };
  vi.spyOn(api, 'unlinkedAliases').mockResolvedValue({ aliases: [exporter, byYou] });
  vi.spyOn(api, 'identityLinks').mockResolvedValue({ links: [link, manual] });
  const update = vi.spyOn(api, 'updateIdentity').mockResolvedValue({ earlier: [] });
  const { router } = renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Billing resource for 10.0.3.4:9100: Choose…' }));
  expect(screen.queryByRole('button', { name: 'Use automatic matching' })).toBeNull();
  await userEvent.keyboard('{Escape}');
  await userEvent.click(screen.getByRole('button', { name: 'Billing resource for web-17: Choose…' }));
  await userEvent.click(screen.getByRole('button', { name: 'Use automatic matching' }));
  await userEvent.click(screen.getByRole('button', { name: 'Save links (1)' }));
  expect(update).toHaveBeenCalledWith([{ alias_source: 'metrics', alias: 'web-17', method: 'automatic' }]);

  await router.navigate({ to: '/data/resources', search: { tab: 'linked' } });
  expect(await screen.findByRole('button', { name: 'Unlink web-18' })).toBeDefined();
  expect(screen.queryByRole('button', { name: 'Use automatic matching for i-web-2:9100' })).toBeNull();
  await userEvent.click(screen.getByRole('button', { name: 'Use automatic matching for web-18' }));
  expect(update).toHaveBeenLastCalledWith([{ alias_source: 'metrics', alias: 'web-18', method: 'automatic' }]);
  expect(await screen.findByText('Automatic matching applies to web-18 again. Findings update after the analysis.')).toBeDefined();
});

test('each of two quick Unlinks has its own undo', async () => {
  const other: IdentityLink = { ...link, alias: 'i-web-3:9100', billing_resource_id: 'i-web-3' };
  vi.spyOn(api, 'identityLinks').mockResolvedValue({ links: [link, other] });
  const update = vi.spyOn(api, 'updateIdentity').mockImplementation((changes) =>
    Promise.resolve({ earlier: changes.map((item) => ({ ...item, method: 'automatic' as const })) }),
  );
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources?tab=linked' });
  await userEvent.click(await screen.findByRole('button', { name: 'Unlink i-web-2:9100' }));
  await userEvent.click(screen.getByRole('button', { name: 'Unlink i-web-3:9100' }));
  expect(await screen.findByText('Removed the link of i-web-3:9100. Findings update after the analysis.')).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
  expect(update).toHaveBeenLastCalledWith([{ alias_source: 'metrics', alias: 'i-web-3:9100', method: 'automatic' }]);
  expect(await screen.findByText('Removed the link of i-web-2:9100. Findings update after the analysis.')).toBeDefined();
  // The earlier message takes the place of "Undone.", so the two never show together.
  await waitFor(() => {
    expect(update).toHaveBeenCalledTimes(3);
  });
  expect(screen.queryByText('Undone. Findings update after the analysis.')).toBeNull();
  await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
  expect(update).toHaveBeenLastCalledWith([{ alias_source: 'metrics', alias: 'i-web-2:9100', method: 'automatic' }]);
  expect(await screen.findByText('Undone. Findings update after the analysis.')).toBeDefined();
});

test('the save count drops the choices of rows that new data removed', async () => {
  const unlinked = vi.spyOn(api, 'unlinkedAliases').mockResolvedValue({ aliases: [exporter, cache] });
  vi.spyOn(api, 'updatePatterns').mockResolvedValue({ patterns: [] });
  vi.spyOn(api, 'previewPattern').mockResolvedValue({ links: [], manual_decisions: 0 });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Billing resource for 10.0.3.4:9100: Choose…' }));
  await userEvent.click(await screen.findByRole('button', { name: /^i-api-3/ }));
  await userEvent.click(screen.getByRole('button', { name: 'Billing resource for api-cache: Choose…' }));
  await userEvent.click(screen.getByRole('button', { name: 'Not a billing resource' }));
  const save = screen.getByRole('button', { name: 'Save links (2)' });
  expect(save.parentElement?.className).toMatch(/pending/);

  // A pattern links 10.0.3.4:9100, so its row and its choice go.
  unlinked.mockResolvedValue({ aliases: [cache] });
  await userEvent.click(screen.getByRole('button', { name: 'Add a pattern' }));
  const panel = screen.getByRole('dialog', { name: 'Add a pattern' });
  await userEvent.type(within(panel).getByLabelText('Name pattern'), '*:9100');
  await userEvent.type(within(panel).getByLabelText('Billing ID pattern'), '*');
  await userEvent.click(within(panel).getByRole('button', { name: 'Add pattern' }));
  expect(await screen.findByRole('button', { name: 'Save links (1)' })).toBeDefined();
});

test('ArrowDown goes from "Matches 2" into its candidates', async () => {
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  const matches = await screen.findByRole('button', { name: 'Matches 2' });
  matches.focus();
  await userEvent.keyboard('{Enter}');
  await userEvent.keyboard('{ArrowDown}');
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'i-api-cache-a' }));
  await userEvent.keyboard('{ArrowDown}');
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'i-api-cache-b' }));
});

test('a press on the heading gives the focus back to the picker', async () => {
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  const picker = await screen.findByRole('button', { name: 'Billing resource for 10.0.3.4:9100: Choose…' });
  await userEvent.click(picker);
  await userEvent.click(screen.getByRole('heading', { name: 'Resource matching' }));
  expect(screen.queryByRole('searchbox')).toBeNull();
  expect(document.activeElement).toBe(picker);
});

test('a picker near the bottom of the screen opens above its button, inside the screen, with a fixed height', async () => {
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  const picker = await screen.findByRole('button', { name: 'Billing resource for 10.0.3.4:9100: Choose…' });
  const bottom = window.innerHeight - 8;
  vi.spyOn(picker, 'getBoundingClientRect').mockReturnValue(DOMRect.fromRect({ x: 600, y: bottom - 40, width: 256, height: 40 }));
  await userEvent.click(picker);
  const panel = screen.getByRole('searchbox').closest<HTMLElement>('[style]');
  expect(panel?.style.top).toBe('');
  expect(panel?.style.bottom).toBe(`${String(window.innerHeight - (bottom - 40) + 4)}px`);
  const height = panel?.style.height ?? '';
  expect(parseFloat(height)).toBeLessThanOrEqual(bottom - 40 - 4);
  // New results do not change the place or the height of the panel.
  await userEvent.type(screen.getByRole('searchbox'), 'db');
  expect(panel?.style.height).toBe(height);
  expect(panel?.style.bottom).toBe(`${String(window.innerHeight - (bottom - 40) + 4)}px`);
});

test('a failed undo keeps its message, and a second click while the undo runs sends nothing', async () => {
  let fail: (error: Error) => void = () => undefined;
  const update = vi
    .spyOn(api, 'updateIdentity')
    .mockResolvedValueOnce({ earlier: [{ alias_source: 'metrics', alias: 'i-web-2:9100', method: 'automatic' }] })
    .mockImplementationOnce(
      () =>
        new Promise((_, reject) => {
          fail = reject;
        }),
    )
    .mockResolvedValue({ earlier: [] });
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources?tab=linked' });
  await userEvent.click(await screen.findByRole('button', { name: 'Unlink i-web-2:9100' }));
  const undo = await screen.findByRole('button', { name: 'Undo' });
  await userEvent.click(undo);
  await userEvent.click(undo);
  expect(update).toHaveBeenCalledTimes(2);
  act(() => {
    fail(new Error('The server stopped.'));
  });
  expect(await screen.findByText(/The server stopped/)).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
  expect(update).toHaveBeenCalledTimes(3);
  expect(update).toHaveBeenLastCalledWith([{ alias_source: 'metrics', alias: 'i-web-2:9100', method: 'automatic' }]);
  await waitFor(() => {
    expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull();
  });
});

test('a failed undo of a pattern delete keeps its message, so the user can try again', async () => {
  const first = { source: 'metrics' as const, from: '*:9100', to: '*' };
  let saved: IdentityPattern[] = [first];
  vi.spyOn(api, 'patterns').mockImplementation(() => Promise.resolve({ patterns: saved }));
  const store = (next: IdentityPattern[]) => {
    saved = next;
    return Promise.resolve({ patterns: next });
  };
  const update = vi
    .spyOn(api, 'updatePatterns')
    .mockImplementationOnce(store)
    .mockRejectedValueOnce(new Error('The server stopped.'))
    .mockImplementation(store);
  renderWithApp(<ResourceMatchingScreen />, { path: '/data/resources' });
  await userEvent.click(await screen.findByRole('button', { name: 'Add a pattern' }));
  const panel = screen.getByRole('dialog', { name: 'Add a pattern' });
  await userEvent.click(within(panel).getByRole('button', { name: 'Delete the pattern *:9100 to *' }));
  await userEvent.click(await within(panel).findByRole('button', { name: 'Undo' }));
  expect(await within(panel).findByText(/The server stopped/)).toBeDefined();
  await userEvent.click(within(panel).getByRole('button', { name: 'Undo' }));
  await waitFor(() => {
    expect(within(panel).queryByRole('button', { name: 'Undo' })).toBeNull();
  });
  expect(update).toHaveBeenLastCalledWith([first]);
});
