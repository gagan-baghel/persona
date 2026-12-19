import assert from 'node:assert/strict'
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { createServer as createSocksServer } from 'node:net'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { AgyAcpClient } from '../lib/acp.js'
import { gatewayModelNames, geminiKeyMode, proxyUrlFor, redactLog, served } from '../lib/provider.js'
import { createAgyRuntime } from '../lib/runtime.js'

const FAKE = fileURLToPath(new URL('./fake-acp-gemini-key.mjs', import.meta.url))
const KEY = 'test-key-0123456789'

// A fake Gemini-compatible gateway: GET /v1beta/models, paged, key in x-goog-api-key.
async function gateway(t) {
  const requests = []
  const server = createServer((req, res) => {
    const url = new URL(req.url, 'http://gateway.test')
    requests.push({ path: url.pathname, key: req.headers['x-goog-api-key'], token: url.searchParams.get('pageToken') })
    if (req.headers['x-goog-api-key'] !== KEY) { res.writeHead(401).end('{}'); return }
    const first = !url.searchParams.get('pageToken')
    const generate = ['generateContent', 'streamGenerateContent']
    res.setHeader('content-type', 'application/json')
    res.end(JSON.stringify(first
      ? { models: [
        { name: 'models/gemini-4-neon', baseModelId: 'gemini-4-neon', displayName: 'gemini-4-neon', supportedGenerationMethods: generate },
        { name: 'models/gemini-3.8-flash', baseModelId: 'gemini-3.8-flash', displayName: 'gemini-3.8-flash', supportedGenerationMethods: generate },
        { name: 'models/text-embedding', supportedGenerationMethods: ['embedContent'] },
      ], nextPageToken: 'more' }
      : { models: [{ name: 'models/gateway-only-model', displayName: 'Gateway only' }] }))
  })
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve))
  t.after(() => server.close())
  return { base: `http://127.0.0.1:${server.address().port}`, requests }
}

test('provider mode: PERSONA_AGY_MODEL_PROVIDER wins over agy settings.json', (t) => {
  const agyDir = mkdtempSync(join(tmpdir(), 'agy-provider-'))
  t.after(() => rmSync(agyDir, { recursive: true, force: true }))
  assert.equal(geminiKeyMode({ env: {}, agyDir }), false)
  writeFileSync(join(agyDir, 'settings.json'), '{"modelProvider":"gemini"}')
  assert.equal(geminiKeyMode({ env: {}, agyDir }), true)
  assert.equal(geminiKeyMode({ env: { PERSONA_AGY_MODEL_PROVIDER: 'oauth' }, agyDir }), false)
  writeFileSync(join(agyDir, 'settings.json'), '{"modelProvider":"oauth"}')
  assert.equal(geminiKeyMode({ env: { PERSONA_AGY_MODEL_PROVIDER: 'gemini' }, agyDir }), true)
  writeFileSync(join(agyDir, 'settings.json'), 'not json')
  assert.equal(geminiKeyMode({ env: {}, agyDir }), false)
})

test('the provider names are paged, filtered to what generates, and read with the key header', async (t) => {
  const g = await gateway(t)
  const names = await gatewayModelNames({ env: { GOOGLE_GEMINI_BASE_URL: `${g.base}/`, GEMINI_API_KEY: KEY } })
  assert.deepEqual([...names].sort(), ['gateway-only-model', 'gemini-3.8-flash', 'gemini-4-neon'])
  assert.deepEqual(g.requests.map((r) => [r.path, r.key, r.token]), [['/v1beta/models', KEY, null], ['/v1beta/models', KEY, 'more']])
  assert.equal(served(names, 'gemini-4-neon-high'), true)
  assert.equal(served(names, 'gemini-3.8-flash'), true)
  assert.equal(served(names, 'built-in-only-high'), false)
})

test('gateway errors carry neither the key nor the address', async (t) => {
  const g = await gateway(t)
  await assert.rejects(gatewayModelNames({ env: { GOOGLE_GEMINI_BASE_URL: g.base, GEMINI_API_KEY: 'wrong-key' } }), (err) => {
    assert.match(err.message, /HTTP 401/)
    assert.ok(!err.message.includes('wrong-key') && !err.message.includes(g.base))
    return true
  })
  await assert.rejects(gatewayModelNames({ env: { GOOGLE_GEMINI_BASE_URL: 'http://127.0.0.1:1', GEMINI_API_KEY: KEY } }), (err) => {
    assert.match(err.message, /model list failed/)
    assert.ok(!err.message.includes('127.0.0.1'))
    return true
  })
  await assert.rejects(gatewayModelNames({ env: {} }), /GEMINI_API_KEY is not set/)
})

test('redactLog removes the key from log lines', () => {
  const lines = []
  redactLog((m) => lines.push(m), { GEMINI_API_KEY: KEY })(`agy acp stderr: bad ${KEY} twice ${KEY}`)
  assert.deepEqual(lines, ['agy acp stderr: bad *** twice ***'])
})

async function fakeAgy(t) {
  const home = mkdtempSync(join(tmpdir(), 'agy-key-'))
  mkdirSync(join(home, 'agy'), { recursive: true })
  writeFileSync(join(home, 'calls.jsonl'), '')
  const bin = join(home, 'fake-agy')
  writeFileSync(bin, `#!/bin/sh\nexec '${process.execPath}' '${FAKE}' '${home}' "$@"\n`)
  chmodSync(bin, 0o700)
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const calls = () => readFileSync(join(home, 'calls.jsonl'), 'utf8').split('\n').filter(Boolean).map(JSON.parse)
  return { home, bin, calls }
}

test('the ACP client authenticates with the API key method only when the provider is set and agy offers it', async (t) => {
  const f = await fakeAgy(t)
  const keyed = new AgyAcpClient({ bin: f.bin, authMethod: 'gemini-api-key' })
  await keyed.ensureStarted()
  await keyed.stop()
  const plain = new AgyAcpClient({ bin: f.bin })
  await plain.ensureStarted()
  await plain.stop()
  assert.deepEqual(f.calls().filter((c) => c.method).map((c) => [c.method, c.params?.methodId]), [
    ['initialize', undefined], ['authenticate', 'gemini-api-key'], ['initialize', undefined]])
})

test('in API key mode the runtime lists the agy models the provider serves and skips quota windows', async (t) => {
  const g = await gateway(t)
  const f = await fakeAgy(t)
  const node = await startFakeNode(t, { features: ['usage_windows'] })
  const logs = []
  const runtime = createAgyRuntime({
    home: f.home, agyDir: join(f.home, 'agy'), agyBin: f.bin, socketPath: node.path, usageWindowsEveryMs: 20,
    env: { ...process.env, PERSONA_AGY_MODEL_PROVIDER: 'gemini', GOOGLE_GEMINI_BASE_URL: g.base, GEMINI_API_KEY: KEY },
    log: (m) => logs.push(m),
  })
  t.after(() => runtime.stop())
  runtime.start()
  await node.ready
  await until('the provider models', () => node.last('runtime.launchers')?.launchers[0].models.length === 3)
  const models = node.last('runtime.launchers').launchers[0].models
  assert.deepEqual(models.map((m) => m.id), ['gemini-4-neon-high', 'gemini-4-neon-low', 'gemini-3.8-flash-medium'], 'agy ids the provider serves, not the built-in catalog')
  await new Promise((resolve) => setTimeout(resolve, 120))
  assert.equal(node.last('usage.windows'), undefined)
  const starts = f.calls().filter((c) => c.argv)
  assert.deepEqual(starts.map((c) => c.argv), [['--settings', '{"modelProvider":"gemini"}', 'models']], 'only agy models, with the provider setting')
  assert.equal(f.calls().filter((c) => c.method).length, 0, 'no agy acp process is needed for quota')
  assert.equal(logs.filter((l) => l.includes('usage windows')).length, 1, 'the missing quota is logged once')
  assert.ok(!logs.some((l) => /model discovery error/.test(l)), logs.join('\n'))
  assert.ok(!logs.join('\n').includes(KEY))
})

test('gatewayModelNames routes HTTP and HTTPS requests through HTTP(S)_PROXY and honors NO_PROXY', async (t) => {
  const g = await gateway(t)
  const proxied = []
  const connects = []
  const proxy = createServer((req, res) => {
    proxied.push({ method: req.method, url: req.url, key: req.headers['x-goog-api-key'] })
    const target = new URL(req.url)
    const up = new URL(target.pathname + target.search, g.base)
    fetch(up, { headers: { 'x-goog-api-key': req.headers['x-goog-api-key'] || '' } }).then(async (r) => {
      res.writeHead(r.status, { 'content-type': r.headers.get('content-type') || 'application/json' })
      res.end(await r.text())
    }, (err) => res.writeHead(502).end(String(err)))
  })
  proxy.on('connect', (req, socket) => {
    connects.push(req.url)
    socket.end('HTTP/1.1 502 Bad Gateway\r\n\r\n')
  })
  await new Promise((resolve) => proxy.listen(0, '127.0.0.1', resolve))
  t.after(() => proxy.close())
  const proxyBase = `http://127.0.0.1:${proxy.address().port}`

  // HTTP gateway traffic goes through HTTP_PROXY when target host is not in NO_PROXY.
  const names = await gatewayModelNames({
    env: {
      GOOGLE_GEMINI_BASE_URL: 'http://gateway.example.test',
      GEMINI_API_KEY: KEY,
      HTTP_PROXY: proxyBase,
      NO_PROXY: 'localhost,127.0.0.1,::1',
    },
  })
  assert.deepEqual([...names].sort(), ['gateway-only-model', 'gemini-3.8-flash', 'gemini-4-neon'])
  assert.equal(proxied.length, 2)
  assert.equal(proxied[0].url, 'http://gateway.example.test/v1beta/models?pageSize=1000')
  assert.equal(proxied[0].key, KEY)

  // HTTPS gateway traffic opens an HTTP CONNECT tunnel to HTTPS_PROXY and redacts key/host on proxy failure.
  await assert.rejects(gatewayModelNames({
    env: {
      GOOGLE_GEMINI_BASE_URL: 'https://gateway.example.test',
      GEMINI_API_KEY: KEY,
      HTTPS_PROXY: proxyBase,
      NO_PROXY: 'localhost,127.0.0.1,::1',
    },
  }), (err) => {
    assert.match(err.message, /model list failed/)
    assert.ok(!err.message.includes(KEY) && !err.message.includes('gateway.example.test') && !err.message.includes(proxyBase))
    return true
  })
  assert.deepEqual(connects, ['gateway.example.test:443'])

  // NO_PROXY bypasses HTTP_PROXY and reaches the direct loopback gateway without touching the proxy.
  const before = proxied.length
  const direct = await gatewayModelNames({
    env: {
      GOOGLE_GEMINI_BASE_URL: g.base,
      GEMINI_API_KEY: KEY,
      HTTP_PROXY: proxyBase,
      NO_PROXY: 'localhost,127.0.0.1,::1',
    },
  })
  assert.deepEqual([...direct].sort(), ['gateway-only-model', 'gemini-3.8-flash', 'gemini-4-neon'])
  assert.equal(proxied.length, before, 'loopback target in NO_PROXY must not hit HTTP_PROXY')
})


test('ALL_PROXY accepts socks5h and preserves protocol-specific proxy precedence', () => {
  for (const target of ['http://gateway.example.test', 'https://gateway.example.test']) {
    const url = new URL(target)
    for (const key of ['ALL_PROXY', 'all_proxy']) {
      const proxy = proxyUrlFor(url, { [key]: 'socks5h://user:pass@127.0.0.1:1080' })
      assert.equal(proxy.protocol, 'socks5h:')
      assert.equal(proxy.hostname, '127.0.0.1')
      assert.equal(proxy.port, '1080')
      assert.equal(proxy.username, 'user')
      assert.equal(proxy.password, 'pass')
    }
    for (const protocol of ['http', 'https', 'socks5', 'socks5h']) {
      assert.equal(proxyUrlFor(url, { ALL_PROXY: `${protocol}://127.0.0.1:1080` }).protocol, `${protocol}:`)
    }
    const specific = url.protocol === 'https:' ? 'https_proxy' : 'http_proxy'
    assert.equal(proxyUrlFor(url, { [specific]: 'http://127.0.0.1:8080', ALL_PROXY: 'socks5h://127.0.0.1:1080' }).port, '8080')
    assert.equal(proxyUrlFor(url, { all_proxy: 'socks5h://127.0.0.1:1081', ALL_PROXY: 'socks5h://127.0.0.1:1080' }).port, '1081')
    assert.equal(proxyUrlFor(url, { ALL_PROXY: 'socks4://127.0.0.1:1080' }), null)
    assert.equal(proxyUrlFor(url, { ALL_PROXY: 'http://[' }), null)
  }
})

test('ALL_PROXY honors no_proxy hostnames, ports, wildcards and IP ranges', () => {
  for (const [target, bypass, matches] of [
    ['https://gateway.example.test', '*', true],
    ['https://gateway.example.test', '.example.test', true],
    ['https://gateway.example.test', '*.example.test', true],
    ['https://gateway.example.test', 'GATEWAY.EXAMPLE.TEST:443', true],
    ['https://gateway.example.test', 'gateway.example.test:80', false],
    ['https://gateway.example.test', 'other.example.test', false],
    ['http://127.0.0.1:8080', '127.0.0.0/8', true],
    ['http://127.0.0.1:8080', '127.0.0.1:8081', false],
    ['https://[::1]', '[::1]:443', true],
    ['https://[2001:db8::1]', '2001:db8::/32', true],
  ]) {
    for (const key of ['no_proxy', 'NO_PROXY']) {
      assert.equal(proxyUrlFor(new URL(target), { ALL_PROXY: 'socks5h://127.0.0.1:1080', [key]: bypass }) === null, matches, `${target}: ${key}=${bypass}`)
    }
  }
})

// A loopback SOCKS server hands each accepted tunnel to a local HTTP server without destination DNS or networking.
async function socksGateway(t, { authenticated = false, tls = false, stalled = false } = {}) {
  const greetings = [], credentials = [], connects = [], requests = [], sockets = new Set()
  const http = createServer((req, res) => {
    requests.push({ path: req.url, key: req.headers['x-goog-api-key'] })
    res.end(JSON.stringify({ models: [{ name: 'models/gemini-test', supportedGenerationMethods: ['generateContent'] }] }))
  })
  let helloResolve, closeResolve
  const clientHello = new Promise(resolve => { helloResolve = resolve })
  const closed = new Promise(resolve => { closeResolve = resolve })
  const server = createSocksServer(socket => {
    sockets.add(socket)
    socket.on('close', () => { sockets.delete(socket); closeResolve() })
    socket.on('error', () => {})
    let buffer = Buffer.alloc(0), stage = 'greeting'
    const onData = chunk => {
      buffer = Buffer.concat([buffer, chunk])
      if (stage === 'greeting') {
        if (buffer.length < 3) return
        greetings.push([...buffer.subarray(0, 3)])
        buffer = buffer.subarray(3)
        if (stalled) { helloResolve(); return }
        stage = authenticated ? 'auth' : 'connect'
        socket.write(Buffer.from([5]))
        setImmediate(() => socket.write(Buffer.from([authenticated ? 2 : 0])))
      }
      if (stage === 'auth') {
        if (buffer.length < 2 || buffer.length < 3 + buffer[1]) return
        const userLength = buffer[1], passLength = buffer[2 + userLength], length = 3 + userLength + passLength
        if (buffer.length < length) return
        assert.equal(buffer[0], 1)
        credentials.push([buffer.subarray(2, 2 + userLength).toString(), buffer.subarray(3 + userLength, length).toString()])
        buffer = buffer.subarray(length)
        stage = 'connect'
        socket.write(Buffer.from([1]))
        setImmediate(() => socket.write(Buffer.from([0])))
      }
      if (stage !== 'connect' || buffer.length < 5) return
      const type = buffer[3], offset = type === 3 ? 5 : 4
      const length = type === 1 ? 4 : type === 4 ? 16 : buffer[4]
      if (buffer.length < offset + length + 2) return
      assert.deepEqual([...buffer.subarray(0, 3)], [5, 1, 0])
      connects.push({ type, address: buffer.subarray(offset, offset + length).toString(type === 3 ? 'utf8' : 'hex'), port: buffer.readUInt16BE(offset + length) })
      socket.removeListener('data', onData)
      socket.pause()
      socket.write(Buffer.from([5, 0, 0, 1]))
      setImmediate(() => {
        socket.write(Buffer.from([127, 0, 0, 1, 0, 0]))
        if (tls) {
          socket.once('data', chunk => { helloResolve(chunk); socket.destroy() })
        } else {
          http.emit('connection', socket)
        }
        socket.resume()
      })
    }
    socket.on('data', onData)
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  t.after(() => { for (const socket of sockets) socket.destroy(); server.close() })
  return { base: `socks5h://${authenticated ? 'user%20name:pass%3Aword@' : ''}127.0.0.1:${server.address().port}`, greetings, credentials, connects, requests, clientHello, closed }
}

test('ALL_PROXY SOCKS tunnels handle fragmented replies, domain names, IPv4, IPv6 and credentials', async t => {
  for (const [target, type, address, authenticated] of [
    ['http://gateway.example.test:8080', 3, 'gateway.example.test', false],
    ['http://127.0.0.1:8080', 1, '7f000001', false],
    ['http://[2001:db8::1]:8080', 4, '20010db8000000000000000000000001', false],
    ['http://gateway.example.test:8080', 3, 'gateway.example.test', true],
  ]) {
    await t.test(`${target}, authenticated=${authenticated}`, async t => {
      const proxy = await socksGateway(t, { authenticated })
      const names = await gatewayModelNames({ env: { GOOGLE_GEMINI_BASE_URL: target, GEMINI_API_KEY: KEY, ALL_PROXY: type === 3 ? proxy.base : proxy.base.replace('socks5h:', 'socks5:') }, timeout: 2000 })
      assert.deepEqual([...names], ['gemini-test'])
      assert.deepEqual(proxy.greetings, [[5, 1, authenticated ? 2 : 0]])
      assert.deepEqual(proxy.credentials, authenticated ? [['user name', 'pass:word']] : [])
      assert.deepEqual(proxy.connects, [{ type, address, port: 8080 }])
      assert.deepEqual(proxy.requests, [{ path: '/v1beta/models?pageSize=1000', key: KEY }])
    })
  }
})

test('ALL_PROXY bypass reaches the direct gateway without a SOCKS connection', async t => {
  const g = await gateway(t), proxy = await socksGateway(t)
  const names = await gatewayModelNames({ env: { GOOGLE_GEMINI_BASE_URL: g.base, GEMINI_API_KEY: KEY, ALL_PROXY: proxy.base, no_proxy: '127.0.0.0/8' } })
  assert.equal(names.size, 3)
  assert.deepEqual(proxy.greetings, [])
})

test('HTTPS over SOCKS starts TLS within the tunnel and redacts failure details', { timeout: 5000 }, async t => {
  const proxy = await socksGateway(t, { tls: true })
  await assert.rejects(gatewayModelNames({ env: { GOOGLE_GEMINI_BASE_URL: 'https://gateway.example.test', GEMINI_API_KEY: KEY, ALL_PROXY: proxy.base }, timeout: 2000 }), err => {
    assert.match(err.message, /model list failed/)
    assert.ok(!err.message.includes(KEY) && !err.message.includes('gateway.example.test') && !err.message.includes(proxy.base))
    return true
  })
  assert.deepEqual(proxy.connects, [{ type: 3, address: 'gateway.example.test', port: 443 }])
  assert.equal((await proxy.clientHello)[0], 22, 'TLS handshake must use the accepted SOCKS socket')
})

test('SOCKS handshake cancellation closes the proxy socket', { timeout: 5000 }, async t => {
  const proxy = await socksGateway(t, { stalled: true })
  const controller = new AbortController()
  const pending = gatewayModelNames({ env: { GOOGLE_GEMINI_BASE_URL: 'https://gateway.example.test', GEMINI_API_KEY: KEY, ALL_PROXY: proxy.base }, signal: controller.signal, timeout: 2000 })
  await proxy.clientHello
  controller.abort()
  await assert.rejects(pending, /model list failed/)
  await proxy.closed
})

test('gatewayModelNames keeps both concrete model name and baseModelId and skips blank ids', async () => {
  const fetchImpl = async () => ({
    ok: true,
    status: 200,
    json: async () => ({
      models: [
        {
          name: 'models/gemini-2.5-pro-preview-05-06',
          baseModelId: 'gemini-2.5-pro',
          supportedGenerationMethods: ['generateContent', 'countTokens'],
        },
        {
          name: 'models/gemini-2.5-flash-001',
          baseModelId: '   ',
          supportedGenerationMethods: ['streamGenerateContent'],
        },
        {
          name: 'models/text-embedding-004',
          baseModelId: 'text-embedding',
          supportedGenerationMethods: ['embedContent'],
        },
      ],
    }),
  })
  const names = await gatewayModelNames({
    env: { GOOGLE_GEMINI_BASE_URL: 'https://gateway.example.test', GEMINI_API_KEY: KEY },
    fetchImpl,
  })
  assert.deepEqual(
    [...names].sort(),
    ['gemini-2.5-flash-001', 'gemini-2.5-pro', 'gemini-2.5-pro-preview-05-06'],
  )
  assert.equal(served(names, 'gemini-2.5-pro-preview-05-06'), true)
  assert.equal(served(names, 'gemini-2.5-pro-preview-05-06-high'), true)
  assert.equal(served(names, 'gemini-2.5-pro-high'), true)
  assert.equal(served(names, 'gemini-2.5-flash-001'), true)
  assert.equal(served(names, 'text-embedding-004'), false)
})

test('proxyUrlFor ignores whitespace-only env vars when falling back to uppercase or ALL_PROXY', () => {
  const httpsUrl = new URL('https://gateway.example.test')
  const httpUrl = new URL('http://gateway.example.test')

  assert.equal(
    proxyUrlFor(httpsUrl, { https_proxy: '   ', HTTPS_PROXY: 'http://127.0.0.1:8080' })?.port,
    '8080',
  )
  assert.equal(
    proxyUrlFor(httpsUrl, { https_proxy: '  ', HTTPS_PROXY: '\t', all_proxy: '  ', ALL_PROXY: 'socks5h://127.0.0.1:1080' })?.protocol,
    'socks5h:',
  )
  assert.equal(
    proxyUrlFor(httpUrl, { http_proxy: '   ', HTTP_PROXY: 'http://127.0.0.1:8081' })?.port,
    '8081',
  )
  assert.equal(
    proxyUrlFor(httpsUrl, { HTTPS_PROXY: 'http://127.0.0.1:8080', no_proxy: '   ', NO_PROXY: 'gateway.example.test' }),
    null,
  )
})
