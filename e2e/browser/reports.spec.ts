import { expect, test, type Page } from '@playwright/test';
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
let base: string;

async function waitServerInfo(dir: string): Promise<ServerInfo> {
  const file = join(dir, 'server.json');
  for (let i = 0; i < 300; i++) {
    if (existsSync(file)) return JSON.parse(readFileSync(file, 'utf8')) as ServerInfo;
    if (server.exitCode !== null) throw new Error(`ccd start ended with code ${String(server.exitCode)}`);
    await new Promise((done) => setTimeout(done, 100));
  }
  throw new Error('ccd start wrote no server.json in 30 s');
}

// The tests share one workspace with the sample data, and run in order.
test.describe.configure({ mode: 'serial' });
// The trace tries to run a script in the sandboxed preview frame, and Chrome logs a console error for it.
test.use({ trace: 'off' });

test.beforeAll(async () => {
  if (!existsSync(ccdBin)) throw new Error(`Cannot find ${ccdBin}. Run "make build" first, or set CCD_BIN.`);
  workspace = mkdtempSync(join(tmpdir(), 'ccd-reports-'));
  server = spawn(ccdBin, ['start', '--workspace', workspace, '--port', '0', '--no-browser'], { stdio: 'inherit' });
  info = await waitServerInfo(workspace);
  base = `http://127.0.0.1:${String(info.port)}`;
});

test.afterAll(async () => {
  if (server.exitCode === null) {
    const stopped = new Promise((done) => server.once('exit', done));
    server.kill('SIGINT');
    await stopped;
  }
  rmSync(workspace, { recursive: true, force: true });
});

// watchErrors collects script errors, console errors, and API answers with an error status.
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

async function api(page: Page, method: string, path: string) {
  return page.request.fetch(`${base}/api/v1${path}`, { method, headers: { Authorization: `Bearer ${info.token}` } });
}

async function waitJobs(page: Page) {
  for (let i = 0; i < 300; i++) {
    const response = await api(page, 'GET', '/jobs?status=queued,running');
    if (((await response.json()) as { jobs: unknown[] }).jobs.length === 0) return;
    await page.waitForTimeout(100);
  }
  throw new Error('The jobs did not end in 30 s');
}

async function signIn(page: Page) {
  await page.goto(`${base}/?token=${info.token}`);
  await expect(page).toHaveURL(`${base}/`);
}

async function shot(page: Page, name: string) {
  await page.screenshot({ path: test.info().outputPath(`${name}.png`), fullPage: true });
}

async function accountIds(page: Page): Promise<string[]> {
  const response = await api(page, 'GET', '/coverage');
  expect(response.status()).toBe(200);
  return ((await response.json()) as { accounts: { billing_account_id: string }[] }).accounts.map((account) => account.billing_account_id);
}

async function exportReport(page: Page): Promise<{ name: string; text: string }> {
  const download = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Export report' }).click();
  const file = await download;
  const path = await file.path();
  return { name: file.suggestedFilename(), text: readFileSync(path, 'utf8') };
}

test('load the sample', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.getByRole('button', { name: 'Try with sample data' }).click();
  await expect(page.getByRole('heading', { level: 1, name: /^You spent .+ USD in / })).toBeVisible({ timeout: 60_000 });
  await waitJobs(page);
  expect(errors).toEqual([]);
});

test('the defaults, the preview, and an HTML export', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  const previewResponse = page.waitForResponse((response) => response.url().endsWith('/api/v1/reports/preview'));
  await page.goto(`${base}/reports`);
  await expect(page.getByRole('heading', { level: 1, name: 'Export a report' })).toBeVisible();
  await expect(page.getByText('Reports that you export appear here.')).toBeVisible();

  const period = page.getByLabel('Period');
  await expect(period).toHaveValue('2026-09');
  await expect(page.getByLabel('Compare')).toHaveValue('2026-08');
  const statuses = page.getByRole('group', { name: 'Findings' });
  await expect(statuses.getByRole('checkbox', { name: 'Open' })).toBeChecked();
  await expect(statuses.getByRole('checkbox', { name: 'Acknowledged' })).toBeChecked();
  await expect(statuses.getByRole('checkbox', { name: 'Dismissed' })).not.toBeChecked();
  await expect(statuses.getByRole('checkbox', { name: 'Resolved' })).toBeChecked();
  await expect(page.getByRole('radio', { name: 'HTML, prints to PDF' })).toBeChecked();
  await expect(page.getByRole('checkbox', { name: 'Hide account and resource IDs' })).not.toBeChecked();

  const frame = page.getByTitle(/^Preview of Cost report, September 2026$/);
  await expect(frame).toBeVisible();
  // The frame is a sandbox with no scripts, so Playwright cannot examine its content. The answer of the API shows what it holds.
  const preview = (await (await previewResponse).json()) as { html: string };
  expect(preview.html).toContain('Cost report, September 2026');
  await expect(frame).toHaveAttribute('srcdoc', preview.html);
  await shot(page, 'reports-1440');

  const { name, text } = await exportReport(page);
  expect(name).toBe('report-2026-09.html');
  expect(text).toContain('Cost report, September 2026');
  expect(text).toContain('What to look at first');
  // The plain report shows the account IDs, so the redacted test below checks real IDs.
  for (const id of await accountIds(page)) expect(text, `account ID ${id}`).toContain(id);
  await expect(page.getByText('Exported report-2026-09.html.')).toBeAttached();
  await expect(page.getByRole('button', { name: 'Download report-2026-09.html' })).toBeVisible();
  expect(errors).toEqual([]);
});

test('a redacted export hides the account IDs', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.goto(`${base}/reports`);
  await page.getByRole('checkbox', { name: 'Hide account and resource IDs' }).check();
  const { name, text } = await exportReport(page);
  expect(name).toBe('report-2026-09-ids-hidden.html');
  const ids = await accountIds(page);
  expect(ids.length).toBeGreaterThan(0);
  for (const id of ids) expect(text, `account ID ${id}`).not.toContain(id);
  expect(text).toContain('account-1');

  const row = page.getByRole('row').filter({ has: page.getByRole('button', { name: `Download ${name}` }) });
  await expect(row.getByText('IDs hidden')).toBeVisible();
  expect(errors).toEqual([]);
});

test('delete an earlier report, then undo', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${base}/reports`);
  const remove = page.getByRole('button', { name: 'Delete report-2026-09.html' });
  await expect(remove).toBeVisible();
  await expect(page.getByRole('button', { name: /^Download / })).toHaveCount(2);

  const download = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Download report-2026-09.html' }).click();
  expect((await download).suggestedFilename()).toBe('report-2026-09.html');

  await remove.click();
  const status = page.getByRole('status').filter({ hasText: 'Deleted report-2026-09.html.' });
  await expect(status).toBeVisible();
  await expect(remove).toHaveCount(0);
  await shot(page, 'report-deleted-1440');
  await status.getByRole('button', { name: 'Undo' }).click();
  await expect(page.getByText('Restored report-2026-09.html.')).toBeAttached();
  await expect(page.getByRole('button', { name: 'Delete report-2026-09.html' })).toBeVisible();
  await expect(page.getByRole('heading', { level: 2, name: 'Earlier reports' })).toBeFocused();

  const response = await api(page, 'GET', '/reports');
  expect(((await response.json()) as { reports: unknown[] }).reports).toHaveLength(2);
  expect(errors).toEqual([]);
});
