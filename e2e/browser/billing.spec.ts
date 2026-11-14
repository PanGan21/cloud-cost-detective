import { expect, test, type Page } from '@playwright/test';
import { spawn, type ChildProcess } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { startFakeCloud, type FakeCloud } from './fake-cloud.ts';
import { GOLDEN_LAST_MONTH, moveMonth, S3_BUCKET } from './fake-s3.ts';

interface ServerInfo {
  port: number;
  token: string;
}

// The server of this test comes from a build with the tag fakecloud. Only that build reads CCD_FAKE_CLOUD_URL
// (section 10.4, item 11).
const here = dirname(fileURLToPath(import.meta.url));
const ccdBin = resolve(process.env.CCD_FAKECLOUD_BIN ?? join(here, '..', '..', 'bin', 'ccd-fakecloud'));

let workspace: string;
let server: ChildProcess;
let info: ServerInfo;
let base: string;
let fake: FakeCloud;

// The month that the quick start holds: the current UTC month, or the month before it on the first day of a month,
// because Cost Explorer has no totals for today.
function quickStartMonth(): string {
  const now = new Date();
  return new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - (now.getUTCDate() === 1 ? 1 : 0), 1)).toISOString().slice(0, 7);
}

function monthsBetween(from: string, to: string): number {
  const [fromYear = 0, fromMonth = 0] = from.split('-').map(Number);
  const [toYear = 0, toMonth = 0] = to.split('-').map(Number);
  return (toYear - fromYear) * 12 + toMonth - fromMonth;
}

// The golden export has July to October 2026. The fake moves October to the month before the month of the quick start,
// so that the test does not depend on the date, the same as e2e/billing_test.go.
const MONTH_SHIFT = monthsBetween(GOLDEN_LAST_MONTH, quickStartMonth()) - 1;

// The moved month of a golden month, for example "2026-09", as its first day.
function exportMonth(golden: string): Date {
  return new Date(`${moveMonth(golden, MONTH_SHIFT)}-01T00:00:00Z`);
}

// "September 2026".
function monthName(month: Date): string {
  return month.toLocaleString('en-US', { month: 'long', year: 'numeric', timeZone: 'UTC' });
}

async function waitServerInfo(dir: string): Promise<ServerInfo> {
  const file = join(dir, 'server.json');
  for (let i = 0; i < 300; i++) {
    if (existsSync(file)) return JSON.parse(readFileSync(file, 'utf8')) as ServerInfo;
    if (server.exitCode !== null) throw new Error(`ccd start ended with code ${String(server.exitCode)}`);
    await new Promise((done) => setTimeout(done, 100));
  }
  throw new Error('ccd start wrote no server.json in 30 s');
}

// The environment of the server has no cloud credentials and no AWS files of the user.
function cleanEnv(home: string): NodeJS.ProcessEnv {
  const env = Object.fromEntries(Object.entries(process.env).filter(([name]) => !/^(AWS_|AZURE_|CLOUDSDK_|GOOGLE_APPLICATION_CREDENTIALS)/.test(name)));
  const awsConfig = join(home, 'aws-config');
  writeFileSync(awsConfig, '');
  return {
    ...env,
    HOME: home,
    CCD_SECRET_STORE: 'file',
    CCD_FAKE_CLOUD_URL: fake.address,
    AWS_CONFIG_FILE: awsConfig,
    AWS_SHARED_CREDENTIALS_FILE: awsConfig,
  };
}

// Each test continues with the data of the tests before it.
test.describe.configure({ mode: 'serial' });

test.skip(!existsSync(ccdBin), `Cannot find ${ccdBin}. Run "make web && go build -tags fakecloud -o bin/ccd-fakecloud ./cmd/ccd" first, or set CCD_FAKECLOUD_BIN.`);

test.beforeAll(async () => {
  fake = await startFakeCloud(MONTH_SHIFT);
  workspace = mkdtempSync(join(tmpdir(), 'ccd-billing-'));
  const home = join(workspace, 'home');
  mkdirSync(home);
  server = spawn(ccdBin, ['start', '--workspace', join(workspace, 'ws'), '--port', '0', '--no-browser'], { stdio: 'inherit', env: cleanEnv(home) });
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

test('add an AWS billing export with an access key, copy the policy, test it, fetch now, and see the cost', async ({ page, context }) => {
  test.setTimeout(240_000);
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  const errors = watchErrors(page);
  await page.goto(`${base}/?token=${info.token}`);
  await expect(page).toHaveURL(`${base}/`);
  await page.setViewportSize({ width: 1440, height: 900 });

  await page.goto(`${base}/settings#connections`);
  const section = page.getByRole('region', { name: 'Connections' });
  await section.getByRole('button', { name: 'Add connection' }).click();
  const panel = page.getByRole('dialog');
  await expect(panel.getByRole('radio', { name: /^AWS billing export/ })).toBeChecked();
  await panel.getByLabel('Name', { exact: true }).fill('AWS billing');
  await panel.getByLabel('Bucket', { exact: true }).fill(S3_BUCKET);
  await panel.getByLabel('Path prefix', { exact: true }).fill('billing');
  await panel.getByLabel('Export name', { exact: true }).fill('ccd-focus');
  await panel.getByLabel('Sign-in', { exact: true }).selectOption({ label: 'Access key' });
  await panel.getByLabel('Access key ID', { exact: true }).fill('AKIAFAKEFORTESTS');
  await panel.getByLabel('Secret access key', { exact: true }).fill('fake-secret-for-tests');
  // The export has four months before the month of the quick start, so the history reaches all of them.
  await panel.getByLabel('History', { exact: true }).fill('5');
  await panel.getByLabel('Fetch', { exact: true }).selectOption({ label: 'Only when you run it' });

  await panel.getByText('How to create the export').click();
  const copyPolicy = panel.getByRole('button', { name: 'Copy aws-read-policy.json' });
  await copyPolicy.click();
  await expect(panel.getByRole('button', { name: 'Copied' })).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain('s3:GetObject');
  await shot(page, 'billing-setup');

  await panel.getByRole('button', { name: 'Save and test connection' }).click();
  await expect(panel.getByText('Saved and tested. Fetch it from the Data screen.')).toBeVisible({ timeout: 60_000 });
  await panel.getByRole('button', { name: 'Close' }).click();

  await page.goto(`${base}/data`);
  await page.getByRole('button', { name: 'Fetch now from AWS billing' }).click();
  await expect(page.getByText(/^Fetched .+: [\d,]+ cost records$/)).toBeVisible({ timeout: 120_000 });
  await shot(page, 'billing-fetched');

  await page.getByRole('link', { name: 'AWS billing', exact: true }).click();
  await expect(page.getByText(/^AWS billing export at s3:\/\/my-billing\/billing\/ccd-focus\. Watches .+\. Only when you run it\.$/)).toBeVisible();
  const fetchRow = page.getByRole('region', { name: 'Fetches table' }).getByRole('row').nth(1);
  await expect(fetchRow.getByRole('link', { name: monthName(exportMonth('2026-10')) })).toBeVisible();
  const september = monthName(exportMonth('2026-09'));
  await fetchRow.getByRole('link', { name: september }).click();
  await expect(page.getByText(new RegExp(`^From the connection AWS billing, fetch of .+\\. ${september}, Generic FOCUS\\.$`))).toBeVisible();

  await page.goto(`${base}/`);
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(page.getByText(/USD/).first()).toBeVisible();
  await shot(page, 'billing-overview');
  expect(errors).toEqual([]);
});

test('add an AWS quick start, fetch it, and see the months with totals only', async ({ page }) => {
  const errors = watchErrors(page);
  await page.goto(`${base}/?token=${info.token}`);
  await page.setViewportSize({ width: 1440, height: 900 });

  await page.goto(`${base}/settings#connections`);
  await page.getByRole('region', { name: 'Connections' }).getByRole('button', { name: 'Add connection' }).click();
  const panel = page.getByRole('dialog');
  await panel.getByRole('radio', { name: /^AWS cost totals/ }).click();
  // The export of the first test has this account, so the test finds no other account.
  await panel.getByRole('textbox', { name: /account$/ }).fill('111122223333');
  await panel.getByLabel('Sign-in', { exact: true }).selectOption({ label: 'Access key' });
  await panel.getByLabel('Access key ID', { exact: true }).fill('AKIAFAKEFORTESTS');
  await panel.getByLabel('Secret access key', { exact: true }).fill('fake-secret-for-tests');
  await panel.getByLabel('Fetch', { exact: true }).selectOption({ label: 'Only when you run it' });
  await panel.getByRole('button', { name: 'Save and test connection' }).click();
  await expect(panel.getByText('Saved and tested. Fetch it from the Data screen.')).toBeVisible({ timeout: 60_000 });
  await panel.getByRole('button', { name: 'Close' }).click();

  await page.goto(`${base}/data`);
  await page.getByRole('button', { name: 'Fetch now from AWS cost totals' }).click();
  await expect(page.getByText(/^Fetched .+: [\d,]+ daily totals$/)).toBeVisible({ timeout: 120_000 });
  // The export has the months before the month of the quick start, so the quick start has only that month.
  await expect(page.getByText(/: totals only, from AWS cost totals/)).toBeVisible();
  await shot(page, 'quick-start-fetched');
  expect(errors).toEqual([]);
});

// A user file with five days of one month for the account of the export.
function billingFile(month: Date): { name: string; mimeType: string; buffer: Buffer } {
  const header = 'BillingAccountId,ProviderName,BillingPeriodStart,ChargePeriodStart,ChargePeriodEnd,ServiceName,BilledCost,EffectiveCost,BillingCurrency,ResourceId';
  const rows = [0, 1, 2, 3, 4].map((index) => {
    const from = new Date(month.getTime() + index * 86_400_000);
    const to = new Date(from.getTime() + 86_400_000);
    return `111122223333,AWS,${month.toISOString().slice(0, 10)},${from.toISOString()},${to.toISOString()},Amazon EC2,12.5,12.5,USD,i-0abc${String(index)}`;
  });
  return { name: 'billing-mine.csv', mimeType: 'text/csv', buffer: Buffer.from([header, ...rows].join('\n') + '\n') };
}

async function reviewFile(page: Page, month: Date) {
  await page.goto(`${base}/import`);
  await page.locator('input[type="file"]').setInputFiles(billingFile(month));
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByRole('heading', { name: 'Review problems' })).toBeVisible();
}

test('a user file over a month of the export asks which data counts, and keeps the export by default', async ({ page }) => {
  const errors = watchErrors(page);
  await page.goto(`${base}/?token=${info.token}`);
  await page.setViewportSize({ width: 1440, height: 900 });
  const month = exportMonth('2026-09');
  await reviewFile(page, month);
  await expect(page.getByText(`${monthName(month)} for account 111122223333 comes from the connection AWS billing.`)).toBeVisible();
  await expect(page.getByRole('radio', { name: /^Keep the data of the connection/ })).toBeChecked();
  await expect(page.getByRole('radio', { name: `Replace ${monthName(month)} with this file`, exact: false })).not.toBeChecked();
  await shot(page, 'file-over-export');
  expect(errors).toEqual([]);
});

test('a user file over a month of the quick start replaces its totals with no question', async ({ page }) => {
  const errors = watchErrors(page);
  await page.goto(`${base}/?token=${info.token}`);
  await page.setViewportSize({ width: 1440, height: 900 });
  const month = new Date(`${quickStartMonth()}-01T00:00:00Z`);
  await reviewFile(page, month);
  await expect(page.getByText(`${monthName(month)} replaces the totals of the quick start AWS cost totals.`)).toBeVisible();
  await expect(page.getByRole('radio')).toHaveCount(0);
  await shot(page, 'file-over-quick-start');
  expect(errors).toEqual([]);
});
