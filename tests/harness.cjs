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

async function runBrowser(fixture, review, { git = true, args = dir => [dir], locale = 'en-US' } = {}) {
  const temp = fs.realpathSync(os.tmpdir());
  const dir = fs.mkdtempSync(path.join(temp, 'diffrail-browser-'));
  let browser, server, closed;
  try {
    const data = fixture(dir, git ? initRepo(dir) : undefined);
    server = spawn(exe, ['--no-open', ...args(dir, data)], { cwd: dir, windowsHide: true, stdio: ['ignore', 'pipe', 'inherit'] });
    closed = new Promise(resolve => server.once('close', resolve));
    const url = await localURL(server);
    browser = await chromium.launch({ headless: true });
    const page = await browser.newPage({ locale, serviceWorkers: 'block' });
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
    await page.goto(url);
    await review(page, data);
    assert.deepEqual(problems, []);
  } finally {
    try {
      await browser?.close();
    } finally {
      server?.kill();
      await closed;
      assert.equal(path.dirname(fs.realpathSync(dir)), temp);
      fs.rmSync(dir, { recursive: true, force: true, maxRetries: 4 });
    }
  }
}

async function runModelBrowser(fixture, reply, review, options) {
  const calls = [];
  const key = randomUUID();
  const mock = { calls, key };
  const checkCalls = () => {
    for (const call of calls) {
      assert.equal(call.url, '/v1/chat/completions');
      assert.equal(call.model, 'local-mock');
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
        const { items } = JSON.parse(messages[1].content);
        const system = messages[0].content;
        const authorized = req.headers.authorization === 'Bearer ' + key;
        const interrupted = calls.length + 1 === mock.holdAt;
        calls.push({ url: req.url, authorized, body, model, items, system, interrupted });
        if (interrupted) return server.emit('blocked', res);
        const groups = reply(items, calls.length, system);
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({
          choices: [{ finish_reason: 'stop', message: { content: JSON.stringify({ groups }) } }],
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
    await runBrowser(modelFixture, async (page, data) => {
      // Refuse any test configuration that could contact a real endpoint.
      await page.route(new URL('/api/ai/start', page.url()).href, async route => {
        const { baseUrl, session } = route.request().postDataJSON();
        await mock.pause;
        return baseUrl === mock.endpoint || (!baseUrl && session) ? route.continue() : route.abort();
      });
      mock.stopDuring = async (action, offset = 1, interrupt = () => page.locator('#ai-stop').click()) => {
        const watch = (target, event) => once(target, event, { signal: AbortSignal.timeout(10000) });
        mock.holdAt = calls.length + offset;
        const [[response]] = await Promise.all([watch(server, 'blocked'), action()]);
        await Promise.all([watch(response, 'close'), interrupt()]);
        mock.count(mock.holdAt);
      };
      await review(page, data, mock);
      checkCalls();
    }, options);
  } finally {
    server.close();
    server.closeAllConnections();
  }
}

module.exports = { runBrowser, runModelBrowser };
