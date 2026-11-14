import { expect, test, type Page } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { startFakePrometheus, type FakePrometheus } from './fake-prometheus.ts';

interface ServerInfo {
  port: number;
  token: string;
}

const here = dirname(fileURLToPath(import.meta.url));
const ccdBin = resolve(process.env.CCD_BIN ?? join(here, '..', '..', 'bin', 'ccd'));

let workspace: string;
let server: ChildProcess;
let info: ServerInfo;
let base: string;
let fake: FakePrometheus;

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
  fake = await startFakePrometheus();
  workspace = mkdtempSync(join(tmpdir(), 'ccd-connections-'));
  const home = join(workspace, 'home');
  mkdirSync(home);
  // With the file store and a home folder in the workspace, the test does not use the keychain or the files of the user.
  server = spawn(ccdBin, ['start', '--workspace', join(workspace, 'ws'), '--port', '0', '--no-browser'], {
    stdio: 'inherit',
    env: { ...process.env, HOME: home, CCD_SECRET_STORE: 'file' },
  });
  info = await waitServerInfo(join(workspace, 'ws'));
  base = `http://127.0.0.1:${String(info.port)}`;
});

test.afterAll(async () => {
  if (server.exitCode === null) {
    const stopped = new Promise((done) => server.once('exit', done));
    server.kill('SIGINT');
    await stopped;
  }
  await fake.close();
  rmSync(workspace, { recursive: true, force: true });
});

// watchErrors fails the test on script errors, console errors, and on API answers with an error status.
function watchErrors(page: Page): string[] {
  const errors: string[] = [];
  page.on('pageerror', (error) => errors.push(`page error: ${error.message}`));
  page.on('console', (message) => {
    if (message.type() === 'error') errors.push(`console error: ${message.text()}`);
  });
  page.on('response', (response) => {
    if (response.url().includes('/api/') && response.status() >= 400) {
      errors.push(`${response.request().method()} ${response.url()} answered ${String(response.status())}`);
    }
  });
  return errors;
}

async function shot(page: Page, name: string) {
  await page.screenshot({ path: test.info().outputPath(`${name}.png`), fullPage: true });
}

test('add a Prometheus connection, test it, fetch now, and see the fetch on the connection page', async ({ page }) => {
  const errors = watchErrors(page);
  await page.goto(`${base}/?token=${info.token}`);
  await expect(page).toHaveURL(`${base}/`);
  await page.setViewportSize({ width: 1440, height: 900 });

  await page.goto(`${base}/settings#connections`);
  const section = page.getByRole('region', { name: 'Connections' });
  await expect(section.getByText('No connections yet. A connection fetches billing data, metrics, inventory, or allocated cost with no files.')).toBeVisible();
  await section.getByRole('button', { name: 'Add connection' }).click();
  // After the save, the title of the panel is "Edit Prometheus".
  const panel = page.getByRole('dialog');
  await expect(panel).toHaveAccessibleName('Add connection');
  // The billing choices come first (section 13.5.10), so the user selects Prometheus.
  await expect(panel.getByRole('radio', { name: /^AWS billing export/ })).toBeChecked();
  await panel.getByText('Prometheus', { exact: true }).click();
  await expect(panel.getByRole('radio', { name: /^Prometheus/ })).toBeChecked();
  await panel.getByLabel('Address', { exact: true }).fill(fake.address);
  // A fetch only when the user runs it, so that "Fetch now" starts the first fetch.
  await panel.getByLabel('Fetch', { exact: true }).selectOption({ label: 'Only when you run it' });
  await panel.getByRole('button', { name: 'Save and test connection' }).click();
  await expect(panel.getByText('Saved and tested. Fetch it from the Data screen.')).toBeVisible({ timeout: 60_000 });
  const port = new URL(fake.address).host;
  await expect(panel.getByRole('status').getByRole('listitem')).toHaveText([
    `Passed Connected to Prometheus at ${port}.`,
    'Passed Query 1 (CPU): 1 series.',
    'Passed Query 2 (Memory): 1 series.',
    'Passed Query 3 (GPU): 1 series.',
  ]);
  await shot(page, 'connection-tested');
  await panel.getByRole('button', { name: 'Close' }).click();
  const row = section.getByRole('row', { name: /Prometheus/ });
  await expect(row).toContainText('Only when you run it');
  await expect(row).toContainText(/Passed \w{3} \d{1,2}/);

  await page.goto(`${base}/data`);
  const fetchNow = page.getByRole('button', { name: 'Fetch now from Prometheus' });
  await fetchNow.click();
  await expect(page.getByText(/^Fetched .+: [\d,]+ samples$/)).toBeVisible({ timeout: 90_000 });
  await shot(page, 'data-fetched');

  await page.getByRole('link', { name: 'Prometheus', exact: true }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Prometheus' })).toBeVisible();
  await expect(page.getByText(`Prometheus at ${port}. Only when you run it.`)).toBeVisible();
  const fetchRow = page.getByRole('region', { name: 'Fetches table' }).getByRole('row').nth(1);
  await expect(fetchRow).toContainText(/[\d,]+ samples/);
  await expect(fetchRow.getByRole('cell').nth(1)).toHaveText(/^\w{3} \d{1,2}(, \d{4})? to \w{3} \d{1,2}, \d{4}$/);
  await shot(page, 'connection-page');
  await fetchRow.getByRole('link', { name: /Metrics/ }).click();
  await expect(page).toHaveURL(/\/data\/imports\//);
  await expect(page.getByText(/^From the connection Prometheus, fetch of \w{3} \d{1,2} at .+$/)).toBeVisible();
  expect(errors).toEqual([]);
});
