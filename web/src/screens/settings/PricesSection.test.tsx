import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { ApiError } from '../../api/client.ts';
import { api } from '../../api/endpoints.ts';
import type { UserPrice } from '../../api/types.ts';
import { findingsCoverage, usd } from '../../test/findings.ts';
import { renderWithApp } from '../../test/render.tsx';
import { PricesSection } from './PricesSection.tsx';

const price: UserPrice = {
  id: 'price-1',
  provider: 'aws',
  sku_or_type: 'vm-standard-2',
  unit: 'hour',
  amount: usd('0.115'),
  note: 'From the price list',
  created_at: '2026-10-20T10:00:00Z',
};

beforeEach(() => {
  vi.spyOn(api, 'coverage').mockResolvedValue({
    ...findingsCoverage,
    accounts: [{ provider: 'aws', billing_account_id: 'prod-main', first_date: '2026-06-03', last_date: '2026-10-08', missing_days: [], totals_months: [], currencies: ['USD'] }],
  });
  vi.spyOn(api, 'breakdown').mockResolvedValue({
    query_ref: { function: 'breakdown', params: {} },
    dimension: 'sku',
    measure: 'effective',
    period: { period: { from: '2026-07-11', to: '2026-10-08' }, day_count: 90, days_with_data: 90, provisional_days: 0, partial: false },
    reads_records: false,
    groups: [{ currency: 'USD', cost_kind: 'actual', total: usd('10'), rows: [{ key: { kind: 'value', value: 'vm-standard-4' }, amount: usd('10') }] }],
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

test('the empty list says when to add a price', async () => {
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [] });
  renderWithApp(<PricesSection />);
  expect(await screen.findByText('No prices yet. Add a price when a finding says that savings are not estimated.')).toBeDefined();
});

test('the table shows each price with its unit price in four decimals', async () => {
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [price] });
  renderWithApp(<PricesSection />);
  const row = (await screen.findByRole('rowheader', { name: 'vm-standard-2' })).closest('tr');
  expect(Array.from(row?.children ?? [], (cell) => cell.textContent)).toEqual([
    'aws',
    'vm-standard-2',
    'All regions',
    'hour',
    '0.1150 USD',
    'From the price list',
    'EditDelete',
  ]);
});

test('a save with empty fields saves nothing and shows each error at its field', async () => {
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [] });
  const create = vi.spyOn(api, 'createPrice');
  renderWithApp(<PricesSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add price' }));
  const panel = screen.getByRole('dialog', { name: 'Add price' });
  await userEvent.type(within(panel).getByLabelText('Price for each unit'), '0');
  await userEvent.click(within(panel).getByRole('button', { name: 'Save price' }));
  expect(create).not.toHaveBeenCalled();
  expect(within(panel).getByText('Type the cloud provider, for example aws.')).toBeDefined();
  expect(within(panel).getByText('Type a price more than 0, for example 0.115.')).toBeDefined();
  expect(document.activeElement).toBe(within(panel).getByLabelText('Cloud provider'));
});

test('a new price goes to the server, and the panel closes', async () => {
  vi.spyOn(api, 'prices').mockResolvedValueOnce({ prices: [] }).mockResolvedValue({ prices: [price] });
  const create = vi.spyOn(api, 'createPrice').mockResolvedValue({ price });
  renderWithApp(<PricesSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add price' }));
  const panel = screen.getByRole('dialog', { name: 'Add price' });
  await userEvent.type(within(panel).getByLabelText('Cloud provider'), 'aws');
  await userEvent.type(within(panel).getByLabelText('SKU or instance type'), 'vm-standard-2');
  await userEvent.type(within(panel).getByLabelText('Unit'), 'hour');
  await userEvent.type(within(panel).getByLabelText('Price for each unit'), '0.115');
  await userEvent.click(within(panel).getByRole('button', { name: 'Save price' }));
  expect(create).toHaveBeenCalledWith({ provider: 'aws', sku_or_type: 'vm-standard-2', unit: 'hour', amount: usd('0.115') });
  await waitFor(() => {
    expect(screen.queryByRole('dialog')).toBeNull();
  });
  expect(await screen.findByRole('rowheader', { name: 'vm-standard-2' })).toBeDefined();
});

test('a second price for the same type shows the fix at the SKU field', async () => {
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [price] });
  vi.spyOn(api, 'updatePrice').mockRejectedValue(
    new ApiError('problem', 409, { type: 'about:blank', title: 'Conflict', status: 409, detail: 'A price exists.', fix: 'Edit the price that exists.' }),
  );
  renderWithApp(<PricesSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Edit the price for vm-standard-2' }));
  const panel = screen.getByRole('dialog', { name: 'Edit the price for vm-standard-2' });
  expect(within(panel).getByLabelText<HTMLInputElement>('Price for each unit').value).toBe('0.115');
  await userEvent.click(within(panel).getByRole('button', { name: 'Save price' }));
  expect(await within(panel).findByText('A price exists. Edit the price that exists.')).toBeDefined();
  expect(document.activeElement).toBe(within(panel).getByLabelText('SKU or instance type'));
});

test('a delete shows an undo message, and undo adds the price again', async () => {
  vi.spyOn(api, 'prices').mockResolvedValueOnce({ prices: [price] }).mockResolvedValue({ prices: [] });
  const remove = vi.spyOn(api, 'deletePrice').mockResolvedValue({});
  const create = vi.spyOn(api, 'createPrice').mockResolvedValue({ price });
  renderWithApp(<PricesSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Delete the price for vm-standard-2' }));
  expect(remove).toHaveBeenCalledWith('price-1');
  expect(await screen.findByText('Deleted the price for vm-standard-2.')).toBeDefined();
  await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
  expect(create).toHaveBeenCalledWith({ provider: 'aws', sku_or_type: 'vm-standard-2', unit: 'hour', amount: usd('0.115'), note: 'From the price list' });
});

test('Escape closes the panel and returns focus to "Add price"', async () => {
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [] });
  renderWithApp(<PricesSection />);
  const add = await screen.findByRole('button', { name: 'Add price' });
  await userEvent.click(add);
  await userEvent.keyboard('{Escape}');
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(document.activeElement).toBe(add);
});

test('a saved price follows the analysis run that it started', async () => {
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [price] });
  vi.spyOn(api, 'jobs').mockResolvedValue({ jobs: [] });
  const run = { id: 'job-9', kind: 'analysis_run' as const, status: 'succeeded' as const, progress: 100, message: '', created_at: '2026-10-20T10:00:00Z' };
  vi.spyOn(api, 'deletePrice').mockResolvedValue({ job: run });
  const job = vi.spyOn(api, 'job').mockResolvedValue(run);
  renderWithApp(<PricesSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Delete the price for vm-standard-2' }));
  await waitFor(() => {
    expect(job).toHaveBeenCalledWith('job-9');
  });
});

test('the panel puts the focus in the first field and the currencies of the workspace first', async () => {
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [] });
  vi.spyOn(api, 'coverage').mockResolvedValue({
    ...findingsCoverage,
    currencies: [
      { currency: 'USD', resource_id_share: '1', tag_shares: [] },
      { currency: 'EUR', resource_id_share: '1', tag_shares: [] },
    ],
  });
  renderWithApp(<PricesSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add price' }));
  const panel = await screen.findByRole('dialog');
  await waitFor(() => {
    expect(document.activeElement).toBe(within(panel).getByRole('combobox', { name: 'Cloud provider' }));
  });
  const currency = within(panel).getByRole<HTMLSelectElement>('combobox', { name: 'Currency' });
  await waitFor(() => {
    expect(Array.from(currency.options, (option) => option.value).slice(0, 2)).toEqual(['USD', 'EUR']);
  });
});

test('a price with a decimal comma asks for a decimal point', async () => {
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [] });
  const create = vi.spyOn(api, 'createPrice');
  renderWithApp(<PricesSection />);
  await userEvent.click(await screen.findByRole('button', { name: 'Add price' }));
  const panel = await screen.findByRole('dialog');
  await userEvent.type(within(panel).getByRole('combobox', { name: 'Cloud provider' }), 'aws');
  await userEvent.type(within(panel).getByRole('combobox', { name: 'SKU or instance type' }), 'vm-standard-2');
  await userEvent.type(within(panel).getByRole('textbox', { name: 'Unit' }), 'hour');
  await userEvent.type(within(panel).getByRole('textbox', { name: 'Price for each unit' }), '0,10');
  await userEvent.click(within(panel).getByRole('button', { name: 'Save price' }));
  expect(within(panel).getByText('Use "." before the decimals, for example 3.5.')).toBeDefined();
  const amount = within(panel).getByRole('textbox', { name: 'Price for each unit' });
  await userEvent.clear(amount);
  await userEvent.type(amount, '1,000');
  await userEvent.click(within(panel).getByRole('button', { name: 'Save price' }));
  expect(within(panel).getByText('Enter the number without thousands separators, for example 1000 or 3.5.')).toBeDefined();
  expect(create).not.toHaveBeenCalled();
});

test('with the number format de-DE, a price takes a decimal comma', async () => {
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [] });
  const create = vi.spyOn(api, 'createPrice').mockResolvedValue({ price });
  renderWithApp(<PricesSection />, { locale: 'de-DE' });
  await userEvent.click(await screen.findByRole('button', { name: 'Add price' }));
  const panel = await screen.findByRole('dialog');
  expect(within(panel).getByText('A number more than 0, for example 0,115.')).toBeDefined();
  await userEvent.type(within(panel).getByRole('combobox', { name: 'Cloud provider' }), 'aws');
  await userEvent.type(within(panel).getByRole('combobox', { name: 'SKU or instance type' }), 'vm-standard-2');
  await userEvent.type(within(panel).getByRole('textbox', { name: 'Unit' }), 'hour');
  const amount = within(panel).getByRole('textbox', { name: 'Price for each unit' });
  await userEvent.type(amount, '1.000');
  await userEvent.click(within(panel).getByRole('button', { name: 'Save price' }));
  expect(within(panel).getByText('Enter the number without thousands separators, for example 1000 or 3,5.')).toBeDefined();
  await userEvent.clear(amount);
  await userEvent.type(amount, '0,115');
  await userEvent.click(within(panel).getByRole('button', { name: 'Save price' }));
  await waitFor(() => {
    expect(create).toHaveBeenCalledWith(expect.objectContaining({ amount: { amount: '0.115', currency: 'USD' } }));
  });
});

test('the rows sort with no difference between capitals and small letters', async () => {
  const second = { ...price, id: 'price-2', sku_or_type: 'VM-large' };
  const third = { ...price, id: 'price-3', sku_or_type: 'vm-medium' };
  vi.spyOn(api, 'prices').mockResolvedValue({ prices: [price, second, third] });
  renderWithApp(<PricesSection />);
  await screen.findByRole('rowheader', { name: 'vm-standard-2' });
  expect(screen.getAllByRole('rowheader').map((cell) => cell.textContent)).toEqual(['VM-large', 'vm-medium', 'vm-standard-2']);
});
