import assert from 'node:assert/strict'
import { appendFileSync, chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createAgyRuntime } from '../lib/runtime.js'

const FAKE_ACP = `
import { appendFileSync, existsSync } from 'node:fs'
import { join } from 'node:path'
import { createInterface } from 'node:readline'

const home = process.argv[2]
const recordFile = join(home, 'events.jsonl')
const record = (ev) => appendFileSync(recordFile, JSON.stringify(ev) + '\\n')
const send = (obj) => process.stdout.write(JSON.stringify(obj) + '\\n')

if (process.argv.includes('models')) {
  console.log('test-model\\tTest Model')
  process.exit(0)
}

createInterface({ input: process.stdin }).on('line', (line) => {
  const msg = JSON.parse(line)
  record({ method: msg.method, id: msg.id })
  if (msg.method === 'initialize') {
    const authMethods = existsSync(join(home, 'advertise-oauth')) ? [{ id: 'oauth-personal' }] : []
    send({
      jsonrpc: '2.0',
      id: msg.id,
      result: {
        protocolVersion: 1,
        agentInfo: { name: 'agy', version: '1.5.32' },
        agentCapabilities: { sessionCapabilities: { resume: {}, load: {}, list: {}, close: {} } },
        authMethods,
      },
    })
    return
  }
  if (msg.method === 'authenticate') {
    send({
      jsonrpc: '2.0',
      id: msg.id,
      error: { code: -32000, message: 'silent sign-in failed', data: { private: 'secret-token-leak', path: '/tmp/private-token' } },
    })
    return
  }
  if (msg.method === 'session/resume') {
    send({
      jsonrpc: '2.0',
      id: msg.id,
      error: { code: -32000, message: 'Authentication required', data: { private: 'secret-provider-payload', token: 'tok-xyz' } },
    })
    return
  }
  if (msg.method === 'session/prompt') {
    send({ jsonrpc: '2.0', id: msg.id, result: { stopReason: 'end_turn' } })
    return
  }
  send({ jsonrpc: '2.0', id: msg.id, result: {} })
})
`

async function setupFixture(t, { advertiseOAuth = false } = {}) {
  const root = mkdtempSync(join(tmpdir(), 'persona-agy-auth-'))
  const home = join(root, 'home')
  const agyDir = join(home, '.gemini', 'antigravity-cli')
  const convId = '11111111-2222-3333-4444-555555555555'
  mkdirSync(join(agyDir, 'brain', convId), { recursive: true })
  mkdirSync(join(agyDir, 'conversations'), { recursive: true })
  writeFileSync(join(agyDir, 'conversations', `${convId}.db`), 'stub')
  if (advertiseOAuth) writeFileSync(join(home, 'advertise-oauth'), '1')

  const scriptPath = join(root, 'fake-acp.mjs')
  const binPath = join(root, 'agy')
  writeFileSync(scriptPath, FAKE_ACP)
  writeFileSync(binPath, `#!/bin/sh\nexec "${process.execPath}" "${scriptPath}" "${home}" "$@"\n`)
  chmodSync(binPath, 0o755)

  const node = await startFakeNode(t, { socketPath: join(root, 'runtime.sock') })
  const logs = []
  const rt = createAgyRuntime({
    socketPath: node.path,
    home,
    agyDir,
    agyBin: binPath,
    watch: false,
    log: (line) => logs.push(String(line)),
  })
  t.after(async () => {
    await rt.stop()
    rmSync(root, { recursive: true, force: true })
  })
  rt.start()
  await node.ready
  const events = () => {
    try {
      return readFileSync(join(home, 'events.jsonl'), 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)
    } catch {
      return []
    }
  }
  return { node, convId, logs, events }
}

test('session/resume -32000 Authentication required returns sanitized agy_not_logged_in with delivered=none and retryable=false', async (t) => {
  const { node, convId, events } = await setupFixture(t, { advertiseOAuth: false })
  let caught
  try {
    await node.peer.call('session.send', {
      session_id: `agy-${convId}`,
      text: 'hello direction',
      client_msg_id: 'msg-33481-a',
      assistant: true,
    })
  } catch (err) {
    caught = err
  }
  assert.ok(caught, 'expected session.send to reject on session/resume auth refusal')
  assert.equal(caught.code, 'agy_not_logged_in')
  assert.match(caught.message, /Authentication required/)
  assert.deepEqual(caught.data, { delivered: 'none', retryable: false })
  assert.ok(!JSON.stringify(caught).includes('secret-provider-payload'), 'raw provider data must not cross wire')
  assert.ok(!JSON.stringify(caught).includes('tok-xyz'), 'raw token data must not cross wire')
  assert.equal(events().filter((e) => e.method === 'session/prompt').length, 0, 'prompt must never execute')
})

test('session/resume failed native OAuth refresh also returns sanitized agy_not_logged_in with delivered=none and retryable=false', async (t) => {
  const { node, convId, events } = await setupFixture(t, { advertiseOAuth: true })
  let caught
  try {
    await node.peer.call('session.send', {
      session_id: `agy-${convId}`,
      text: 'hello direction',
      client_msg_id: 'msg-33481-b',
      assistant: true,
    })
  } catch (err) {
    caught = err
  }
  assert.ok(caught, 'expected session.send to reject when oauth-personal refresh fails')
  assert.equal(caught.code, 'agy_not_logged_in')
  assert.match(caught.message, /Authentication required/)
  assert.deepEqual(caught.data, { delivered: 'none', retryable: false })
  assert.ok(!JSON.stringify(caught).includes('secret-token-leak'), 'raw auth stderr/data must not cross wire')
  assert.ok(!JSON.stringify(caught).includes('/tmp/private-token'), 'paths must not cross wire')
  assert.equal(events().filter((e) => e.method === 'session/prompt').length, 0, 'prompt must never execute')
})
