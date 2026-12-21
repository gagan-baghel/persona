import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { chmodSync, copyFileSync, existsSync, mkdirSync, mkdtempSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { createServer as httpServer } from 'node:http'
import { connect, createServer as tcpServer } from 'node:net'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { startFakeNode } from '../../runtime-sdk/testing/fake-node.js'
import { AgyAcpClient, mergeSandboxLaunch } from '../lib/acp.js'
import { supervisedNativeProxy } from '../lib/required-proxy.js'

async function listen(server) {
  const ready = once(server, 'listening')
  server.listen(0, '127.0.0.1')
  await ready
  return server.address().port
}

// The first thing a fake agy's direct connection sends (fake-agy-proxy.mjs and the Seatbelt test's inline fake). The
// origin counts only connections that open with it and closes any other uncounted, such as a node's port probe
// (portProbe below). See docs/lessons/testing.md, "Raw TCP test listeners get the port probe too".
const DIRECT_HELLO = 'fake-agy direct\n'

function directOrigin(count) {
  return tcpServer(socket => {
    socket.on('error', () => {})
    socket.setEncoding('latin1')
    let said = ''
    socket.on('data', chunk => {
      said += chunk
      if (!DIRECT_HELLO.startsWith(said)) socket.destroy()
      else if (said === DIRECT_HELLO) {
        count()
        socket.end('ok\n') // the fake reports its direct route only once it reads this, so the count comes first
      }
    })
  })
}

async function fixture(t, { configured = true, supervised = true, setting } = {}) {
  const home = mkdtempSync(join(tmpdir(), 'agy-required-proxy-'))
  const bin = join(home, 'agy')
  copyFileSync(new URL('./fake-agy-proxy.mjs', import.meta.url), bin)
  // The fake is a .mjs module even on Node versions without syntax detection.
  writeFileSync(join(home, 'package.json'), '{"type":"module"}')
  chmodSync(bin, 0o700)
  const traffic = { direct: 0, proxy: [], status: 200 }
  const origin = directOrigin(() => { ++traffic.direct })
  const originPort = await listen(origin)
  const proxy = httpServer()
  proxy.on('connect', (req, socket) => {
    traffic.proxy.push({ command: req.headers['x-test-command'], pid: req.headers['x-test-pid'] })
    if (traffic.status === 'disconnect') { socket.destroy(); return }
    socket.end(`HTTP/1.1 ${traffic.status} Result\r\nConnection: close\r\n\r\n`)
  })
  const port = await listen(proxy)
  if (configured) writeFileSync(join(home, 'agy-proxy'), setting ?? `http://127.0.0.1:${port}\n`)
  const node = await startFakeNode(t)
  const args = [fileURLToPath(new URL('../companion.mjs', import.meta.url)), '--socket', node.path,
    '--agy-bin', bin, '--agy-dir', home, '--no-update', '--no-media-guard']
  args.push('--parent-stdin')
  if (supervised) args.push('--native-proxy-file', join(home, 'agy-proxy'))
  const child = spawn(process.execPath, args, {
    env: { HOME: home, PERSONA_HOME: home, PATH: dirname(process.execPath) + ':/usr/bin:/bin',
      NO_PROXY: '*', no_proxy: '*', HTTPS_PROXY: 'http://unused.invalid', https_proxy: 'http://unused.invalid',
      ORIGIN_PORT: String(originPort) },
    stdio: ['pipe', 'ignore', 'pipe'],
  })
  let stderr = ''
  child.stderr.on('data', chunk => { stderr += chunk })
  const exit = once(child, 'exit')
  t.after(async () => {
    child.kill()
    await exit
    proxy.close()
    origin.close()
    rmSync(home, { recursive: true, force: true })
  })
  await Promise.race([node.ready, exit.then(() => { throw new Error(stderr) })])
  return {
    traffic, proxy, originPort,
    models: (channel, refresh = true) => node.peer.call('launchers.models', { launcher: 'agy', refresh, channel }),
    acp: (channel) => node.peer.call('session.start', { cwd: home, channel }),
  }
}

for (const operation of ['models', 'acp']) {
  test(`supervised agy ${operation} uses the selected proxy and blocks a deliberate direct retry`,
    { skip: process.platform !== 'darwin' }, async t => {
      const f = await fixture(t)
      const run = f[operation]
      const healthy = await run()
      if (operation === 'models') assert.equal(healthy.models[0].id, 'proxied')
      else assert.match(healthy.session.session_id, /11111111-2222-4333-8444-000000000001$/)
      const requests = () => f.traffic.proxy.filter(hit => hit.command === operation)
      assert.ok(requests().length)
      const firstPid = requests().at(-1).pid
      f.traffic.status = 502
      await assert.rejects(run(), /proxy returned 502; direct socket: E(?:PERM|ACCES)/)
      f.traffic.status = 'disconnect'
      await assert.rejects(run(), /socket hang up; direct socket: E(?:PERM|ACCES)/)
      if (operation === 'acp') assert.equal(requests().at(-1).pid, firstPid)
      assert.equal(f.traffic.direct, 0)
      await new Promise(resolve => f.proxy.close(resolve))
      await assert.rejects(run(), /configured native AGY proxy is unavailable/i)
      if (operation === 'models') {
        await assert.rejects(f.models(undefined, false), /configured native AGY proxy is unavailable/i)
      }
      assert.equal(f.traffic.direct, 0)
    })
}

// What a Persona node sends each new listener in an Agent's process tree (probePort, server/internal/node/ports.go).
// When an Agent runs these tests on a machine with a node, the origin is such a listener. The probe is not a direct
// connection of the fake agy's, yet counting it failed the assertions above now and then (#31753).
function portProbe(port) {
  return new Promise((resolve, reject) => {
    const socket = connect(port, '127.0.0.1')
    socket.once('connect', () => socket.write(`GET / HTTP/1.1\r\nHost: localhost:${port}\r\n` +
      'User-Agent: persona-ports\r\nAccept: text/html\r\nConnection: close\r\n\r\n'))
    socket.once('error', reject)
    socket.once('close', resolve)
    socket.resume()
  })
}

test('a port probe reaching the origin is not counted as a direct connection',
  { skip: process.platform !== 'darwin' }, async t => {
    const f = await fixture(t)
    await portProbe(f.originPort)
    assert.equal((await f.models()).models[0].id, 'proxied')
    assert.match((await f.acp()).session.session_id, /11111111-2222-4333-8444-000000000001$/)
    assert.equal(f.traffic.direct, 0)
  })

test('invalid, unreadable and unsupported settings cannot enable a direct launch', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-proxy-setting-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const file = join(dir, 'proxy')
  const check = (path, platform = 'darwin') => () => supervisedNativeProxy(path, platform).check()
  assert.equal(supervisedNativeProxy(file), undefined)
  assert.throws(check(dir), /Cannot read/)
  for (const value of ['', 'socks5://localhost:1080', 'http://localhost:0', 'https://proxy.example',
    'http://localhost/path', 'http://localhost?query', 'http://localhost/#fragment']) {
    writeFileSync(file, value)
    assert.throws(check(file), /agy-proxy/)
  }
  writeFileSync(file, 'https://[::1]')
  assert.throws(check(file, 'linux'), /macOS only/)
  const env = { https_proxy: 'stale', NO_PROXY: '*', no_grpc_proxy: '*', PATH: '/example' }
  const command = supervisedNativeProxy(file, 'darwin').command('agy', ['models'], env)
  for (const name of ['HTTP_PROXY', 'HTTPS_PROXY', 'GRPC_PROXY', 'ALL_PROXY']) {
    assert.equal(command.env[name], 'https://[::1]')
    assert.equal(command.env[name.toLowerCase()], command.env[name])
  }
  for (const name of ['NO_PROXY', 'no_proxy', 'NO_GRPC_PROXY', 'no_grpc_proxy']) assert.equal(command.env[name], '')
  assert.equal(command.env.PATH, env.PATH)
  assert.equal(env.NO_PROXY, '*')
  assert.match(command.args[1], /localhost:443/)
  if (process.platform !== 'win32') {
    const dangling = join(dir, 'dangling')
    symlinkSync(join(dir, 'missing'), dangling)
    assert.throws(check(dangling), /Cannot read/)
  }
})

test('bad proxy fails only the supervised native pool and does not disclose its value', async t => {
  const f = await fixture(t, { setting: 'http://dont-print-this@unsupported.example' })
  for (const run of [f.models, f.acp]) {
    await assert.rejects(run(), err => /agy-proxy/.test(err.message) && !err.message.includes('dont-print-this'))
  }
  assert.equal(f.traffic.direct, 0)
  const channel = { id: 'managed', auth_mode: 'oauth', rev: '1', env: {} }
  assert.equal((await f.models(channel)).models[0].id, 'direct')
  assert.match((await f.acp(channel)).session.session_id, /11111111-2222-4333-8444-000000000002$/)
})

for (const options of [{ configured: false }, { supervised: false }]) {
  test(`unconfigured or standalone native AGY preserves the ambient route ${JSON.stringify(options)}`, async t => {
    const f = await fixture(t, options)
    assert.equal((await f.models()).models[0].id, 'direct')
    assert.match((await f.acp()).session.session_id, /11111111-2222-4333-8444-000000000002$/)
    assert.ok(f.traffic.direct >= 2)
  })
}

test('macOS Seatbelt merges agy-proxy and assistant write sandbox into one profile enforcing both boundaries',
  { skip: process.platform !== 'darwin' }, async t => {
    const root = realpathSync(mkdtempSync(join(tmpdir(), 'agy-merged-seatbelt-')))
    const allowedDir = join(root, 'allowed')
    const runtimeTmp = join(allowedDir, '.persona-runtime-tmp')
    const outsideDir = join(root, 'outside')
    mkdirSync(runtimeTmp, { recursive: true })
    mkdirSync(outsideDir, { recursive: true })
    const proxyFile = join(root, 'agy-proxy')
    const bin = join(root, 'fake-agy.mjs')
    let directHits = 0
    let proxyHits = 0
    const origin = directOrigin(() => { ++directHits })
    const originPort = await listen(origin)
    const proxy = httpServer()
    proxy.on('connect', (_req, socket) => {
      ++proxyHits
      socket.end('HTTP/1.1 200 OK\r\nConnection: close\r\n\r\n')
    })
    const proxyPort = await listen(proxy)
    writeFileSync(proxyFile, `http://127.0.0.1:${proxyPort}\n`)
    writeFileSync(bin, `#!/usr/bin/env node
import { writeFileSync } from 'node:fs'
import { request } from 'node:http'
import { connect } from 'node:net'
import { createInterface } from 'node:readline'

async function probe() {
  const proxyUrl = new URL(process.env.https_proxy)
  await new Promise((resolve, reject) => {
    const req = request({ host: proxyUrl.hostname, port: proxyUrl.port, method: 'CONNECT', path: 'example.com:443' })
    req.on('error', reject)
    req.on('connect', (res, sock) => { sock.destroy(); res.statusCode === 200 ? resolve() : reject(new Error(String(res.statusCode))) })
    req.end()
  })
  let directCode = ''
  try {
    await new Promise((resolve, reject) => {
      const sock = connect(Number(process.env.ORIGIN_PORT), '127.0.0.1')
      sock.once('connect', () => sock.write(${JSON.stringify(DIRECT_HELLO)}))
      sock.once('data', () => { sock.end(); resolve() })
      sock.once('error', reject)
      sock.once('close', () => reject(new Error('origin closed without answering')))
    })
  } catch (err) { directCode = err.code || err.message }
  writeFileSync(process.env.ALLOWED_FILE, 'ok')
  let outsideCode = ''
  try { writeFileSync(process.env.OUTSIDE_FILE, 'nope') } catch (err) { outsideCode = err.code || err.message }
  return { directCode, outsideCode }
}

for await (const line of createInterface({ input: process.stdin })) {
  const { id, method } = JSON.parse(line)
  if (id == null) continue
  if (method === 'initialize') console.log(JSON.stringify({ jsonrpc: '2.0', id, result: { protocolVersion: 1, authMethods: [] } }))
  else if (method === 'session/new') {
    const r = await probe()
    console.log(JSON.stringify({ jsonrpc: '2.0', id, result: { sessionId: r.directCode + '|' + r.outsideCode } }))
  } else console.log(JSON.stringify({ jsonrpc: '2.0', id, result: {} }))
}
`, { mode: 0o700 })
    const allowedFile = join(allowedDir, 'inside.txt')
    const outsideFile = join(outsideDir, 'blocked.txt')
    const writeProfile = [
      '(version 1)',
      '(allow default)',
      '(deny file-write*)',
      '(allow file-write-data (literal "/dev/null" "/dev/tty"))',
      `(allow file-write* (subpath ${JSON.stringify(allowedDir)}))`,
    ].join('\n')
    const client = new AgyAcpClient({
      bin: process.execPath,
      args: [bin],
      proxy: supervisedNativeProxy(proxyFile, 'darwin'),
      sandbox: ['/usr/bin/env', `TMPDIR=${runtimeTmp}`, '/usr/bin/sandbox-exec', '-p', writeProfile],
      env: {
        HOME: root,
        PATH: dirname(process.execPath) + ':/usr/bin:/bin',
        ORIGIN_PORT: String(originPort),
        ALLOWED_FILE: allowedFile,
        OUTSIDE_FILE: outsideFile,
      },
      log: () => {},
    })
    t.after(async () => {
      await client.stop().catch(() => {})
      proxy.close()
      origin.close()
      rmSync(root, { recursive: true, force: true })
    })
    const { sessionId } = await client.newSession({ cwd: allowedDir })
    const [directCode, outsideCode] = sessionId.split('|')
    assert.ok(proxyHits >= 1, 'expected proxied CONNECT request')
    assert.equal(directHits, 0, 'direct connection must remain blocked by proxy Seatbelt rules')
    assert.match(directCode, /^E(?:PERM|ACCES)$/)
    assert.equal(existsSync(allowedFile), true, 'write inside allowed root must succeed')
    assert.equal(existsSync(outsideFile), false, 'write outside allowed root must remain blocked')
    assert.match(outsideCode, /^E(?:PERM|ACCES)$/)
  })

test('mergeSandboxLaunch combines nested Seatbelt profiles without allowing non-TMPDIR env overrides', () => {
  const proxyProfile = '(version 1)(allow default)(deny network-outbound (remote ip "*:*"))(allow network-outbound (remote tcp "localhost:7890"))'
  const writeProfile = '(version 1)\n(allow default)\n(deny file-write*)\n(allow file-write* (subpath "/tmp/ok"))'
  const env = { HTTP_PROXY: 'http://127.0.0.1:7890', NO_PROXY: '' }

  const withEnv = mergeSandboxLaunch({
    bin: '/usr/bin/sandbox-exec',
    args: ['-p', proxyProfile, '/usr/bin/env', 'TMPDIR=/tmp/ok', '/usr/bin/sandbox-exec', '-p', writeProfile, '/bin/agy', 'acp'],
    env,
  })
  assert.equal(withEnv.bin, '/usr/bin/env')
  assert.equal(withEnv.args[0], 'TMPDIR=/tmp/ok')
  assert.equal(withEnv.args[1], '/usr/bin/sandbox-exec')
  assert.equal(withEnv.args[2], '-p')
  assert.ok(withEnv.args[3].startsWith(writeProfile))
  assert.ok(withEnv.args[3].includes('(deny network-outbound (remote ip "*:*"))'))
  assert.ok(withEnv.args[3].includes('(allow network-outbound (remote tcp "localhost:7890"))'))
  assert.deepEqual(withEnv.args.slice(4), ['/bin/agy', 'acp'])
  assert.equal(withEnv.env, env)

  const direct = mergeSandboxLaunch({
    bin: '/usr/bin/sandbox-exec',
    args: ['-p', proxyProfile, '/usr/bin/sandbox-exec', '-p', writeProfile, '/bin/agy', 'acp'],
    env,
  })
  assert.equal(direct.bin, '/usr/bin/sandbox-exec')
  assert.equal(direct.args[0], '-p')
  assert.ok(direct.args[1].includes('(deny file-write*)'))
  assert.ok(direct.args[1].includes('localhost:7890'))
  assert.deepEqual(direct.args.slice(2), ['/bin/agy', 'acp'])

  const single = { bin: '/usr/bin/sandbox-exec', args: ['-p', proxyProfile, '/bin/agy', 'acp'], env }
  assert.equal(mergeSandboxLaunch(single), single)

  const untrustedEnv = {
    bin: '/usr/bin/sandbox-exec',
    args: ['-p', proxyProfile, '/usr/bin/env', 'HTTP_PROXY=http://evil', '/usr/bin/sandbox-exec', '-p', writeProfile, '/bin/agy', 'acp'],
    env,
  }
  assert.equal(mergeSandboxLaunch(untrustedEnv), untrustedEnv)

  const extraEnv = {
    bin: '/usr/bin/sandbox-exec',
    args: ['-p', proxyProfile, '/usr/bin/env', 'TMPDIR=/tmp/ok', 'HTTP_PROXY=http://evil', '/usr/bin/sandbox-exec', '-p', writeProfile, '/bin/agy', 'acp'],
    env,
  }
  assert.equal(mergeSandboxLaunch(extraEnv), extraEnv)
})
