// Real-engine busy refusal and fail-closed checks with a slow fake model.
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mkdtempSync, mkdirSync, rmSync, chmodSync, readdirSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { createServer } from 'node:http'
import { createOpencodeCompanion } from '../lib/companion.js'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { environment } from './real-acp-fixture.mjs'

const bin = process.env.OPENCODE_CONTRACT_BIN

async function slowModel(t) {
  const requests = []
  let release = null
  const server = createServer(async (req, res) => {
    if (req.url !== '/v1/chat/completions') { res.writeHead(404).end(); return }
    let text = ''
    for await (const chunk of req) text += chunk
    const body = JSON.parse(text)
    requests.push(body)
    const user = JSON.stringify(body.messages.findLast((m) => m.role === 'user')?.content ?? '')
    if (!body.stream) {
      res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ id: 'f', object: 'chat.completion', model: 'test-model', choices: [{ index: 0, message: { role: 'assistant', content: 'Title' }, finish_reason: 'stop' }], usage: { prompt_tokens: 1, completion_tokens: 1, total_tokens: 2 } }))
      return
    }
    if (/HOLD_TURN/.test(user) && body.tools?.length) { const held = Promise.withResolvers(); release = held.resolve; await held.promise }
    res.writeHead(200, { 'Content-Type': 'text/event-stream' })
    const ev = (delta, finish_reason = null) => res.write('data: ' + JSON.stringify({ id: 'f', object: 'chat.completion.chunk', model: 'test-model', choices: [{ index: 0, delta, finish_reason }] }) + '\n\n')
    ev({ role: 'assistant' }); ev({ content: 'PONG' }); ev({}, 'stop')
    res.end('data: [DONE]\n\n')
  })
  await new Promise((r) => server.listen(0, '127.0.0.1', r))
  t.after(() => { release?.(); server.closeAllConnections(); server.close() })
  return { url: `http://127.0.0.1:${server.address().port}/v1`, requests, release: () => release?.(), held: () => Boolean(release) }
}

async function setup(t, mutateEnv = (env) => env) {
  const home = mkdtempSync(join(tmpdir(), 'opencode-real-extra-'))
  const cwd = join(home, '.persona', 'assistant')
  mkdirSync(cwd, { recursive: true })
  const model = await slowModel(t)
  const env = mutateEnv(environment(home, model.url))
  const node = await startFakeNode(t, { features: ['assistant_pids', 'prefer_running'] })
  const policyDir = join(home, 'policies')
  const companion = createOpencodeCompanion({ home, bin, env, socketPath: node.path, retryMs: 20, pushDelayMs: 5, policyDir,
    log: () => {}, openDb: async () => ({ all: () => [], close() {} }),
    discoverModels: async () => [{ providerID: 'test', id: 'test-model', name: 'Test Model' }],
  })
  t.after(async () => { await companion.stop(); rmSync(home, { recursive: true, force: true }) })
  await companion.start(); await node.ready
  const sawText = (marker) => model.requests.some((r) => JSON.stringify(r.messages ?? []).includes(marker))
  return { home, cwd, model, node, companion, policyDir, sawText }
}

test('busy refusal: a policy change during a running real turn is refused and never reaches the model', { skip: !bin, timeout: 120_000 }, async (t) => {
  const f = await setup(t)
  assert.equal(f.node.hello.caps.supervision_policy, true)
  const id = (await f.node.peer.call('session.start', { cwd: f.cwd, assistant: true, supervision_instructions: 'POLICY_BUSY_A' })).session.session_id
  await f.node.peer.call('session.send', { session_id: id, text: 'HOLD_TURN reply with the word PONG', supervision_instructions: 'POLICY_BUSY_A' })
  await until('model holds the turn', () => f.model.held(), 40_000)
  await assert.rejects(f.node.peer.call('session.send', { session_id: id, text: 'MUST_NOT_RUN', supervision_instructions: 'POLICY_BUSY_B' }), (e) => e.code === 'busy')
  f.model.release()
  await until('turn settled', () => !f.companion.live.get(id).running && !f.companion.live.get(id).queued, 40_000)
  assert.equal(f.sawText('MUST_NOT_RUN'), false)
  assert.equal(f.sawText('POLICY_BUSY_B'), false)
  assert.equal(f.companion.live.get(id).policy, 'POLICY_BUSY_A')
})

test('fail-closed: an unwritable policy store refuses the change and sends nothing', { skip: !bin || process.getuid?.() === 0, timeout: 120_000 }, async (t) => {
  const f = await setup(t)
  const id = (await f.node.peer.call('session.start', { cwd: f.cwd, assistant: true, supervision_instructions: 'POLICY_FC_A' })).session.session_id
  chmodSync(f.policyDir, 0o500)
  try {
    await assert.rejects(f.node.peer.call('session.send', { session_id: id, text: 'FAILCLOSED_TEXT', supervision_instructions: 'POLICY_FC_B' }), (e) => e.code === 'assistant_supervision_runtime')
  } finally { chmodSync(f.policyDir, 0o700) }
  assert.equal(f.sawText('FAILCLOSED_TEXT'), false)
  assert.equal(f.companion.live.get(id).policy, 'POLICY_FC_A')
})

test('fail-closed at startup: a broken inherited config advertises no capability and refuses policy sessions', { skip: !bin, timeout: 120_000 }, async (t) => {
  const f = await setup(t, (env) => ({ ...env, OPENCODE_CONFIG_CONTENT: JSON.stringify({ ...JSON.parse(env.OPENCODE_CONFIG_CONTENT), instructions: 'not-an-array' }) }))
  assert.equal(f.node.hello.caps.supervision_policy, undefined)
  await assert.rejects(f.node.peer.call('session.start', { cwd: f.cwd, assistant: true, supervision_instructions: 'POLICY_X' }), (e) => e.code === 'assistant_supervision_runtime')
  assert.equal(f.model.requests.length, 0)
  assert.deepEqual(readdirSync(f.home).includes('policies') ? readdirSync(f.policyDir) : [], [])
})

test('a changed or cleared policy replaces the old one at system level', { skip: !bin, timeout: 180_000 }, async (t) => {
  const f = await setup(t)
  const systemFor = (marker) => {
    const request = f.model.requests.findLast((r) => r.tools?.length && JSON.stringify(r.messages ?? []).includes(marker))
    assert.ok(request, `the engine must reach the model for ${marker}`)
    return {
      system: JSON.stringify(request.messages.filter((m) => m.role === 'system' || m.role === 'developer')),
      users: JSON.stringify(request.messages.filter((m) => m.role === 'user')),
    }
  }
  const turn = async (id, text, policy) => {
    await f.node.peer.call('session.send', { session_id: id, text, supervision_instructions: policy })
    await until('turn settled', () => !f.companion.live.get(id).running && !f.companion.live.get(id).queued, 40_000)
    assert.equal(f.companion.live.get(id).turnError, '')
  }
  const id = (await f.node.peer.call('session.start', { cwd: f.cwd, assistant: true, supervision_instructions: 'POLICY_SWAP_A' })).session.session_id
  await turn(id, 'SWAP_TURN_ONE reply with the word PONG', 'POLICY_SWAP_A')
  assert.ok(systemFor('SWAP_TURN_ONE').system.includes('POLICY_SWAP_A'))
  await turn(id, 'SWAP_TURN_TWO reply with the word PONG', 'POLICY_SWAP_B')
  const changed = systemFor('SWAP_TURN_TWO')
  assert.ok(changed.system.includes('POLICY_SWAP_B'), 'the new policy is at system level')
  assert.equal(changed.system.includes('POLICY_SWAP_A'), false, 'the old policy is gone from the system prompt')
  assert.equal(changed.users.includes('POLICY_SWAP'), false, 'no policy text arrives as a user-role message')
  await turn(id, 'SWAP_TURN_THREE reply with the word PONG', '')
  const cleared = systemFor('SWAP_TURN_THREE')
  assert.equal(cleared.system.includes('POLICY_SWAP'), false, 'a cleared policy leaves the system prompt')
  assert.equal(cleared.users.includes('POLICY_SWAP'), false)
})
