import assert from 'node:assert/strict'
import { EventEmitter } from 'node:events'
import { realpathSync } from 'node:fs'
import { delimiter, dirname, join } from 'node:path'
import { PassThrough } from 'node:stream'
import test from 'node:test'
import { childEnv, executable, Launchers, localPath } from '../launcher.js'

const exe = realpathSync.native(process.execPath)
const dir = join(import.meta.dirname, '工作区 with spaces')

test('a binary must be an absolute local file, with no implicit PATH search', () => {
  for (const path of ['diffrail', 'bin/diffrail.exe', '//server/share', '\\\\server\\share', '\0']) {
    assert.equal(localPath(path), false)
    assert.equal(executable(path), undefined)
  }
  assert.equal(executable(dirname(exe)), undefined)
  assert.equal(executable(exe), exe)
})

test('the child inherits desktop and Git search paths without DSH or API credentials', () => {
  const trusted = dirname(exe)
  const env = childEnv(dir, {
    PATH: ['.', '', dir, join(dir, 'bin'), trusted].join(delimiter),
    HOME: 'home', DSH_HOME: 'private', OPENAI_API_KEY: 'private',
    DEEPSEEK_API_KEY: 'private', NODE_OPTIONS: 'private', GIT_DIR: 'other',
  })
  assert.deepEqual(env, { HOME: 'home', PATH: trusted })
})

function fixture(t) {
  const saved = process.env.DIFFRAIL_BIN
  process.env.DIFFRAIL_BIN = exe
  const children = []
  const manager = new Launchers((file, args, opts) => {
    const child = Object.assign(new EventEmitter(), {
      file, args, opts, stdin: new PassThrough(), stdout: new PassThrough(),
    })
    children.push(child)
    return child
  })
  t.after(() => {
    manager.dispose()
    for (const child of children) child.emit('close')
    if (saved === undefined) delete process.env.DIFFRAIL_BIN
    else process.env.DIFFRAIL_BIN = saved
  })
  return { manager, children }
}

test('coalesces pending opens, reopens by stdin, and isolates editable viewers', async t => {
  const { manager, children } = fixture(t)
  const start = manager.open('a', dir, 'review')
  const pending = manager.open('a', dir, 'review')
  const [review] = children
  assert.equal(children.length, 1)
  assert.equal(review.file, exe)
  assert.deepEqual(review.args, ['--managed', '--read-only', '--', dir])
  assert.equal(review.opts.cwd, dirname(exe))
  assert.equal(review.opts.shell, false)
  assert.equal(review.opts.windowsHide, true)
  review.stdout.write('rea')
  review.stdout.write('dy\r\n')
  assert.deepEqual(await Promise.all([start, pending]), ['opened', 'opened'])
  assert.equal(await manager.open('a', dir, 'review'), 'opened')
  assert.equal(review.stdin.read().toString(), 'open\n')
  const edit = manager.open('a', dir, 'edit')
  const other = manager.open('b', dir, 'review')
  assert.deepEqual(children[1].args, ['--managed', '--', dir])
  children[1].stdout.write('ready\n')
  children[2].stdout.write('ready\n')
  assert.equal(await edit, 'opened')
  assert.equal(await other, 'opened')
  manager.stop('a')
  assert.deepEqual(children.map(c => c.stdin.writableEnded), [true, true, false])
  manager.dispose()
  assert.equal(children[2].stdin.writableEnded, true)
  assert.equal(await manager.open('a', dir, 'review'), 'failed')
})

test('failed or obsolete viewers do not permanently block another launch', async t => {
  const { manager, children } = fixture(t)
  const first = manager.open('s', dir, 'review')
  children[0].emit('error', new Error('mock failure'))
  assert.equal(await first, 'failed')
  const outdated = manager.open('s', dir, 'review')
  children[1].stdout.write('unexpected output\n')
  assert.equal(await outdated, 'failed')
  assert.equal(children[1].stdin.writableEnded, true)
  const retry = manager.open('s', dir, 'review')
  children[1].emit('close')
  children[2].stdout.write('ready\n')
  assert.equal(await retry, 'opened')
  assert.equal(await manager.open('s', dir, 'review'), 'opened')
  assert.equal(children.length, 3)
})
