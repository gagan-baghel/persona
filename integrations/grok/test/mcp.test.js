import { test } from 'node:test'
import assert from 'node:assert/strict'
import { request } from 'node:http'
import { createMcpProxy } from '../lib/mcp.js'

test('stop() during startup rejects pending forSession() instead of hanging or crashing', async (t) => {
  const proxy = createMcpProxy({ tools: () => [], call: () => ({ content: [] }) })
  t.after(() => proxy.stop())
  const pending = proxy.forSession({ id: 'grok-chat-race-1' })
  proxy.stop()

  let timer
  const outcome = await Promise.race([
    pending.then(
      (value) => ({ status: 'fulfilled', value }),
      (reason) => ({ status: 'rejected', reason }),
    ),
    new Promise((_, reject) => {
      timer = setTimeout(() => reject(new Error('forSession hung after stop()')), 1000)
      timer.unref?.()
    }),
  ]).finally(() => clearTimeout(timer))

  assert.equal(outcome.status, 'rejected')
  assert.match(outcome.reason?.message ?? '', /MCP proxy closed/)
})

test('forSession() after stop() rejects cleanly on both cold and previously started proxies', async (t) => {
  // Cold proxy: stop() before any forSession() must prevent binding a new listener.
  const cold = createMcpProxy({ tools: () => [], call: () => ({ content: [] }) })
  t.after(() => cold.stop())
  cold.stop()
  await assert.rejects(() => cold.forSession({ id: 'grok-chat-cold' }), /MCP proxy closed/)

  // Warm proxy: stop() racing the microtask after await starting must reject cleanly, not throw TypeError.
  const warm = createMcpProxy({ tools: () => [], call: () => ({ content: [] }) })
  t.after(() => warm.stop())
  await warm.forSession({ id: 'grok-chat-warm-1' })
  const racing = warm.forSession({ id: 'grok-chat-warm-2' })
  warm.stop()
  await assert.rejects(racing, /MCP proxy closed/)
  await assert.rejects(() => warm.forSession({ id: 'grok-chat-warm-3' }), /MCP proxy closed/)
})

test('releasing a session while its HTTP request body is pending prevents tool execution', async (t) => {
  let calls = 0
  const proxy = createMcpProxy({
    tools: () => [],
    call: () => {
      calls++
      return { content: [] }
    },
  })
  t.after(() => proxy.stop())

  const session = { id: 'grok-chat-revoked' }
  const [server] = await proxy.forSession(session)
  const auth = server.headers.find((h) => h.name === 'Authorization')?.value
  const body = JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name: 'probe', arguments: {} } })

  const status = await new Promise((resolve, reject) => {
    const req = request(server.url, {
      method: 'POST',
      timeout: 2000,
      headers: {
        Authorization: auth,
        'Content-Type': 'application/json',
        'Content-Length': Buffer.byteLength(body),
        Expect: '100-continue',
      },
    })
    t.after(() => req.destroy())
    req.on('error', reject)
    req.on('timeout', () => req.destroy(new Error('pending request timed out')))
    req.on('continue', () => {
      proxy.release(session)
      req.end(body)
    })
    req.on('response', (res) => {
      res.resume()
      res.on('end', () => resolve(res.statusCode))
    })
    req.flushHeaders()
  })

  assert.equal(status, 404)
  assert.equal(calls, 0)
})
