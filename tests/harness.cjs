// Run with Node, Playwright and Chromium after building the standalone binary.
const assert = require('node:assert/strict');
const { execFileSync, spawn } = require('node:child_process');
const fs = require('node:fs');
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

async function runBrowser(fixture, review) {
  const temp = fs.realpathSync(os.tmpdir());
  const dir = fs.mkdtempSync(path.join(temp, 'diffrail-browser-'));
  let browser, server, closed;
  try {
    const data = fixture(dir, initRepo(dir));
    server = spawn(exe, ['--no-open', dir], { windowsHide: true, stdio: ['ignore', 'pipe', 'inherit'] });
    closed = new Promise(resolve => server.once('close', resolve));
    const url = await localURL(server);
    browser = await chromium.launch({ headless: true });
    const page = await browser.newPage({ locale: 'en-US', serviceWorkers: 'block' });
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

module.exports = { runBrowser };
