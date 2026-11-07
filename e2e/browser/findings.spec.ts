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

interface FindingSummary {
  key: string;
  rule_id: string;
  title: string;
  status: string;
  detection_state: string;
}

const here = dirname(fileURLToPath(import.meta.url));
const ccdBin = resolve(process.env.CCD_BIN ?? join(here, '..', '..', 'bin', 'ccd'));

const SPIKE = /Data Transfer cost in prod-main spiked on Aug 26/;
const GROWTH = /Cost of logs-archive \(Object Storage\) in prod-main grew/;
// The open findings of the sample data. A milestone with new sample findings changes this line and the rule list below.
const SAMPLE_OPEN = 12;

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

// The tests share one workspace with the sample data, and each test leaves the findings as it found them.
test.describe.configure({ mode: 'serial' });

test.beforeAll(async () => {
  if (!existsSync(ccdBin)) throw new Error(`Cannot find ${ccdBin}. Run "make build" first, or set CCD_BIN.`);
  workspace = mkdtempSync(join(tmpdir(), 'ccd-findings-'));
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

async function api(page: Page, method: string, path: string, data?: object) {
  return page.request.fetch(`${base}/api/v1${path}`, { method, headers: { Authorization: `Bearer ${info.token}` }, data });
}

async function findings(page: Page, query = ''): Promise<FindingSummary[]> {
  const response = await api(page, 'GET', `/findings${query}`);
  expect(response.status()).toBe(200);
  return ((await response.json()) as { findings: FindingSummary[] }).findings;
}

async function waitJobs(page: Page) {
  for (let i = 0; i < 300; i++) {
    const response = await api(page, 'GET', '/jobs?status=queued,running');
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

async function shot(page: Page, name: string) {
  await page.screenshot({ path: test.info().outputPath(`${name}.png`), fullPage: true });
}

async function openFinding(page: Page, title: RegExp) {
  await page.goto(`${base}/findings`);
  await page.getByRole('link', { name: title }).click();
  await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible();
}

function dismissMenu(page: Page): { summary: Locator; details: Locator; panel: Locator } {
  const summary = page.locator('summary', { hasText: 'Dismiss…' });
  const details = page.locator('details', { has: summary });
  return { summary, details, panel: details.locator(':scope > div') };
}

// isTopElement says if the element is the one that gets a click at its center.
async function isTopElement(target: Locator): Promise<boolean> {
  return target.evaluate((element) => {
    const box = element.getBoundingClientRect();
    const hit = document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2);
    return hit !== null && (hit === element || element.contains(hit));
  });
}

test('the sample gives its findings', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.getByRole('button', { name: 'Try with sample data' }).click();
  await expect(page.getByRole('heading', { level: 1, name: /^You spent .+ USD in / })).toBeVisible({ timeout: 60_000 });
  await waitJobs(page);

  const open = await findings(page);
  expect(open.map((item) => item.rule_id).sort()).toEqual([
    'anomaly.new_cost',
    'anomaly.spike',
    'anomaly.sustained_growth',
    'anomaly.unit_rate_change',
    'optimize.gpu_utilization',
    'optimize.gpu_utilization',
    'optimize.idle_compute',
    'optimize.inference_unit_cost',
    'optimize.k8s_requests',
    'optimize.log_retention',
    'optimize.oversized',
    'optimize.unattached_storage',
  ]);
  const title = (rule: string) => open.find((item) => item.rule_id === rule)?.title ?? '';
  expect(title('anomaly.spike')).toMatch(SPIKE);
  expect(title('anomaly.new_cost')).toMatch(/^New service: Vector DB /);
  expect(title('anomaly.unit_rate_change')).toMatch(/vm-standard-4/);
  expect(title('anomaly.sustained_growth')).toMatch(GROWTH);

  await expect(page.getByRole('heading', { name: 'What to check next' })).toBeVisible();
  const findingsLink = page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: /Findings/ });
  await expect(findingsLink).toContainText(`(${String(SAMPLE_OPEN)})`);
  await expect(findingsLink).toHaveAccessibleName(new RegExp(`${String(SAMPLE_OPEN)} open findings`));
  expect(errors).toEqual([]);
});

test('list, detail, dismiss, undo, reopen, and suppressions in Settings', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${base}/findings`);
  const findingsLink = page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: /Findings/ });
  await expect(page.getByRole('heading', { level: 1, name: 'Findings' })).toBeVisible();
  const tabs = page.getByRole('navigation', { name: 'Finding lists' });
  await expect(tabs.getByRole('link', { name: new RegExp(`^Open\\s*${String(SAMPLE_OPEN)}$`) })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('link', { name: SPIKE })).toBeVisible();
  await shot(page, 'findings-1440');

  // Switch a tab: focus stays on the tab.
  const ackTab = tabs.getByRole('link', { name: /^Acknowledged/ });
  await ackTab.focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/status=acknowledged|tab=acknowledged/);
  await expect(page.getByText('No acknowledged findings. Findings that you acknowledge appear here.')).toBeVisible();
  await expect(ackTab).toBeFocused();
  await tabs.getByRole('link', { name: /^Open/ }).click();

  // A filter: focus stays on the select.
  const confidence = page.getByLabel('Confidence');
  await confidence.focus();
  await confidence.selectOption('high');
  await expect(page).toHaveURL(/confidence=high/);
  await expect(confidence).toBeFocused();
  await confidence.selectOption('');
  await expect(page).not.toHaveURL(/confidence=/);

  // The spike: the dashed line of the usual cost, and the records of the evidence.
  await page.getByRole('link', { name: SPIKE }).click();
  await expect(page.getByRole('heading', { level: 1, name: SPIKE })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'What we saw' })).toBeVisible();
  await expect(page.locator('figure line[class*="baseline"]')).toHaveCount(1);
  await expect(page.locator('figure').getByText(/^Usual cost 10\.85\sUSD$/)).toBeVisible();
  const dash = await page.locator('figure line[class*="baseline"]').evaluate((line) => getComputedStyle(line).strokeDasharray);
  expect(dash).not.toBe('none');
  await expect(page.getByText(/The dashed line shows the usual cost, 10\.85\sUSD\./)).toBeAttached();
  await shot(page, 'spike-1440');
  const detailUrl = page.url();

  const evidence = (label: string) => page.getByRole('listitem').filter({ hasText: label });
  await evidence('Rise above normal ups and downs').getByRole('link', { name: 'See records', exact: true }).click();
  const drawer = page.getByRole('dialog');
  await expect(drawer).toBeVisible();
  await expect(drawer).toContainText('Records used for this value');
  await expect(drawer.getByText(/^[\d,]+ cost records?$/)).toBeVisible();
  await shot(page, 'drawer-not-money');
  await drawer.getByRole('button', { name: 'Close' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  // E1 compares the baseline with the event, so its records have both periods. The usual cost is no total of records.
  await evidence('Cost on Aug 26').getByRole('link', { name: 'See records', exact: true }).click();
  await expect(page.getByRole('dialog')).toContainText('Records used for this value');
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click();

  // The dismiss menu closes with Escape and with a press outside.
  const dismiss = dismissMenu(page);
  await dismiss.summary.click();
  await expect(page.getByText('Why dismiss this finding?')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dismiss.details).not.toHaveAttribute('open', '');
  await expect(dismiss.summary).toBeFocused();
  await dismiss.summary.click();
  await page.getByRole('heading', { name: 'What we saw' }).click();
  await expect(dismiss.details).not.toHaveAttribute('open', '');

  // "Dismiss finding" is on top of the chart for every reason, so a click reaches it.
  await dismiss.summary.click();
  const submit = page.getByRole('button', { name: 'Dismiss finding' });
  for (const reason of ['Expected cost', 'Not relevant', 'Wrong finding', 'Other…']) {
    await page.getByRole('radio', { name: reason }).check();
    expect(await isTopElement(submit), `"Dismiss finding" with ${reason}`).toBe(true);
  }
  // The button has aria-disabled, so Playwright counts it as not enabled.
  await submit.click({ force: true });
  await expect(page.getByText('Write a reason to dismiss with Other.')).toBeVisible();

  await page.getByRole('radio', { name: 'Expected cost' }).check();
  await expect(page.getByRole('radio', { name: '90 days' })).toBeChecked();
  await expect(
    page.getByText('Future findings from this rule for this scope stay hidden for 90 days. You can still see them in the Dismissed list.'),
  ).toBeVisible();
  await shot(page, 'dismiss-1440');
  await submit.click();
  const status = page.getByRole('status').filter({ hasText: 'Dismissed.' });
  await expect(status).toBeVisible();
  await expect(page.getByText(/^Dismissed on .+\.$/)).toBeVisible();
  await expect(page.getByText('Reason: expected cost.')).toBeVisible();
  await expect(page.getByText(/^The suppression hides future findings for this scope until .+\.$/).first()).toBeVisible();
  await expect(findingsLink).toContainText(`(${String(SAMPLE_OPEN - 1)})`);
  await status.getByRole('button', { name: 'Undo' }).click();
  await expect(page.getByRole('button', { name: 'Acknowledge' })).toBeVisible();
  await expect(findingsLink).toContainText(`(${String(SAMPLE_OPEN)})`);

  // Reopen a dismissed finding from the margin.
  await dismiss.summary.click();
  await page.getByRole('radio', { name: 'Expected cost' }).check();
  await submit.click();
  const reopen = page.getByRole('complementary', { name: 'Review' }).getByRole('button', { name: 'Reopen' });
  await expect(reopen).toBeVisible();
  await shot(page, 'dismissed-detail-1440');
  await reopen.click();
  await expect(page.getByText('Reopened.')).toBeAttached();
  await expect(page.getByRole('button', { name: 'Acknowledge' })).toBeVisible();
  await expect(findingsLink).toContainText(`(${String(SAMPLE_OPEN)})`);
  expect((await findings(page)).find((item) => item.rule_id === 'anomaly.spike')?.status).toBe('open');

  // Dismiss again: the Dismissed list shows the reason, and Settings shows the suppression.
  await dismiss.summary.click();
  await page.getByRole('radio', { name: 'Expected cost' }).check();
  await submit.click();
  await expect(reopen).toBeVisible();
  await page.goto(`${base}/findings?status=dismissed`);
  const dismissedTab = tabs.getByRole('link', { name: /^Dismissed/ });
  await dismissedTab.click();
  await expect(dismissedTab).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('link', { name: SPIKE })).toBeVisible();
  await expect(page.getByText(/^Dismissed: expected cost\./)).toBeVisible();
  await expect(page.getByRole('columnheader', { name: 'Rank' })).toHaveCount(0);
  await shot(page, 'dismissed-list-1440');

  await page.goto(`${base}/settings`);
  const suppressions = page.getByRole('region', { name: 'Suppressions' });
  await expect(suppressions.getByText(/Data Transfer/).first()).toBeVisible();
  await shot(page, 'settings-1440');

  // Undo from History ends the suppression too.
  await page.goto(detailUrl);
  await page.getByRole('region', { name: 'History' }).getByRole('button', { name: 'Undo' }).click();
  await expect(page.getByRole('button', { name: 'Acknowledge' })).toBeVisible();
  await expect(findingsLink).toContainText(`(${String(SAMPLE_OPEN)})`);
  await page.goto(`${base}/settings`);
  await expect(page.getByText('No active suppressions. A dismissal with the reason "Expected cost" makes one.')).toBeVisible();

  expect(errors).toEqual([]);
});

test('"How we rank these" opens over the list and closes', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  for (const width of [390, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(`${base}/findings`);
    const tabs = page.getByRole('navigation', { name: 'Finding lists' });
    await expect(tabs).toBeVisible();
    const summary = page.locator('summary', { hasText: 'How we rank these' });
    const details = page.locator('details', { has: summary });
    const before = await tabs.boundingBox();

    await summary.click();
    await expect(page.getByText('Costs that continue, and events that ended in the last 30 days, come first. Events that ended more than 30 days ago come after them. In each group, the tool sorts by the impact, reduced for lower confidence and higher change risk.')).toBeVisible();
    expect(await tabs.boundingBox(), `tabs at ${String(width)} px`).toEqual(before);
    await shot(page, `rank-open-${String(width)}`);
    await page.keyboard.press('Escape');
    await expect(details).not.toHaveAttribute('open', '');
    await expect(summary).toBeFocused();

    await summary.click();
    await expect(details).toHaveAttribute('open', '');
    await page.getByRole('heading', { level: 1, name: 'Findings' }).click();
    await expect(details).not.toHaveAttribute('open', '');
  }
  expect(errors).toEqual([]);
});

test('the dismiss panel keeps its width on a narrow screen', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await openFinding(page, SPIKE);
  const dismiss = dismissMenu(page);
  await dismiss.summary.click();
  const widths: number[] = [];
  for (const reason of ['Expected cost', 'Not relevant', 'Wrong finding', 'Other…']) {
    await page.getByRole('radio', { name: reason }).check();
    const box = await dismiss.panel.boundingBox();
    expect(box).not.toBeNull();
    if (box === null) continue;
    widths.push(box.width);
    expect(box.x, `left edge with ${reason}`).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width, `right edge with ${reason}`).toBeLessThanOrEqual(390);
    expect(await page.evaluate(() => document.documentElement.scrollWidth), `page width with ${reason}`).toBeLessThanOrEqual(390);
    expect(await isTopElement(page.getByRole('button', { name: 'Dismiss finding' })), `"Dismiss finding" with ${reason}`).toBe(true);
  }
  expect(new Set(widths).size, `panel widths ${widths.join(', ')}`).toBe(1);
  await shot(page, 'dismiss-390');
  await page.keyboard.press('Escape');
  expect(errors).toEqual([]);
});

test('the growth chart shows the weeks of the evidence', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await openFinding(page, GROWTH);
  const figure = page.getByRole('figure', { name: /Weekly cost/ });
  await expect(figure).toBeVisible();
  const buckets = await figure.locator('[aria-label]').evaluateAll((items) => items.map((item) => item.getAttribute('aria-label') ?? ''));
  expect(buckets.some((label) => /23\.05\sUSD$/.test(label)), buckets.join(' | ')).toBe(true);
  expect(buckets.some((label) => /42\.37\sUSD$/.test(label)), buckets.join(' | ')).toBe(true);
  expect(buckets.some((label) => /^Jun 19.*: 23\.05\sUSD$/.test(label)), buckets.join(' | ')).toBe(true);
  expect(buckets.some((label) => /^Oct 2.*: 42\.37\sUSD$/.test(label)), buckets.join(' | ')).toBe(true);
  await expect(figure.getByText(/The mark E3 shows the period of the finding, Aug 2\d to Oct 8, 2026\./)).toBeAttached();
  await shot(page, 'growth-1440');

  await page.getByRole('listitem').filter({ hasText: 'Growth each week' }).getByRole('link', { name: 'See records', exact: true }).click();
  await expect(page.getByRole('dialog')).toContainText('Records used for this value');
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click();
  expect(errors).toEqual([]);
});

test('a unit price reads "USD per hour"', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await openFinding(page, /vm-standard-4/);
  await expect(page.getByText(/0\.2300\sUSD per hour/).first()).toBeVisible();
  await expect(page.getByText(/USD per Hours/)).toHaveCount(0);
  await shot(page, 'unit-rate-1440');
  expect(errors).toEqual([]);
});

test('the Kubernetes requests finding of the sample shows its estimate', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await openFinding(page, /^Workload checkout may request too much CPU and memory/);
  // The range is a bar from the low to the high value, so its numbers are in separate elements.
  const estimate = page.locator('div', { has: page.getByText('Potential savings', { exact: true }) }).last();
  await expect(estimate.getByText(/^48\.22$/)).toBeVisible();
  await expect(estimate.getByText(/^109\.58\sUSD a month$/)).toBeVisible();
  await expect(estimate.getByText(/^Expected: 96\.43\sUSD a month$/)).toBeVisible();
  await shot(page, 'k8s-requests-1440');
  expect(errors).toEqual([]);
});

test('/settings#rules shows the Rules heading below the top bar', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  for (const width of [390, 1440]) {
    await page.setViewportSize({ width, height: 800 });
    await page.goto(`${base}/settings#rules`);
    const heading = page.getByRole('heading', { level: 2, name: 'Rules' });
    await expect(heading).toBeVisible();
    await expect.poll(async () => isTopElement(heading), { message: `Rules heading at ${String(width)} px` }).toBe(true);
    const bar = await page.locator('header').first().boundingBox();
    const box = await heading.boundingBox();
    expect(bar).not.toBeNull();
    expect(box).not.toBeNull();
    if (bar === null || box === null) continue;
    expect(box.y).toBeGreaterThanOrEqual(bar.y + bar.height);
    expect(box.y).toBeLessThan(800 / 2);
    await page.screenshot({ path: test.info().outputPath(`settings-rules-${String(width)}.png`) });
  }
  expect(errors).toEqual([]);
});

test('a turned-off rule keeps its finding open', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${base}/settings#rules`);
  const toggle = page.getByRole('checkbox', { name: /^Sustained growth (On|Off)$/ });
  // The switch changes after the save, so a click and a check of its state take the place of uncheck().
  await toggle.click();
  await expect(toggle).not.toBeChecked();
  await expect(page.getByText('Saved the rule Sustained growth.')).toBeAttached();
  await waitJobs(page);

  const growth = (await findings(page)).find((item) => item.rule_id === 'anomaly.sustained_growth');
  expect(growth?.status).toBe('open');
  expect(growth?.detection_state).not.toBe('no_longer_detected');
  await page.goto(`${base}/findings`);
  await expect(page.getByRole('link', { name: GROWTH })).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Finding lists' }).getByRole('link', { name: /^Ended\s*0$/ })).toBeVisible();
  await page.locator('summary', { hasText: /did not run/ }).click();
  await expect(page.getByText(/^Sustained growth: off in Settings\./i)).toBeVisible();
  await expect(page.getByRole('link', { name: 'Open rule settings' })).toBeVisible();
  await shot(page, 'turned-off-1440');

  await page.goto(`${base}/settings#rules`);
  await page.getByRole('checkbox', { name: /^Sustained growth (On|Off)$/ }).click();
  await expect(page.getByRole('checkbox', { name: /^Sustained growth (On|Off)$/ })).toBeChecked();
  await expect(page.getByText('Saved the rule Sustained growth.')).toBeAttached();
  await waitJobs(page);
  expect((await findings(page)).length).toBe(SAMPLE_OPEN);
  expect(errors).toEqual([]);
});

test('delete a suppression, then undo', async ({ page }) => {
  const errors = watchErrors(page);
  await signIn(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  const spike = (await findings(page)).find((item) => item.rule_id === 'anomaly.spike');
  expect(spike).toBeDefined();
  const dismissed = await api(page, 'POST', `/findings/${spike?.key ?? ''}/review`, { action: 'dismiss', reason: 'expected', suppress: '30_days' });
  expect(dismissed.status()).toBe(201);

  // Lower limits find more spikes in the same scope, so the suppression hides them.
  await page.goto(`${base}/settings#rules`);
  const spikes = page.getByRole('listitem').filter({ has: page.getByRole('heading', { level: 3, name: 'Spikes', exact: true }) });
  for (const [label, value] of [
    ['Minimum rise', '1'],
    ['Minimum increase', '1'],
    ['Minimum share of monthly spend', '0'],
    ['Minimum amount', '0'],
  ]) {
    await spikes.getByLabel(label, { exact: true }).fill(value);
  }
  await spikes.getByRole('button', { name: 'Save limits' }).click();
  await expect(page.getByText('Saved the rule Spikes.')).toBeAttached();
  await waitJobs(page);

  await page.goto(`${base}/findings?status=dismissed`);
  const tabs = page.getByRole('navigation', { name: 'Finding lists' });
  await tabs.getByRole('link', { name: /^Dismissed/ }).click();
  const hidden = page.getByText(/^Hidden until .+ by the suppression from /);
  await expect(hidden.first()).toBeVisible();
  const hiddenCount = await hidden.count();
  expect(hiddenCount).toBeGreaterThan(1);
  await shot(page, 'hidden-1440');

  await page.getByRole('button', { name: 'Delete suppression' }).first().click();
  const status = page.getByRole('status').filter({ hasText: 'Deleted the suppression.' });
  await expect(status).toContainText(`Deleted the suppression. ${String(hiddenCount)} findings are open again.`);
  await expect(page.getByText(/^Hidden until .+ by the suppression from /)).toHaveCount(0);
  await shot(page, 'suppression-deleted-1440');
  await status.getByRole('button', { name: 'Undo' }).click();
  await expect(page.getByText(`Restored the suppression. It hides ${String(hiddenCount)} findings again.`)).toBeAttached();
  await expect(page.getByText(/^Hidden until .+ by the suppression from /)).toHaveCount(hiddenCount);

  // Settings offers the same undo.
  await page.goto(`${base}/settings`);
  const suppressions = page.getByRole('region', { name: 'Suppressions' });
  await suppressions.getByRole('button', { name: /^Delete the suppression for / }).click();
  const settingsStatus = page.getByRole('status').filter({ hasText: 'Deleted the suppression.' });
  await expect(settingsStatus).toContainText(`${String(hiddenCount)} findings are open again.`);
  await settingsStatus.getByRole('button', { name: 'Undo' }).click();
  await expect(suppressions.getByRole('button', { name: /^Delete the suppression for / })).toHaveCount(1);
  await shot(page, 'suppression-restored-settings');

  // Leave the sample as it was.
  expect((await api(page, 'PUT', '/rules/anomaly.spike/params', { enabled: true, params: {} })).status()).toBe(200);
  await waitJobs(page);
  expect(errors).toEqual([]);
});
