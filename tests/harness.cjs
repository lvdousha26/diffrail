// Run with Node, Playwright and Chromium after building the standalone binary.
const assert = require('node:assert/strict');
const { execFileSync, spawn } = require('node:child_process');
const { randomUUID } = require('node:crypto');
const { once } = require('node:events');
const fs = require('node:fs');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const { chromium } = require('playwright');

const exe = process.argv[2] ? path.resolve(process.argv[2])
  : path.join(__dirname, '..', 'dist', process.platform === 'win32' ? 'diffrail.exe' : 'diffrail');

function initRepo(dir) {
  const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !/^GIT_/i.test(key)));
  env.GIT_CONFIG_NOSYSTEM = '1';
  env.GIT_CONFIG_GLOBAL = path.join(dir, '.git', 'no-global-config');
  const git = (...args) => execFileSync('git', args, { env, cwd: dir, windowsHide: true, timeout: 10000 });
  git('init', '-q', '--template=');
  git('config', 'core.autocrlf', 'false');
  return git;
}

async function localURL(server) {
  let timer;
  try {
    return await new Promise((resolve, reject) => {
      timer = setTimeout(() => reject(new Error('Timed out waiting for the local URL')), 10000);
      server.once('error', reject);
      server.once('close', code => reject(new Error('Diffrail exited before startup: ' + code)));
      let output = '';
      server.stdout.on('data', chunk => {
        output += chunk;
        const match = output.match(/^(http:\/\/127\.0\.0\.1:\d+\/#\S+)\r?\n/m);
        if (match) resolve(match[1]);
      });
    });
  } finally {
    clearTimeout(timer);
  }
}

const stages = review => Array.isArray(review) ? review : [review];

async function runBrowser(fixture, review, {
  git = true, args = dir => [dir], locale = 'en-US', cacheHome = false, viewport, beforeOpen,
} = {}) {
  const temp = fs.realpathSync(os.tmpdir());
  const root = fs.mkdtempSync(path.join(temp, 'diffrail-browser-'));
  const dir = git ? root : path.join(root, 'project');
  let browser;
  try {
    if (!git) fs.mkdirSync(dir);
    const data = fixture(dir, git ? initRepo(dir) : undefined);
    let env;
    if (process.platform === 'win32' || cacheHome) {
      // Even a read-only viewer can load saved settings. Never use the
      // current user's profile or include local settings in the input.
      const cache = git ? path.join(dir, '.git', 'cache') : path.join(root, 'cache');
      env = { ...process.env, LOCALAPPDATA: cache, XDG_CACHE_HOME: cache };
      for (const name of Object.keys(env)) {
        if (name.toUpperCase() === 'LOCALAPPDATA') env[name] = cache;
      }
      if (process.platform === 'darwin') env.HOME = cache;
    }
    browser = await chromium.launch({ headless: true });
    // Restart the binary with a fresh browser context between stages.
    for (const step of stages(review)) {
      const server = spawn(exe, ['--no-open', ...args(dir, data)], { cwd: dir, env, windowsHide: true, stdio: ['ignore', 'pipe', 'inherit'] });
      const closed = new Promise(resolve => server.once('close', resolve));
      try {
        const url = await localURL(server);
        const page = await browser.newPage({ locale, viewport, serviceWorkers: 'block' });
        const problems = [];
        const origin = new URL(url).origin;
        page.on('pageerror', error => problems.push(error.message));
        await page.route('**/*', route => {
          const dest = new URL(route.request().url()).origin;
          if (dest === origin) return route.continue();
          problems.push('Unexpected request to ' + dest);
          return route.abort();
        });
        page.setDefaultTimeout(10000);
        // Desktop startup can request the local profile before goto resolves.
        await beforeOpen?.(page);
        await page.goto(url);
        await step(page, data);
        await page.close();
        assert.deepEqual(problems, []);
      } finally {
        server.kill();
        await closed;
      }
    }
  } finally {
    try {
      await browser?.close();
    } finally {
      assert.equal(path.dirname(fs.realpathSync(root)), temp);
      fs.rmSync(root, { recursive: true, force: true, maxRetries: 4 });
    }
  }
}

async function runModelBrowser(fixture, reply, review, options) {
  const calls = [];
  let held;
  const key = randomUUID();
  const mock = { calls, key };
  const checkCalls = () => {
    for (const call of calls) {
      assert.equal(call.url, '/v1/chat/completions');
      assert.equal(call.model, call.system.startsWith('FIGURE.') ? 'local-vision' : 'local-mock');
      assert.ok(call.authorized);
      assert.ok(!call.body.includes(key));
      assert.doesNotMatch(call.body, /private-marker|binary-marker|\.env|binary\.dat/);
    }
  };
  mock.count = n => {
    assert.equal(calls.length, n, 'unexpected model call count');
    checkCalls();
  };
  function modelFixture(dir, git) {
    const data = fixture(dir, git);
    fs.writeFileSync(path.join(dir, '.env'), 'LOCAL_ONLY=private-marker\n');
    fs.writeFileSync(path.join(dir, 'binary.dat'), '\0binary-marker\n');
    return data;
  }
  const server = http.createServer((req, res) => {
    let body = '';
    req.setEncoding('utf8');
    req.on('data', chunk => { body += chunk; });
    req.on('end', () => {
      try {
        const { model, messages } = JSON.parse(body);
        const system = messages[0].content;
        // The vision request carries typed text and image parts, not JSON text.
        const contentIn = messages[1].content;
        const input = system.startsWith('FIGURE.') ? contentIn : JSON.parse(contentIn);
        const { items } = input;
        const authorized = req.headers.authorization === 'Bearer ' + key;
        const interrupted = !!held;
        calls.push({ url: req.url, authorized, body, model, items, input, system, interrupted });
        if (interrupted) {
          held.push(res);
          return server.emit('blocked');
        }
        const result = reply(items, calls.length, system, input);
        const content = JSON.stringify(Array.isArray(result) ? { groups: result } : result);
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({
          choices: [{ finish_reason: 'stop', message: { content } }],
          usage: { prompt_tokens: 101, completion_tokens: 23, total_tokens: 124 },
        }));
      } catch {
        res.writeHead(400).end();
      }
    });
  });
  server.listen(0, '127.0.0.1');
  try {
    await once(server, 'listening');
    mock.endpoint = 'http://127.0.0.1:' + server.address().port + '/v1';
    const withMock = step => async (page, data) => {
      mock.configure = async () => {
        await page.locator('#ai-base').fill(mock.endpoint);
        await page.locator('#ai-model').fill('local-mock');
        await page.locator('#ai-key').fill(mock.key);
      };
      mock.saveManualProfile = async () => {
        await page.locator('#ai-save-profile').waitFor();
        await mock.configure();
        await page.uncheck('#ai-auto-open');
        await page.click('#ai-save-profile');
        await page.locator('#ai-delete-profile').waitFor();
        assert.ok(!await page.isChecked('#ai-auto-open'));
      };
      // Refuse any test configuration that could contact a real endpoint.
      await page.route(new URL(page.url()).origin + '/api/ai/{start,explain}', async route => {
        const { baseUrl, session } = route.request().postDataJSON();
        await mock.pause;
        return baseUrl === mock.endpoint || (!baseUrl && session) ? route.continue() : route.abort();
      });
      // Hold all requests so concurrency and cancellation are observable
      // independently of arrival order and loopback response timing.
      mock.stopDuring = async (action, width = 1, interrupt = () => page.locator('#ai-stop').click()) => {
        const watch = (target, event) => once(target, event, { signal: AbortSignal.timeout(10000) });
        const expected = calls.length + width;
        held = [];
        await action();
        while (held.length < width) await watch(server, 'blocked');
        await Promise.all([...held.map(response => watch(response, 'close')), interrupt()]);
        held = null;
        mock.count(expected);
      };
      await step(page, data, mock);
      checkCalls();
    };
    await runBrowser(modelFixture, stages(review).map(withMock), options);
  } finally {
    server.close();
    server.closeAllConnections();
  }
}

async function changeLanguage(page, value) {
  await page.click('#settings');
  await Promise.all([
    page.waitForResponse('**/api/files?mode=all&force=1&initial=1'),
    page.selectOption('#lang', value),
  ]);
  // Static documents share the loading state but hide the refresh button.
  await page.locator('#refresh:not(.busy)').waitFor({ state: 'attached' });
}

module.exports = { runBrowser, runModelBrowser, changeLanguage };
