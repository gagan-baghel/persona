import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { it } from 'node:test'
import { AgyAcpClient } from '../lib/acp.js'

it('caches the native port for one process and discovers a replacement port', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-native-port-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const client = new AgyAcpClient()
  client.ensureStarted = async () => {}
  for (const generation of [1, 2]) {
    const server = createServer((req, res) => {
      req.resume()
      res.end(JSON.stringify({ generation }))
    })
    t.after(() => server.close())
    await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
    const file = join(dir, `native-${generation}.log`)
    writeFileSync(file, `random port at ${server.address().port} for HTTP\n`)
    client.proc = {}
    client.nativeLogs.set(client.proc, { file })
    assert.deepEqual(await client.nativeRequest('Read', {}), { generation })
    rmSync(file)
    assert.deepEqual(await client.nativeRequest('Read', {}), { generation })
  }
})

it('rejects JSON null and non-object nativeRequest payloads cleanly without uncaught exceptions', async (t) => {
  const unhandled = []
  const onUnhandled = (err) => unhandled.push(err)
  process.on('uncaughtException', onUnhandled)
  process.on('unhandledRejection', onUnhandled)
  t.after(() => {
    process.off('uncaughtException', onUnhandled)
    process.off('unhandledRejection', onUnhandled)
  })

  const dir = mkdtempSync(join(tmpdir(), 'agy-native-null-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  let status = 500
  let payload = 'null'
  const server = createServer((req, res) => {
    req.resume()
    res.writeHead(status, { 'Content-Type': 'application/json' })
    res.end(payload)
  })
  t.after(() => server.close())
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))

  const file = join(dir, 'native.log')
  writeFileSync(file, `random port at ${server.address().port} for HTTP\n`)
  const client = new AgyAcpClient()
  client.ensureStarted = async () => {}
  client.proc = {}
  client.nativeLogs.set(client.proc, { file })

  await assert.rejects(client.nativeRequest('Read', {}), /returned 500/)
  status = 200
  for (const body of ['null', '123', '"ok"', '[]']) {
    payload = body
    await assert.rejects(client.nativeRequest('Read', {}), /non-object JSON payload/)
  }
  assert.deepEqual(unhandled, [])
})

it('returns undefined from nativePort and fails nativeRequest cleanly when native log is missing', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-native-missing-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const file = join(dir, 'missing-native.log')

  const client = new AgyAcpClient()
  client.ensureStarted = async () => {}
  client.call = async () => ({ sessions: [] })
  client.proc = {}
  client.nativeLogs.set(client.proc, { file })

  assert.equal(client.nativePort(), undefined)
  await assert.rejects(
    client.nativeRequest('Read', {}),
    /Antigravity did not expose its native conversation service/,
  )

  // If the log appears while startNative initializes the language server, discovery still succeeds.
  const file2 = join(dir, 'delayed-native.log')
  client.proc = {}
  client.nativeLogs.set(client.proc, { file: file2 })
  client.call = async () => {
    writeFileSync(file2, 'random port at 43210 for HTTP\n')
    return { sessions: [] }
  }
  await client.startNative()
  assert.equal(client.nativePort(), 43210)
})

it('generates a fresh per-process CSRF token for agy acp and sends X-Codeium-Csrf-Token on nativeRequest', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-native-csrf-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))

  // Fake agy acp script that starts a local HTTP server enforcing ANTIGRAVITY_SERVER_CSRF_TOKEN,
  // matching agy 1.6.0's ConnectRPC authentication behavior.
  const fakeAgy = join(dir, 'fake-agy.mjs')
  const seenTokensFile = join(dir, 'seen-tokens.txt')
  writeFileSync(
    fakeAgy,
    `
import { appendFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { createInterface } from 'node:readline'

const logIndex = process.argv.indexOf('--log-file')
const logFile = logIndex >= 0 ? process.argv[logIndex + 1] : ''
const expected = process.env.ANTIGRAVITY_SERVER_CSRF_TOKEN || ''
appendFileSync(${JSON.stringify(seenTokensFile)}, expected + '\\n')

const server = createServer((req, res) => {
  req.resume()
  const got = req.headers['x-codeium-csrf-token']
  res.setHeader('Content-Type', 'application/json')
  if (!got) {
    res.writeHead(401)
    res.end(JSON.stringify({ code: 'unauthenticated', message: 'unauthenticated: missing CSRF token' }))
    return
  }
  if (!expected || got !== expected) {
    res.writeHead(401)
    res.end(JSON.stringify({ code: 'unauthenticated', message: 'unauthenticated: invalid CSRF token' }))
    return
  }
  res.writeHead(200)
  res.end(JSON.stringify({ ok: true, path: req.url }))
})
await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
const port = server.address().port

const rl = createInterface({ input: process.stdin })
rl.on('line', (line) => {
  const msg = JSON.parse(line)
  if (msg.method === 'initialize') {
    process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: msg.id, result: { protocolVersion: 1, agentInfo: { name: 'Fake', version: '1.6.0' } } }) + '\\n')
    return
  }
  if (msg.method === 'session/list') {
    if (logFile) appendFileSync(logFile, 'Language server listening on random port at ' + port + ' for HTTP\\n')
    process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: msg.id, result: { sessions: [] } }) + '\\n')
  }
})
`,
  )

  const client = new AgyAcpClient({
    bin: process.execPath,
    args: [fakeAgy, 'acp'],
    // Inherited empty or stale token must be overwritten by a fresh per-child token.
    env: { ANTIGRAVITY_SERVER_CSRF_TOKEN: '' },
  })
  t.after(() => client.stop())

  const first = await client.nativeRequest('RetrieveUserQuotaSummary', { request: { forceRefresh: false } })
  assert.deepEqual(first, { ok: true, path: '/exa.language_server_pb.LanguageServerService/RetrieveUserQuotaSummary' })
  const firstToken = client.nativeLogs.get(client.proc)?.csrfToken
  assert.match(firstToken, /^[0-9a-f]{64}$/)

  // Recycling spawns a new process with a distinct token and authenticates with the new token.
  await client.recycle('test recycle', true)
  const second = await client.nativeRequest('GetCascadeTrajectory', { cascadeId: 'abc' })
  assert.deepEqual(second, { ok: true, path: '/exa.language_server_pb.LanguageServerService/GetCascadeTrajectory' })
  const secondToken = client.nativeLogs.get(client.proc)?.csrfToken
  assert.match(secondToken, /^[0-9a-f]{64}$/)
  assert.notEqual(secondToken, firstToken)
})

it('omits X-Codeium-Csrf-Token when absent and surfaces 401 unauthenticated errors cleanly', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-native-csrf-neg-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))

  const seenHeaders = []
  const server = createServer((req, res) => {
    req.resume()
    seenHeaders.push(req.headers['x-codeium-csrf-token'])
    res.setHeader('Content-Type', 'application/json')
    if (!req.headers['x-codeium-csrf-token']) {
      res.writeHead(401)
      res.end(JSON.stringify({ code: 'unauthenticated', message: 'unauthenticated: missing CSRF token' }))
      return
    }
    if (req.headers['x-codeium-csrf-token'] !== 'expected-token') {
      res.writeHead(401)
      res.end(JSON.stringify({ code: 'unauthenticated', message: 'unauthenticated: invalid CSRF token' }))
      return
    }
    res.writeHead(200)
    res.end(JSON.stringify({ ok: true }))
  })
  t.after(() => server.close())
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))

  const file = join(dir, 'native.log')
  writeFileSync(file, `random port at ${server.address().port} for HTTP\n`)
  const client = new AgyAcpClient()
  client.ensureStarted = async () => {}
  client.proc = {}

  // Without csrfToken on state, no header is sent and 401 unauthenticated surfaces cleanly.
  client.nativeLogs.set(client.proc, { file })
  await assert.rejects(
    client.nativeRequest('RetrieveUserQuotaSummary', {}),
    (error) => error.code === 'unauthenticated' && /missing CSRF token/.test(error.message),
  )
  assert.equal(seenHeaders[0], undefined)

  // With a mismatched csrfToken, server rejects with invalid CSRF token.
  client.nativeLogs.set(client.proc, { file, csrfToken: 'wrong-token' })
  await assert.rejects(
    client.nativeRequest('RetrieveUserQuotaSummary', {}),
    (error) => error.code === 'unauthenticated' && /invalid CSRF token/.test(error.message),
  )
  assert.equal(seenHeaders[1], 'wrong-token')

  // With the matching csrfToken, request succeeds.
  client.nativeLogs.set(client.proc, { file, csrfToken: 'expected-token' })
  assert.deepEqual(await client.nativeRequest('RetrieveUserQuotaSummary', {}), { ok: true })
  assert.equal(seenHeaders[2], 'expected-token')
})
