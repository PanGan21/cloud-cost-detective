// Makes the README images: the screenshots, the demo GIF, and the social preview.
// Usage: node capture.mjs PATH_TO_CCD
import { spawn, execFile, execFileSync } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, realpathSync, rmSync } from 'node:fs';
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import sharp from 'sharp';

const here = dirname(fileURLToPath(import.meta.url));
const repo = resolve(here, '..', '..');
// The browser tests already install Playwright, so this script uses their copy.
const { chromium } = createRequire(join(repo, 'e2e', 'browser', 'package.json'))('playwright');

const assets = join(repo, 'docs', 'assets');
const screens = join(assets, 'screens');
const viewport = { width: 1440, height: 900 };
const gifViewport = { width: 1280, height: 800 };
const themes = ['light', 'dark'];

const ccd = resolve(process.argv[2] ?? '');
if (process.argv[2] === undefined || !existsSync(ccd)) {
  console.error('Give the path of a ccd build, for example: node capture.mjs ../../bin/ccd');
  process.exit(1);
}

const tmp = mkdtempSync(join(tmpdir(), 'ccd-screenshots-'));
const home = join(tmp, 'home');
mkdirSync(home);
// The server and the commands use a new home folder, the file secret store, and no cloud credentials.
const env = Object.fromEntries(
  Object.entries(process.env).filter(([key]) => !/^(AWS|AZURE|GOOGLE|CLOUDSDK)_/.test(key)),
);
Object.assign(env, { HOME: home, CCD_SECRET_STORE: 'file' });

// run is async, so the fake AI server in this process can answer while a command waits for it.
async function run(...args) {
  const { stdout } = await promisify(execFile)(ccd, args, { env, encoding: 'utf8' });
  return stdout;
}

// buildPlugins copies the example plugins into the temporary folder and builds their code there.
function buildPlugins() {
  const source = join(repo, 'examples', 'plugins');
  const target = join(tmp, 'plugins');
  for (const name of readdirSync(source)) cpSync(join(source, name), join(target, name), { recursive: true });
  const go = (args, extra = {}) => execFileSync('go', args, { cwd: repo, env: { ...process.env, ...extra }, stdio: 'inherit' });
  go(['build', '-buildmode=c-shared', '-o', join(target, 'weekend_cost', 'rule.wasm'), './examples/plugins/weekend_cost'], {
    GOOS: 'wasip1',
    GOARCH: 'wasm',
  });
  go(['build', '-o', join(target, 'static_inventory', 'static_inventory'), './examples/plugins/static_inventory']);
  return readdirSync(target).map((name) => {
    const path = join(target, name);
    const type = /^type: (\S+)$/m.exec(readFileSync(join(path, 'plugin.yaml'), 'utf8'))[1];
    return { name, path, type };
  });
}

// evidenceRows finds each object with an evidence ID, for example {"id": "E7", "key": "Vector DB", ...}.
function evidenceRows(value, rows = []) {
  if (Array.isArray(value)) value.forEach((item) => evidenceRows(item, rows));
  else if (value !== null && typeof value === 'object') {
    if (typeof value.id === 'string' && /^E\d+$/.test(value.id)) rows.push(value);
    Object.values(value).forEach((item) => evidenceRows(item, rows));
  }
  return rows;
}

// fakeAnswer answers like a small local model in guided mode. It uses only values of the evidence, so the
// answer validation of the tool accepts each number.
function fakeAnswer(request) {
  if (request.tools?.length > 0) return 'I cannot call tools.';
  const message = JSON.parse(request.messages.filter((m) => m.role === 'user').at(-1).content);
  const evidence = message.evidence ?? {};
  if (evidence.E1?.value === '12.50 USD') {
    return JSON.stringify({ facts: [{ text: 'The test value is 12.50 USD.', evidence: ['E1'] }], possible_causes: [], unknowns: [], next_steps: [] });
  }
  const size = (row) => Math.abs(Number.parseFloat(String(row.change).replace(/,/g, '')) || 0);
  const rows = [...new Map(evidenceRows(evidence).map((row) => [row.id, row])).values()]
    .filter((row) => row.key !== undefined && row.change !== undefined && row.currency === 'USD' && row.cost_kind === 'actual')
    .sort((x, y) => size(y) - size(x))
    .slice(0, 3);
  if (rows.length === 0) {
    return JSON.stringify({ facts: [], possible_causes: [], unknowns: ['The evidence has no cost changes for this question.'], next_steps: [] });
  }
  const [top] = rows;
  return JSON.stringify({
    facts: rows.map((row) => ({ text: `${row.key} went from ${row.a} to ${row.b}.`, evidence: [row.id] })),
    possible_causes: [
      {
        text: `${top.key} can come from a new project or from a test that nobody stopped.`,
        evidence: [top.id],
        test: `The tags of the ${top.key} costs show the team or the project.`,
      },
    ],
    unknowns: ['The bill does not show who started the new resources.'],
    next_steps: [`Open the finding about ${top.key} and find its owner.`],
  });
}

// startFakeAI starts a local server that is compatible with the OpenAI chat-completions format.
async function startFakeAI() {
  const server = createServer((request, response) => {
    let body = '';
    request.on('data', (chunk) => (body += chunk));
    request.on('end', () => {
      if (request.method !== 'POST' || request.url !== '/v1/chat/completions') {
        response.writeHead(404).end();
        return;
      }
      const content = fakeAnswer(JSON.parse(body));
      const choice = { index: 0, finish_reason: 'stop', message: { role: 'assistant', content } };
      response.writeHead(200, { 'Content-Type': 'application/json' });
      response.end(JSON.stringify({ id: 'fake', object: 'chat.completion', model: 'local-model', choices: [choice] }));
    });
  });
  await new Promise((done) => server.listen(0, '127.0.0.1', done));
  return { endpoint: `http://127.0.0.1:${server.address().port}/v1`, close: () => server.close() };
}

async function startServer() {
  const server = spawn(ccd, ['start', '--no-browser', '--port', '0'], { env, stdio: 'inherit' });
  const file = join(home, '.cloud-cost-detective', 'default', 'server.json');
  for (let i = 0; i < 300; i++) {
    if (existsSync(file)) {
      const info = JSON.parse(readFileSync(file, 'utf8'));
      return { process: server, base: `http://127.0.0.1:${info.port}`, token: info.token };
    }
    if (server.exitCode !== null) throw new Error(`ccd start stopped with code ${server.exitCode}. Read its output above.`);
    await new Promise((done) => setTimeout(done, 100));
  }
  throw new Error('ccd start wrote no server.json in 30 seconds.');
}

async function stopServer(server) {
  if (server.exitCode !== null) return;
  const stopped = new Promise((done) => server.once('exit', done));
  server.kill('SIGINT');
  await stopped;
}

async function waitJobs(page, app) {
  for (let i = 0; i < 600; i++) {
    const response = await page.request.get(`${app.base}/api/v1/jobs?status=queued,running`, {
      headers: { Authorization: `Bearer ${app.token}` },
    });
    if ((await response.json()).jobs.length === 0) return;
    await page.waitForTimeout(100);
  }
  throw new Error('The jobs did not end in 60 seconds.');
}

// settle waits until the screen has its data, its fonts, and no moving parts.
async function settle(page, app) {
  await page.waitForLoadState('networkidle');
  await waitJobs(page, app);
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(400);
}

async function open(page, app, path) {
  await page.goto(app.base + path);
  await settle(page, app);
}

const SPIKE = /^Data Transfer cost in prod-main spiked on Aug 26/;
const NEW_SERVICE = /^New service: Vector DB in prod-main/;

// cleanup steps run after a screenshot, so the next theme starts from the same state.
const cleanup = {
  connections: async (page, app) => {
    await page.getByRole('button', { name: 'Close' }).click();
    await settle(page, app);
  },
  import: async (page, app) => {
    await page.getByRole('button', { name: 'Cancel import' }).click();
    await page.getByRole('heading', { name: 'Choose file' }).first().waitFor();
    await settle(page, app);
  },
};

// The screens of the feature tour. Each step leaves the page in the state of its screenshot.
const tour = {
  overview: (page, app) => open(page, app, '/'),
  explore: (page, app) => open(page, app, '/explore'),
  findings: (page, app) => open(page, app, '/findings'),
  finding: async (page, app) => {
    await open(page, app, '/findings');
    await page.getByRole('link', { name: SPIKE }).click();
    await page.getByRole('heading', { level: 1, name: SPIKE }).waitFor();
    await settle(page, app);
  },
  reports: async (page, app) => {
    await open(page, app, '/reports');
    // The preview is a sandboxed frame.
    await page.frameLocator('iframe').getByRole('heading', { name: 'What to check next' }).waitFor();
  },
  import: async (page, app) => {
    await open(page, app, '/import');
    await page.locator('input[type="file"]').setInputFiles(join(repo, 'examples', 'plugins', 'acme_billing', 'testdata', 'acme.csv'));
    await page.getByRole('heading', { name: 'Match columns' }).first().waitFor();
    await page.evaluate(() => document.activeElement?.blur());
    await settle(page, app);
  },
  connections: async (page, app) => {
    await open(page, app, '/settings#connections');
    await page.locator('section#connections').getByRole('button', { name: 'Add connection' }).click();
    await settle(page, app);
  },
  plugins: async (page, app) => {
    await open(page, app, '/settings#plugins');
    await page.locator('section#plugins').scrollIntoViewIfNeeded();
    await page.locator('section#plugins').evaluate((section) => section.scrollIntoView({ block: 'start' }));
    await settle(page, app);
  },
  ask: async (page, app) => {
    await open(page, app, '/');
    await page.getByRole('button', { name: 'Ask', exact: true }).click();
    const panel = page.getByRole('dialog', { name: 'Ask' });
    // The conversation of the earlier theme is still open.
    const fresh = panel.getByRole('button', { name: 'New conversation' });
    await settle(page, app);
    if ((await fresh.isVisible()) && (await fresh.getAttribute('aria-disabled')) !== 'true') await fresh.click();
    await panel.getByRole('button', { name: 'Why did spending change last month?' }).click();
    await panel.getByText('Possible causes').waitFor();
    await settle(page, app);
  },
};

async function signedInPage(browser, app, options) {
  const context = await browser.newContext({ reducedMotion: 'reduce', ...options });
  const page = await context.newPage();
  await page.goto(`${app.base}/?token=${app.token}`);
  await settle(page, app);
  return page;
}

async function captureTour(browser, app) {
  for (const theme of themes) {
    const page = await signedInPage(browser, app, { viewport, deviceScaleFactor: 2, colorScheme: theme });
    for (const [name, step] of Object.entries(tour)) {
      await step(page, app);
      await showDemoHome(page);
      const file = join(screens, `${name}-${theme}.png`);
      await savePng(await page.screenshot(), file);
      console.log(`Wrote ${file}`);
      await cleanup[name]?.(page, app);
    }
    await page.context().close();
  }
}

// showDemoHome shows the folders of the temporary home folder as the folders of a user "demo".
async function showDemoHome(page) {
  const homes = [...new Set([home, realpathSync(home)])];
  await page.evaluate(
    ({ homes, demo }) => {
      const swap = (text) => homes.reduce((result, path) => result.split(path).join(demo), text);
      const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) node.nodeValue = swap(node.nodeValue);
      for (const field of document.querySelectorAll('input, textarea')) field.placeholder = swap(field.placeholder);
    },
    { homes, demo: '/Users/demo' },
  );
}

async function savePng(buffer, file) {
  await sharp(buffer).png({ palette: true, quality: 90, effort: 10, compressionLevel: 9 }).toFile(file);
}

// The demo GIF is a sequence of still frames with a drawn pointer, because a video needs an encoder that Playwright does not have.
async function captureDemo(browser, app) {
  const page = await signedInPage(browser, app, { viewport: gifViewport, colorScheme: 'light' });
  const frames = [];
  const pointer = { x: 640, y: 420 };
  const frame = async (delay) => frames.push({ image: await page.screenshot(), delay });
  const showPointer = () =>
    page.evaluate(({ x, y }) => {
      let arrow = document.getElementById('demo-pointer');
      if (arrow === null) {
        arrow = document.createElement('div');
        arrow.id = 'demo-pointer';
        arrow.innerHTML =
          '<svg width="28" height="28" viewBox="0 0 28 28"><path d="M4 2 L4 22 L9.5 17 L13 25 L16.5 23.5 L13 15.8 L20.5 15.5 Z" fill="#1c2433" stroke="#fff" stroke-width="1.6" stroke-linejoin="round"/></svg>';
        arrow.style.cssText = 'position:fixed;z-index:2147483647;pointer-events:none;left:0;top:0';
        document.body.append(arrow);
      }
      arrow.style.transform = `translate(${x - 4}px, ${y - 2}px)`;
    }, pointer);
  // moveTo draws the pointer on its way to the element, and then hovers the element.
  const moveTo = async (locator) => {
    const box = await locator.boundingBox();
    const target = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
    const start = { ...pointer };
    for (const step of [0.35, 0.7, 1]) {
      pointer.x = start.x + (target.x - start.x) * step;
      pointer.y = start.y + (target.y - start.y) * step;
      await page.mouse.move(pointer.x, pointer.y);
      await showPointer();
      await frame(step === 1 ? 600 : 90);
    }
  };

  await showPointer();
  await frame(2600);
  const badge = page.getByRole('link', { name: /^Open the finding: New service: Vector DB/ });
  await moveTo(badge);
  await badge.click();
  await page.getByRole('heading', { level: 1, name: NEW_SERVICE }).waitFor();
  await settle(page, app);
  await showPointer();
  await frame(2200);

  const evidence = page.getByRole('heading', { name: 'Evidence', exact: true });
  const target = (await evidence.boundingBox()).y - 120;
  for (const step of [0.3, 0.65, 1]) {
    await page.evaluate((y) => window.scrollTo(0, y), target * step);
    await showPointer();
    await frame(step === 1 ? 1400 : 90);
  }
  const records = page.getByRole('listitem').filter({ hasText: 'Cost since Sep 15' }).getByRole('link', { name: 'See records', exact: true });
  await moveTo(records);
  await records.click();
  const table = page.getByRole('dialog').getByRole('table').first();
  await table.waitFor();
  await settle(page, app);
  await showPointer();
  await frame(600);
  await moveTo(table.getByRole('row').nth(1));
  await frame(3600);
  await page.context().close();

  const file = join(assets, 'demo.gif');
  await sharp(frames.map((f) => f.image), { join: { animated: true } })
    .gif({ delay: frames.map((f) => f.delay), loop: 0, effort: 10, colours: 128 })
    .toFile(file);
  console.log(`Wrote ${file} with ${frames.length} frames`);
}

// The social preview uses the fonts of the app, so the page of the app renders it.
async function captureSocialPreview(browser, app) {
  const page = await signedInPage(browser, app, { viewport: { width: 1280, height: 640 }, colorScheme: 'light' });
  const logo = readFileSync(join(assets, 'logo.svg'), 'utf8');
  const shot = (await sharp(join(screens, 'overview-light.png')).extract({ left: 0, top: 760, width: 2440, height: 960 }).resize(800).png().toBuffer()).toString('base64');
  await page.evaluate(
    ({ logo, shot }) => {
      document.body.innerHTML = `
        <div style="position:fixed;inset:0;background:var(--paper);overflow:hidden;font-family:var(--font-next);color:var(--ink)">
          <div style="position:absolute;left:72px;top:88px;width:470px">
            <div style="width:470px">${logo}</div>
            <p style="margin:48px 0 0;font-size:34px;line-height:44px;font-weight:500">See where your cloud money goes, and why.</p>
            <p style="margin:24px 0 0;font-size:22px;line-height:32px;color:var(--graphite)">Local and read-only. Every number links to the billing rows that make it.</p>
            <p style="margin:40px 0 0;font-size:18px;line-height:28px;font-family:var(--font-mono);white-space:nowrap">github.com/PanGan21/cloud-cost-detective</p>
          </div>
          <img src="data:image/png;base64,${shot}" style="position:absolute;left:600px;top:156px;width:800px;border:1px solid var(--rule);box-shadow:var(--shadow)">
        </div>`;
      document.querySelector('svg').setAttribute('width', '100%');
      document.querySelector('svg').removeAttribute('height');
    },
    { logo, shot },
  );
  await page.evaluate(() => document.fonts.ready);
  const file = join(assets, 'social-preview.png');
  await savePng(await page.screenshot(), file);
  console.log(`Wrote ${file}`);
  await page.context().close();
}

async function main() {
  mkdirSync(screens, { recursive: true });
  const plugins = buildPlugins();
  const ai = await startFakeAI();
  const app = await startServer();
  let browser;
  try {
    await run('sample');
    for (const plugin of plugins) {
      await run('plugins', 'install', plugin.path);
      // A mapping profile is always on. The other plugin types need an enable step.
      if (plugin.type !== 'mapping') await run('plugins', 'enable', plugin.name, '--yes');
    }
    await run('analyze');
    await run('ai', 'set', 'endpoint', ai.endpoint);
    await run('ai', 'set', 'model', 'local-model');
    await run('ai', 'test');
    await run('ai', 'set', 'enabled', 'true');

    browser = await chromium.launch();
    await captureTour(browser, app);
    await captureDemo(browser, app);
    await captureSocialPreview(browser, app);
  } finally {
    await browser?.close();
    await stopServer(app.process);
    ai.close();
    rmSync(tmp, { recursive: true, force: true });
  }
}

await main();
