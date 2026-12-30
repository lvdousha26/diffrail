import { realpath, stat } from 'node:fs/promises'
import { Launchers, localPath } from './launcher.js'

export const inject = ['webServer', 'sessions', 'workingDirectory']

const addresses = new Set(['127.0.0.1', '::1', '::ffff:127.0.0.1'])
const hosts = new Set(['localhost', '127.0.0.1', '[::1]'])

// DSH can also serve other devices. This route is only for a browser on this
// machine, with the owner's DSH cookie and a same-origin POST.
function localOwner(req, peer) {
  const { headers, socket } = req
  if (peer?.principal?.kind !== 'owner' || peer.signal?.aborted !== false ||
      !addresses.has(socket.localAddress) || !addresses.has(socket.remoteAddress) ||
      Object.keys(headers).some(key => /^(forwarded|x-forwarded-.+|x-real-ip)$/.test(key)) ||
      (headers['sec-fetch-site'] && headers['sec-fetch-site'] !== 'same-origin')) return false
  const scheme = socket.encrypted ? 'https:' : 'http:'
  const origin = headers.origin
  if (origin !== scheme + '//' + headers.host || !URL.canParse(origin)) return false
  const url = new URL(origin)
  return url.origin === origin && hosts.has(url.hostname) &&
    Number(url.port || (socket.encrypted ? 443 : 80)) === socket.localPort
}

async function command(req) {
  if (req.method !== 'POST' ||
      req.headers['content-type']?.split(';')[0].trim().toLowerCase() !== 'application/json') return
  const parts = []
  let size = 0
  for await (const chunk of req) {
    size += chunk.length
    if (size <= 1024) parts.push(chunk)
  }
  if (size > 1024) return
  const input = JSON.parse(Buffer.concat(parts).toString('utf8'))
  if (typeof input?.sessionId !== 'string' || !input.sessionId || input.sessionId.length > 256 ||
      !['review', 'edit', 'stop'].includes(input.mode) || Object.keys(input).length !== 2) return
  return input
}

function reply(res, status, code) {
  res.writeHead(status, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' })
  res.end(JSON.stringify({ code }))
}

export function apply(ctx) {
  const processes = new Launchers()
  ctx.effect(() => () => processes.dispose(), 'diffrail: managed viewers')
  ctx.on('session/disposed', session => processes.stop(session.id))
  ctx.effect(() => ctx.webServer.register({
    path: '/diffrail/open',
    kind: 'exact',
    auth: 'required',
    async handler(req, res, peer) {
      if (!localOwner(req, peer)) return reply(res, 403, 'forbidden')
      const input = await command(req).catch(() => undefined)
      if (!input) return reply(res, 400, 'invalid')

      const { sessionId, mode } = input
      try {
        const session = ctx.sessions.get(sessionId)
        const current = () => session && ctx.sessions.get(sessionId) === session &&
          ctx.workingDirectory.host(session) === undefined && ctx.workingDirectory.get(session)
        const path = current()
        if (!localPath(path) || !localPath(session.header.cwd) || peer.signal.aborted) return reply(res, 403, 'workspace')
        // A user can still stop a viewer if the checkout has been deleted.
        if (mode === 'stop') {
          processes.stop(sessionId)
          return reply(res, 200, 'stopped')
        }
        const directory = await realpath(path)
        if (!localPath(directory) || !(await stat(directory)).isDirectory()) return reply(res, 400, 'workspace')
        // A tab can switch to another host or directory during filesystem I/O.
        if (peer.signal.aborted || current() !== path || res.destroyed) return reply(res, 403, 'workspace')
        const code = await processes.open(sessionId, directory, mode)
        reply(res, code === 'opened' ? 200 : 503, code)
      } catch {
        // File paths, process output and credentials never enter an HTTP reply.
        reply(res, 400, 'workspace')
      }
    },
  }), 'diffrail: local owner route')
}
