import { expect, test, type Page } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { startFakeAI, type FakeAI } from './fake-ai.ts';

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
let fake: FakeAI;

async function waitServerInfo(dir: string): Promise<ServerInfo> {
  const file = join(dir, 'server.json');
  for (let i = 0; i < 300; i++) {
    if (existsSync(file)) return JSON.parse(readFileSync(file, 'utf8')) as ServerInfo;
    if (server.exitCode !== null) throw new Error(`ccd start ended with code ${String(server.exitCode)}`);
    await new Promise((done) => setTimeout(done, 100));
  }
  throw new Error('ccd start wrote no server.json in 30 s');
}

// The tests share one workspace with the sample data. Each test continues from the state of the test before it.
test.describe.configure({ mode: 'serial' });
// The trace tries to run a script in the sandboxed preview frame of Reports, and Chrome logs a console error for it.
test.use({ trace: 'off' });

test.beforeAll(async () => {
  if (!existsSync(ccdBin)) throw new Error(`Cannot find ${ccdBin}. Run "make build" first, or set CCD_BIN.`);
  fake = await startFakeAI();
  workspace = mkdtempSync(join(tmpdir(), 'ccd-ai-'));
  // With the file store, the test does not use the keychain of the computer.
  server = spawn(ccdBin, ['start', '--workspace', workspace, '--port', '0', '--no-browser'], {
    stdio: 'inherit',
    env: { ...process.env, CCD_SECRET_STORE: 'file' },
  });
  info = await waitServerInfo(workspace);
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

async function waitJobs(page: Page) {
  for (let i = 0; i < 300; i++) {
    const response = await page.request.get(`${base}/api/v1/jobs?status=queued,running`, { headers: { Authorization: `Bearer ${info.token}` } });
    if (((await response.json()) as { jobs: unknown[] }).jobs.length === 0) return;
    await page.waitForTimeout(100);
  }
  throw new Error('The jobs did not end in 30 s');
}

// signIn gives the page the session cookie. Each test has a new browser context, so each test calls signIn.
async function signIn(page: Page) {
  await page.goto(`${base}/?token=${info.token}`);
  await expect(page).toHaveURL(`${base}/`);
}

function nav(page: Page, name: string | RegExp) {
  return page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name });
}

async function openAsk(page: Page) {
  await page.getByRole('button', { name: 'Ask', exact: true }).click();
  const panel = page.getByRole('dialog', { name: 'Ask' });
  await expect(panel).toBeVisible();
  return panel;
}

test('with AI off, the Ask panel says how to set it up, and the other screens work', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.getByRole('button', { name: 'Try with sample data' }).click();
  await expect(page.getByRole('heading', { level: 1, name: /^You spent .+ USD in / })).toBeVisible({ timeout: 60_000 });
  await waitJobs(page);

  const panel = await openAsk(page);
  await expect(panel).toContainText('AI is off');
  await expect(panel).toContainText('Everything else works without it.');
  await expect(panel.getByRole('link', { name: 'Configure AI in Settings' })).toBeVisible();
  await expect(panel.getByRole('textbox')).toHaveCount(0);
  await panel.getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);

  await nav(page, 'Explore').click();
  // The sample has allocated cost, which has its own table after the table of actual cost.
  await expect(page.getByRole('region', { name: 'USD' }).getByRole('table').first()).toBeVisible();
  await nav(page, /Findings/).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Findings' })).toBeVisible();
  await expect(page.getByRole('link', { name: /^New service: Vector DB / })).toBeVisible();
  await nav(page, 'Reports').click();
  await expect(page.getByRole('heading', { level: 1, name: 'Export a report' })).toBeVisible();
  await nav(page, 'Data').click();
  await expect(page.getByRole('heading', { level: 1, name: 'Data' })).toBeVisible();
  await nav(page, 'Settings').click();
  await expect(page.getByRole('heading', { level: 1, name: 'Settings' })).toBeVisible();
  await expect(page.getByRole('checkbox', { name: 'AI assistant Off' })).not.toBeChecked();

  expect(errors).toEqual([]);
});

test('Settings tests a local model and turns on the assistant', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.goto(`${base}/settings`);
  const section = page.locator('section#ai');
  await section.getByRole('textbox', { name: 'Address' }).fill(fake.endpoint);
  await section.getByRole('textbox', { name: 'Model' }).fill('fake-model');
  await section.getByRole('button', { name: 'Save and test model' }).click();
  await expect(section).toContainText('Passed. The tool gives the model the data for each question.');
  await expect(section).toContainText('Enable the AI assistant to use the Ask panel.');

  const toggle = section.getByRole('checkbox', { name: 'AI assistant Off' });
  await toggle.click();
  await expect(section.getByRole('checkbox', { name: 'AI assistant On' })).toBeChecked();
  await expect(section).toContainText('The Ask panel answers questions about your costs.');

  await page.reload();
  await expect(page.locator('section#ai').getByRole('checkbox', { name: 'AI assistant On' })).toBeChecked();
  expect(errors).toEqual([]);
});

test('a suggested question gets an answer, and its evidence opens records', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  const panel = await openAsk(page);
  await expect(panel).toContainText('On this computer: on');
  await expect(panel).toContainText('This model cannot get data itself.');
  await panel.getByRole('button', { name: 'Why did spending change last month?' }).click();

  const conversation = panel.getByRole('list', { name: 'Conversation' });
  await expect(conversation).toContainText('Why did spending change last month?');
  await expect(conversation.getByRole('heading', { name: 'From your data' })).toBeVisible();
  await expect(conversation).toContainText('The cost changed. The evidence shows where.');
  await expect(page.getByText('Answer ready.')).toBeAttached();
  await expect(panel.getByRole('textbox', { name: 'Ask a question about your costs' })).toBeFocused();

  await conversation.getByRole('button', { name: /^Open evidence E\d+: / }).first().click();
  await expect(page).toHaveURL(/[?&]records=/);
  const records = page.getByRole('dialog').filter({ hasNot: page.getByRole('heading', { name: 'Ask', exact: true }) });
  await expect(records.getByText(/^[\d,]+ cost records?$/)).toBeVisible();
  await expect(records.getByRole('table').getByRole('rowgroup').nth(1).getByRole('row').first()).toBeVisible();
  // The records drawer opens above the panel, and the panel stays open.
  await expect(panel).toBeVisible();
  await records.getByRole('button', { name: 'Close' }).click();
  await expect(page).not.toHaveURL(/[?&]records=/);
  await expect(panel).toBeVisible();

  expect(fake.requests.at(-1)).toContain('Why did spending change last month?');
  expect(errors).toEqual([]);
});

test('Delete AI log can be undone', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.goto(`${base}/settings`);
  const section = page.locator('section#ai');
  await expect(section).toContainText(/1 entry, /);
  await section.getByRole('button', { name: 'Delete AI log' }).click();
  await expect(page.getByText('Deleted the AI log and all conversations.')).toBeVisible();
  await expect(section).toContainText('No entries.');
  await page.getByRole('button', { name: 'Undo' }).click();
  await expect(page.getByText('Restored the AI log.')).toBeAttached();
  await expect(section).toContainText(/1 entry, /);

  await section.getByRole('link', { name: 'View AI log' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'AI log' })).toBeVisible();
  await expect(page.getByText('Why did spending change last month?').first()).toBeVisible();
  expect(errors).toEqual([]);
});
