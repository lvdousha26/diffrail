import { spawn } from 'node:child_process'
import { realpathSync, statSync } from 'node:fs'
import { delimiter, dirname, isAbsolute, join, relative, sep } from 'node:path'

const windows = process.platform === 'win32'
// pnpm links the whole package into a DSH profile. Trust that installation
// root, but reject redirection of the bin directory or executable inside it.
const packageRoot = realpathSync.native(import.meta.dirname)
const bundled = join(packageRoot, 'bin', windows ? 'diffrail.exe' : 'diffrail')

export function localPath(path) {
  return typeof path === 'string' && isAbsolute(path) && !path.includes('\0') &&
    !/^[\\/]{2}/.test(path) && (!windows || /^[a-z]:[\\/]/i.test(path))
}

export function executable(source = process.env.DIFFRAIL_BIN ?? bundled) {
  if (!localPath(source) || (windows && !/\.exe$/i.test(source))) return
  try {
    const file = realpathSync.native(source)
    if (!localPath(file) || relative(source, file) || !statSync(file).isFile()) return
    return file
  } catch {
    return undefined
  }
}

// The child needs Git and the desktop opener, not DSH's provider credentials,
// Node options, Git overrides or the current repository's executable search path.
export function childEnv(directory, source = process.env) {
  const env = {}
  for (const key of ['SYSTEMROOT', 'WINDIR', 'COMSPEC', 'PATHEXT', 'USERPROFILE',
    'LOCALAPPDATA', 'APPDATA', 'TEMP', 'TMP', 'TMPDIR', 'HOME', 'LANG', 'DISPLAY',
    'WAYLAND_DISPLAY', 'XDG_RUNTIME_DIR', 'DBUS_SESSION_BUS_ADDRESS']) {
    if (source[key]) env[key] = source[key]
  }
  env.PATH = (source.PATH ?? '').split(delimiter).filter(path => {
    if (!localPath(path)) return false
    const rel = relative(directory, path)
    return isAbsolute(rel) || rel === '..' || rel.startsWith('..' + sep)
  }).join(delimiter)
  return env
}

// Each session may have one read-only and one editable viewer. A managed
// viewer owns its browser URL. The only wire words are "ready" and "open".
export class Launchers {
  #viewers = new Map()
  #disposed = false
  #start

  constructor(start = spawn) {
    this.#start = start
  }

  async open(sessionId, directory, mode) {
    if (this.#disposed || !localPath(directory) || !['review', 'edit'].includes(mode)) return 'failed'
    const key = mode + ':' + sessionId
    const previous = this.#viewers.get(key)
    if (previous?.directory === directory) {
      if (!previous.ready) return previous.result
      return new Promise(resolve => {
        previous.child.stdin.write('open\n', err => resolve(err ? 'failed' : 'opened'))
      })
    }
    previous?.stop()
    const file = executable()
    if (!file) return 'missing'
    const args = ['--managed']
    if (mode === 'review') args.push('--read-only')
    args.push('--', directory)

    let child
    try {
      child = this.#start(file, args, {
        cwd: dirname(file), env: childEnv(directory), shell: false, windowsHide: true,
        stdio: ['pipe', 'pipe', 'ignore'],
      })
    } catch {
      return 'failed'
    }

    const { promise, resolve } = Promise.withResolvers()
    const timer = setTimeout(() => viewer.stop(), 15000)
    let done = false
    const forget = () => {
      done = true
      clearTimeout(timer)
      if (this.#viewers.get(key) === viewer) this.#viewers.delete(key)
      resolve('failed')
    }
    const viewer = {
      sessionId, directory, child, ready: false, result: promise,
      stop() {
        if (done) return
        forget()
        child.stdin.end()
        const force = setTimeout(() => child.kill(), 6500)
        force.unref()
        child.once('close', () => clearTimeout(force))
      },
    }
    this.#viewers.set(key, viewer)
    child.once('error', forget)
    child.once('close', forget)
    child.stdin.on('error', viewer.stop)
    child.stdout.on('error', viewer.stop)
    let receipt = ''
    child.stdout.on('data', chunk => {
      if (done || viewer.ready) return
      receipt += chunk.toString('ascii')
      if (receipt === 'ready\n' || receipt === 'ready\r\n') {
        clearTimeout(timer)
        viewer.ready = true
        resolve('opened')
      } else if (receipt.length >= 7 || receipt.includes('\n')) {
        viewer.stop()
      }
    })
    return promise
  }

  stop(sessionId) {
    for (const viewer of this.#viewers.values()) {
      if (viewer.sessionId === sessionId) viewer.stop()
    }
  }

  dispose() {
    this.#disposed = true
    for (const viewer of this.#viewers.values()) viewer.stop()
  }
}
