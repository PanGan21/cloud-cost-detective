import { expect, test, type Locator, type Page } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

interface ServerInfo {
  port: number;
  token: string;
}

const here = dirname(fileURLToPath(import.meta.url));
const ccdBin = resolve(process.env.CCD_BIN ?? join(here, '..', '..', 'bin', 'ccd'));

let workspace: string;
let server: ChildProcess;
let info: ServerInfo;

async function waitServerInfo(dir: string): Promise<ServerInfo> {
  const file = join(dir, 'server.json');
  for (let i = 0; i < 300; i++) {
    if (existsSync(file)) return JSON.parse(readFileSync(file, 'utf8')) as ServerInfo;
    if (server.exitCode !== null) throw new Error(`ccd start ended with code ${String(server.exitCode)}`);
    await new Promise((done) => setTimeout(done, 100));
  }
  throw new Error('ccd start wrote no server.json in 30 s');
}

test.beforeAll(async () => {
  if (!existsSync(ccdBin)) throw new Error(`Cannot find ${ccdBin}. Run "make build" first, or set CCD_BIN.`);
  workspace = mkdtempSync(join(tmpdir(), 'ccd-browser-'));
  server = spawn(ccdBin, ['start', '--workspace', workspace, '--port', '0', '--no-browser'], { stdio: 'inherit' });
  info = await waitServerInfo(workspace);
});

test.afterAll(async () => {
  if (server.exitCode === null) {
    const stopped = new Promise((done) => server.once('exit', done));
    server.kill('SIGINT');
    await stopped;
  }
  rmSync(workspace, { recursive: true, force: true });
});

// watchErrors fails the test on script errors and on API answers with an error status.
function watchErrors(page: Page): string[] {
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(`page error: ${error.message}`));
  page.on('response', (response) => {
    if (response.url().includes('/api/') && response.status() >= 400) {
      errors.push(`${response.request().method()} ${response.url()} answered ${String(response.status())}`);
    }
  });
  return errors;
}

async function apiRecordsCount(page: Page, body: object): Promise<number> {
  const response = await page.request.post(`http://127.0.0.1:${String(info.port)}/api/v1/query/records`, {
    headers: { Authorization: `Bearer ${info.token}` },
    data: { ...body, limit: 1 },
  });
  expect(response.status()).toBe(200);
  return ((await response.json()) as { total_count: number }).total_count;
}

test('first start, overview, explore, records drawer, data, and reload', async ({ page }) => {
  const errors = watchErrors(page);
  const base = `http://127.0.0.1:${String(info.port)}`;

  await page.goto(`${base}/?token=${info.token}`);
  await expect(page).toHaveURL(`${base}/`);
  await expect(page.getByRole('heading', { level: 1, name: 'See where your cloud money goes.' })).toBeVisible();

  await page.getByRole('button', { name: 'Try with sample data' }).click();
  const answer = page.getByRole('heading', { level: 1, name: /^You spent .+ USD in / });
  await expect(answer).toBeVisible({ timeout: 60_000 });
  const bridge = page.getByRole('figure', { name: /^How .+ became .+$/ });
  await expect(bridge).toBeVisible();
  await expect(bridge.getByRole('button', { name: /^Usage and price for / }).first()).toBeVisible();
  await expect(bridge.getByRole('link', { name: /USD$/ }).first()).toBeVisible();

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Explore' }).click();
  const usd = page.getByRole('region', { name: 'USD' });
  const firstRow = usd.getByRole('table').getByRole('rowheader').first().getByRole('link');
  const drilled = (await firstRow.textContent()) ?? '';
  await firstRow.click();
  await expect(page).toHaveURL(/[?&]filter=service%3D/);
  await expect(page).toHaveURL(/[?&]by=resource/);
  const steps = page.getByRole('navigation', { name: 'Drill-down steps' });
  await expect(steps).toContainText(drilled);
  await expect(steps).toContainText('by resource');
  await expect(usd.getByRole('columnheader', { name: 'Resource' })).toBeVisible();

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Overview' }).click();
  await answer.getByRole('link', { name: /USD$/ }).first().click();
  const drawer = page.getByRole('dialog', { name: /USD$/ });
  await checkUSDDrawer(page, drawer);

  await page.reload();
  await checkUSDDrawer(page, page.getByRole('dialog', { name: /USD$/ }));
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(answer).toBeVisible();

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Data' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Data' })).toBeVisible();
  const imports = page.getByRole('region', { name: 'Imports' });
  await expect(imports.getByRole('rowheader').getByRole('link', { name: 'sample-billing.csv', exact: true })).toBeVisible();
  await expect(imports.getByRole('rowheader', { name: 'sample-billing-2026-09-restated.csv', exact: true })).toBeVisible();

  await page.reload();
  await expect(page.getByRole('heading', { level: 1, name: 'Data' })).toBeVisible();
  await expect(imports.getByRole('rowheader').getByRole('link', { name: 'sample-billing.csv', exact: true })).toBeVisible();
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Overview' }).click();
  await expect(answer).toBeVisible();

  expect(errors).toEqual([]);
});

// checkUSDDrawer checks that the records drawer of the September USD total lists USD records only.
async function checkUSDDrawer(page: Page, drawer: Locator) {
  await expect(drawer).toBeVisible();
  const rows = drawer.getByRole('table').getByRole('rowgroup').nth(1).getByRole('row');
  await expect(rows.first()).toBeVisible();
  const amounts = await rows.evaluateAll((items) => items.map((row) => row.lastElementChild?.textContent ?? ''));
  expect(amounts.length).toBeGreaterThan(0);
  for (const value of amounts) expect(value).toMatch(/ USD$/);
  await expect(drawer).not.toContainText('EUR');
  const counted = await drawer.getByText(/^[\d,]+ cost records?$/).textContent();
  const shown = Number((counted ?? '').replace(/[^\d]/g, ''));
  const september = { from: '2026-09-01', to: '2026-09-30' };
  expect(shown).toBe(await apiRecordsCount(page, { period: september, scope: { currencies: ['USD'], cost_kinds: ['actual'] } }));
  expect(shown).toBeLessThan(await apiRecordsCount(page, { period: september }));
}
