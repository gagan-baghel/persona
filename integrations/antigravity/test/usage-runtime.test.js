import assert from 'node:assert/strict'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, utimesSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createAgyRuntime } from '../lib/runtime.js'

const FAKE = fileURLToPath(new URL('./fake-acp-usage.mjs', import.meta.url))

async function fixture(t, features, extraOptions = { usageWindowsEveryMs: 20 }) {
  const home = mkdtempSync(join(tmpdir(), 'agy-usage-'))
  const agyDir = join(home, 'agy')
  mkdirSync(agyDir, { recursive: true })
  const quotaFile = join(home, 'quota.json')
  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.75, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  writeFileSync(join(home, 'native-calls.jsonl'), '')
  writeFileSync(join(home, 'acp-starts.jsonl'), '')
  const binary = join(home, 'fake-agy')
  writeFileSync(binary, `#!/bin/sh\nexec '${process.execPath}' '${FAKE}' '${home}' "$@"\n`)
  chmodSync(binary, 0o700)
  const node = await startFakeNode(t, { features })
  const logs = []
  const runtime = createAgyRuntime({ home, agyDir, agyBin: binary, personadBin: '/missing', socketPath: node.path, log: (line) => logs.push(line), ...extraOptions })
  t.after(async () => { await runtime.stop(); rmSync(home, { recursive: true, force: true }) })
  runtime.start()
  await node.ready
  const calls = () => readFileSync(join(home, 'native-calls.jsonl'), 'utf8').split('\n').filter(Boolean).map(JSON.parse)
  const starts = () => readFileSync(join(home, 'acp-starts.jsonl'), 'utf8').split('\n').filter(Boolean).map((line) => JSON.parse(line).pid)
  return { home, node, runtime, quotaFile, calls, starts, logs }
}

const NATIVE_ID = 'a12624d1-e812-408f-8f85-d52a2e0844a1'

function writeNativeTranscript(home, updatedAt = new Date()) {
  const logs = join(home, 'agy', 'brain', NATIVE_ID, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const transcript = join(logs, 'transcript_full.jsonl')
  writeFileSync(transcript, JSON.stringify({ step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', content: 'Terminal prompt' }) + '\n')
  utimesSync(transcript, updatedAt, updatedAt)
}

function refreshOnHubReconnect(node) {
  const lists = node.all('runtime.sessions').length
  node.setHub(false)
  node.setHub(true)
  return until('session list after reconnect', () => node.all('runtime.sessions')[lists])
}

async function waitForWorkerExit(pid) {
  assert.ok(pid)
  await until('idle ACP worker exits', () => {
    try { process.kill(pid, 0); return false } catch (error) { assert.equal(error.code, 'ESRCH'); return true }
  })
}

test('agy polls native quota summaries and publishes normalized usage windows', async (t) => {
  const { node, runtime, quotaFile, calls } = await fixture(t, ['usage_windows'])
  const params = await until('first usage window report', () => node.last('usage.windows'))
  assert.equal(params.provider, 'agy')
  assert.equal(params.name, 'Antigravity')
  assert.ok(Number.isFinite(Date.parse(params.sampled_at)))
  assert.deepEqual(params.windows, [{ label: '5h', window_minutes: 300, used_percent: 25, resets_at: '2099-01-01T00:00:00.000Z' }])
  assert.equal(calls()[0].method, 'RetrieveUserQuotaSummary')
  assert.deepEqual(calls()[0].params, { request: { forceRefresh: false } })

  writeFileSync(quotaFile, JSON.stringify({ buckets: [] }))
  await until('empty native snapshot clears the account', () => node.last('usage.windows')?.windows?.length === 0)
  const count = calls().length
  await runtime.stop()
  await new Promise((resolve) => setTimeout(resolve, 60))
  assert.equal(calls().length, count, 'a stopped runtime does not poll again')
})

test('agy does not start a native quota reader against an older node', async (t) => {
  const { node, calls } = await fixture(t, [])
  await new Promise((resolve) => setTimeout(resolve, 80))
  assert.equal(node.last('usage.windows'), undefined)
  assert.deepEqual(calls(), [])
})

test('recent terminal activity samples quota on demand and the quota-only worker retires', async (t) => {
  const { home, node, quotaFile, calls, starts } = await fixture(t, ['usage_windows'], { sharedAcpIdleMs: 250 })
  await until('initial empty session list', () => node.last('runtime.sessions'))
  writeFileSync(join(home, 'user-status.json'), JSON.stringify({
    userStatus: { email: 'me@example.com', userTier: { name: 'Google AI Pro' } },
  }))
  writeNativeTranscript(home)

  const list = await refreshOnHubReconnect(node)
  assert.equal(list.sessions[0].session_id, `agy-${NATIVE_ID}`)
  const report = await until('quota from terminal activity', () => node.last('usage.windows'))
  assert.equal(report.windows[0].used_percent, 25)
  assert.equal(report.name, 'Google AI Pro')
  assert.equal(report.account_label, 'me@example.com')
  assert.equal(report.plan, 'Google AI Pro')
  const [pid] = starts()
  assert.deepEqual(calls(), [
    { method: 'RetrieveUserQuotaSummary', params: { request: { forceRefresh: false } }, worker: pid },
    { method: 'GetUserStatus', params: { metadata: {} }, worker: pid },
  ])
  await waitForWorkerExit(pid)

  const reports = node.all('usage.windows').length
  await refreshOnHubReconnect(node)
  assert.deepEqual(node.all('usage.windows').slice(reports), [report], 'the reconnect replays the fresh sample')
  assert.deepEqual(starts(), [pid])

  const now = Date.now.bind(Date)
  let advanceMs = 6 * 60_000
  t.mock.method(Date, 'now', () => now() + advanceMs)
  writeFileSync(quotaFile, JSON.stringify({ buckets: [] }))
  await refreshOnHubReconnect(node)
  assert.equal(starts().length, 1, 'quota remains fresh at 6m without cold-booting sharedAcp')

  advanceMs = 16 * 60_000
  await refreshOnHubReconnect(node)
  await until('stale quota is sampled again', () => node.last('usage.windows')?.windows?.length === 0)
  assert.equal(starts().length, 2)
  await waitForWorkerExit(starts()[1])
})

test('an idle runtime with old terminal history starts no ACP worker for quota', async (t) => {
  const { home, node, runtime, calls, starts } = await fixture(t, ['usage_windows'], {})
  await until('initial empty session list', () => node.last('runtime.sessions'))
  writeNativeTranscript(home, new Date(Date.now() - 60 * 60_000))

  const list = await refreshOnHubReconnect(node)
  assert.equal(list.sessions[0].session_id, `agy-${NATIVE_ID}`)
  assert.equal(runtime.idle(), true)
  assert.deepEqual(starts(), [])
  assert.deepEqual(calls(), [])
  assert.equal(node.last('usage.windows'), undefined)
})

test('terminal activity backs off after a failed quota read', async (t) => {
  const { home, node, runtime, quotaFile, logs, calls, starts } = await fixture(t, ['usage_windows'], { sharedAcpIdleMs: 250 })
  await until('initial empty session list', () => node.last('runtime.sessions'))
  writeFileSync(quotaFile, JSON.stringify({ buckets: true }))
  // Recent terminal activity that has settled: a running one starts no worker at all (the test below).
  writeNativeTranscript(home)

  const list = await refreshOnHubReconnect(node)
  assert.equal(list.sessions[0].session_id, `agy-${NATIVE_ID}`)
  await until('quota read failed', () => logs.some((line) => line.includes('quota bucket collections must be arrays')))
  const [pid] = starts()
  await waitForWorkerExit(pid)
  await refreshOnHubReconnect(node)
  assert.equal(runtime.idle(), true)
  assert.deepEqual(starts(), [pid])
  assert.deepEqual(calls().map(({ method }) => method), ['RetrieveUserQuotaSummary', 'GetUserStatus'])
  assert.equal(node.last('usage.windows'), undefined)
})

test('default runtime never spawns an idle ACP process for quota and samples from live workers without keeping them awake', async (t) => {
  const { home, node, quotaFile, calls, starts } = await fixture(t, ['usage_windows', 'assistant_pids'], {
    sharedAcpIdleMs: 250, assistantAcpIdleMs: 250,
  })
  await new Promise((resolve) => setTimeout(resolve, 120))
  assert.deepEqual(starts(), [], 'idle startup spawns no agy acp process')
  assert.deepEqual(calls(), [])
  assert.equal(node.last('usage.windows'), undefined)

  const { session } = await node.peer.call('session.start', { cwd: home })
  await until('session open samples quota from shared worker', () => node.last('usage.windows')?.windows?.[0]?.used_percent === 25)
  assert.equal(starts().length, 1)
  const sharedPid = starts()[0]
  assert.equal(calls().at(-1)?.worker, sharedPid)

  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.5, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  await node.peer.call('session.send', { session_id: session.session_id, text: 'run turn' })
  await until('turn completion refreshes quota from shared worker', () => node.last('usage.windows')?.windows?.[0]?.used_percent === 50)

  await until('shared worker still retires after idle window', () => {
    try { process.kill(sharedPid, 0); return false } catch (error) { assert.equal(error.code, 'ESRCH'); return true }
  })

  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.2, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  await node.peer.call('session.start', { cwd: home, assistant: true })
  await until('assistant session samples quota from its own worker without spawning shared worker', () => node.last('usage.windows')?.windows?.[0]?.used_percent === 80)
  assert.equal(starts().length, 2)
  const assistantPid = starts()[1]
  assert.equal(calls().at(-1)?.worker, assistantPid)
  await until('assistant worker also retires after idle window', () => {
    try { process.kill(assistantPid, 0); return false } catch (error) { assert.equal(error.code, 'ESRCH'); return true }
  })
})

test('agy enriches usage windows with signed-in account name and plan from GetUserStatus and falls back on errors', async (t) => {
  const { home, node, quotaFile, calls, starts } = await fixture(t, ['usage_windows', 'assistant_pids'], {
    sharedAcpIdleMs: 250, assistantAcpIdleMs: 250,
  })
  const statusFile = join(home, 'user-status.json')
  writeFileSync(statusFile, JSON.stringify({
    userStatus: {
      name: 'Alice Example',
      email: 'alice@example.com',
      planStatus: { planInfo: { teamsTier: 'TEAMS_TIER_PRO', planName: 'Pro' } },
      userTier: { id: 'g1-ultra-tier', name: 'Google AI Ultra' },
    },
  }))

  const { session } = await node.peer.call('session.start', { cwd: home })
  const first = await until('session open publishes account name and plan', () => {
    const report = node.last('usage.windows')
    return report?.name === 'Google AI Ultra' && report.account_label === 'alice@example.com' ? report : undefined
  })
  assert.equal(first.provider, 'agy')
  assert.equal(first.plan, 'Google AI Ultra')
  assert.equal(first.windows[0].used_percent, 25)
  assert.equal(starts().length, 1)
  const sharedPid = starts()[0]
  const statusCall = calls().find((c) => c.method === 'GetUserStatus')
  assert.ok(statusCall, 'expected GetUserStatus call on live worker')
  assert.deepEqual(statusCall.params, { metadata: {} })
  assert.equal(statusCall.worker, sharedPid)

  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.4, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  writeFileSync(statusFile, JSON.stringify({ httpStatus: 500, message: 'status temporarily unavailable' }))
  await node.peer.call('session.send', { session_id: session.session_id, text: 'fallback turn' })
  const degraded = await until('GetUserStatus failure still publishes quota with Antigravity fallback', () => {
    const report = node.last('usage.windows')
    return report?.windows?.[0]?.used_percent === 60 ? report : undefined
  })
  assert.equal(degraded.name, 'Antigravity')
  assert.equal('plan' in degraded, false)

  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.3, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  writeFileSync(statusFile, JSON.stringify({
    userStatus: {
      email: `${'b'.repeat(140)}@example.com`,
      userTier: { name: 'Google AI Pro' },
    },
  }))
  await node.peer.call('session.send', { session_id: session.session_id, text: 'switched account turn' })
  const switched = await until('updated GetUserStatus passes runtime-sdk 128-byte validation', () => {
    const report = node.last('usage.windows')
    return report?.windows?.[0]?.used_percent === 70 ? report : undefined
  })
  assert.equal(switched.name, 'Google AI Pro')
  assert.equal(switched.account_label, 'b'.repeat(128))
  assert.equal(switched.plan, 'Google AI Pro')

  await until('worker still retires after idle window with GetUserStatus enabled', () => {
    try { process.kill(sharedPid, 0); return false } catch (error) { assert.equal(error.code, 'ESRCH'); return true }
  })
})

// Starting a fresh agy acp while another agy process runs a conversation revives it as interrupted and leaves two
// executors on one conversation (agy 1.5.19, #18239 follow-up). A natively running conversation never cold-starts a
// worker just to read quota.
test('a natively running conversation starts no ACP worker for quota', async (t) => {
  const { home, node, calls, starts } = await fixture(t, ['usage_windows'], { sharedAcpIdleMs: 250 })
  await until('initial empty session list', () => node.last('runtime.sessions'))
  writeNativeTranscript(home)
  const db = new DatabaseSync(join(home, 'agy', 'conversation_summaries.db'))
  db.exec('CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, status TEXT, not_fully_idle INTEGER, killed INTEGER, step_count INTEGER, title TEXT, workspace_uris TEXT, last_modified_time TEXT)')
  db.prepare('INSERT INTO conversation_summaries VALUES (?, ?, 1, 0, 1, ?, ?, ?)')
    .run(NATIVE_ID, 'CASCADE_RUN_STATUS_RUNNING', 'Terminal', JSON.stringify([`file://${home}`]), new Date().toISOString())
  db.close()

  const list = await refreshOnHubReconnect(node)
  assert.equal(list.sessions[0].session_id, `agy-${NATIVE_ID}`)
  assert.equal(list.sessions[0].status, 'working')
  await new Promise((resolve) => setTimeout(resolve, 150))
  assert.deepEqual(starts(), [])
  assert.deepEqual(calls(), [])
})

test('a quota read during a turn in another workspace reuses that workspace\'s live worker', async (t) => {
  // A task runs in its own directory, so its ACP worker is a session pool worker rather than the default one in the
  // home directory. The session-list and hub-reconnect reads name no worker; they must still find this live one
  // instead of skipping the read for the whole turn.
  const { home, node, quotaFile, calls, starts } = await fixture(t, ['usage_windows'], {
    sharedAcpIdleMs: 60_000, usageWindowsTtlMs: 50,
  })
  const workspace = join(home, 'task-workspace')
  mkdirSync(workspace)
  const { session } = await node.peer.call('session.start', { cwd: workspace })
  await until('session open samples quota from the workspace worker', () => node.last('usage.windows')?.windows?.[0]?.used_percent === 25)
  assert.equal(starts().length, 1)
  const workerPid = starts()[0]

  writeFileSync(join(home, 'prompt-hold'), '')
  t.after(() => rmSync(join(home, 'prompt-hold'), { force: true }))
  const sent = node.peer.call('session.send', { session_id: session.session_id, text: 'long task turn' })
  sent.catch(() => {})
  await until('the turn is running', () => existsSync(join(home, 'prompt-held')))
  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.4, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  await new Promise((resolve) => setTimeout(resolve, 120)) // the last sample is now older than usageWindowsTtlMs

  await refreshOnHubReconnect(node)
  await until('a read during the turn publishes the new quota', () => node.last('usage.windows')?.windows?.[0]?.used_percent === 60)
  assert.equal(existsSync(join(home, 'prompt-hold')), true, 'the turn is still running')
  assert.deepEqual(starts(), [workerPid], 'no extra ACP worker starts for quota')
  assert.equal(calls().filter((c) => c.method === 'RetrieveUserQuotaSummary').at(-1)?.worker, workerPid)

  rmSync(join(home, 'prompt-hold'))
  await sent
})

test('availability checks explicitly query native quota while idle and debounce fresh samples', async (t) => {
  const { node, home, calls } = await fixture(t, ['usage_windows'], { usageWindowsEveryMs: 0 })
  await node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK' })
  assert.equal(calls().filter((c) => c.method === 'RetrieveUserQuotaSummary').length, 0)
  const first = await node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK', refresh_quota: true })
  assert.equal(first.ok, true)
  assert.equal(first.quota_refreshed, true)
  const quota = calls().filter((c) => c.method === 'RetrieveUserQuotaSummary')
  assert.equal(quota.length, 1)
  assert.equal(quota[0].params.request.forceRefresh, true)
  assert.equal(node.last('usage.windows').windows[0].used_percent, 25)
  const second = await node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK', refresh_quota: true })
  assert.equal(second.ok, true)
  assert.equal(calls().filter((c) => c.method === 'RetrieveUserQuotaSummary').length, 1)
})

test('a failed manual check still acknowledges quota and identifies its actual default model', async (t) => {
  const { node, home } = await fixture(t, ['usage_windows'], { usageWindowsEveryMs: 0 })
  writeFileSync(join(home, 'prompt-error'), 'Individual quota reached. Resets in 1h.')
  const result = await node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK', refresh_quota: true })
  assert.equal(result.ok, false)
  assert.equal(result.quota_refreshed, true)
  assert.equal(result.model, 'test-model')
  assert.match(result.error, /Individual quota reached/)
})

const CLI_ANSWER = JSON.stringify({ status: 'SUCCESS', command: { name: 'usage', data: { groups: [
  { name: 'Gemini Models', buckets: [{ id: 'gemini-5h', window: '5h', remaining_fraction: 0.4, reset_time: '2099-01-01T00:00:00Z' }] },
  { name: 'Claude and GPT models', buckets: [{ id: '3p-5h', window: '5h', remaining_fraction: 1, reset_time: '1970-01-01T00:00:00Z' }] },
] } } })

async function knownAccount(t, extraOptions = {}) {
  const stamp = { value: 'file:account:a keychain:off' }
  const f = await fixture(t, ['usage_windows'], { sharedAcpIdleMs: 250, readCredentialStamp: async () => stamp.value, ...extraOptions })
  await until('initial empty session list', () => f.node.last('runtime.sessions'))
  writeFileSync(join(f.home, 'user-status.json'), JSON.stringify({
    userStatus: { email: 'me@example.com', userTier: { name: 'Google AI Ultra' } },
  }))
  writeNativeTranscript(f.home)
  await refreshOnHubReconnect(f.node)
  const first = await until('quota and account from the ACP worker', () => f.node.last('usage.windows'))
  assert.equal(first.name, 'Google AI Ultra')
  assert.equal(first.account_label, 'me@example.com')
  assert.equal(first.windows[0].used_percent, 25)
  const [pid] = f.starts()
  await waitForWorkerExit(pid)
  const cliCalls = () => {
    try { return readFileSync(join(f.home, 'usage-cli-calls.jsonl'), 'utf8').split('\n').filter(Boolean).map(JSON.parse) } catch { return [] }
  }
  const now = Date.now.bind(Date)
  const clock = { advanceMs: 0 }
  t.mock.method(Date, 'now', () => now() + clock.advanceMs)
  return { ...f, stamp, first, cliCalls, clock }
}

test('with the account known, agy usage --json replaces a cold ACP worker for quota', async (t) => {
  const { home, node, starts, first, cliCalls, clock } = await knownAccount(t)
  writeFileSync(join(home, 'usage-cli.json'), CLI_ANSWER)
  clock.advanceMs = 16 * 60_000
  await refreshOnHubReconnect(node)
  const report = await until('quota from agy usage --json', () => node.last('usage.windows')?.windows?.[0]?.used_percent === 60 && node.last('usage.windows'))
  assert.equal(report.name, 'Google AI Ultra')
  assert.equal(report.account_label, 'me@example.com')
  assert.equal(report.plan, 'Google AI Ultra')
  assert.equal(report.account_key, first.account_key)
  assert.deepEqual(report.windows, [
    { label: '5h', window_minutes: 300, used_percent: 60, resets_at: '2099-01-01T00:00:00.000Z', model: 'Gemini Models' },
    { label: '5h', window_minutes: 300, used_percent: 0, model: 'Claude and GPT models' },
  ])
  assert.equal(starts().length, 1, 'no ACP worker started for this read')
  const [call] = cliCalls()
  assert.deepEqual(call.args, ['usage', '--json'])
  assert.match(call.cwd, /persona-usage-agy-/)
  assert.equal(cliCalls().length, 1)
})

test('a changed sign-in or a stale account reads through ACP, never an anonymous agy usage --json', async (t) => {
  const { home, node, starts, cliCalls, clock, stamp } = await knownAccount(t)
  writeFileSync(join(home, 'usage-cli.json'), CLI_ANSWER)
  stamp.value = 'file:account:b keychain:off'
  writeFileSync(join(home, 'user-status.json'), JSON.stringify({ userStatus: { email: 'other@example.com' } }))
  clock.advanceMs = 16 * 60_000
  await refreshOnHubReconnect(node)
  await until('quota from a new ACP worker', () => node.last('usage.windows')?.account_label === 'other@example.com')
  assert.equal(starts().length, 2)
  assert.deepEqual(cliCalls(), [])
  await waitForWorkerExit(starts()[1])

  clock.advanceMs += 7 * 60 * 60_000 // past the six hours a cached account labels agy usage --json
  writeNativeTranscript(home, new Date(Date.now()))
  const reports = node.all('usage.windows').length
  await refreshOnHubReconnect(node)
  await until('another ACP read', () => node.all('usage.windows').length > reports)
  assert.equal(starts().length, 3)
  assert.deepEqual(cliCalls(), [])
})

test('an agy without usage --json falls back to ACP and is not asked again', async (t) => {
  const { home, node, starts, cliCalls, clock, logs } = await knownAccount(t)
  clock.advanceMs = 16 * 60_000
  const reports = node.all('usage.windows').length
  await refreshOnHubReconnect(node)
  await until('quota through the ACP fallback', () => node.all('usage.windows').length > reports)
  assert.equal(cliCalls().length, 1)
  assert.equal(starts().length, 2)
  assert.ok(logs.some((line) => line.includes('no usage --json')))
  await waitForWorkerExit(starts()[1])

  clock.advanceMs += 16 * 60_000
  writeNativeTranscript(home, new Date(Date.now()))
  const more = node.all('usage.windows').length
  await refreshOnHubReconnect(node)
  await until('the next ACP read', () => node.all('usage.windows').length > more)
  assert.equal(cliCalls().length, 1, 'the refusal is remembered')
  assert.equal(starts().length, 3)
})

test('refreshUsageWindows never selects a guest worker after a guest turn or hub reconnect', async (t) => {
  const { home, node, calls } = await fixture(t, ['usage_windows', 'guest_isolation', 'assistant_pids'], { usageWindowsEveryMs: 0 })
  const guestDir = join(home, 'guest-room')
  mkdirSync(guestDir, { recursive: true })
  const policy = { kind: 'meeting_room', tools: ['meeting_say'], cwd: guestDir }

  const started = await node.peer.call('session.start', {
    cwd: guestDir,
    assistant: true,
    permission_mode: 'default',
    guest_token: 'gtok-usage-isolation',
    guest_policy: policy,
  })
  const sid = started.session.session_id
  const guestPid = node.guestAttestations[0]?.worker_pid
  assert.ok(guestPid > 0, 'guest worker was attested')

  await node.peer.call('session.send', { session_id: sid, assistant: true, text: 'hello from guest' })
  await until('guest turn completed', () => node.last('runtime.sessions')?.sessions?.some((s) => s.session_id === sid && s.status !== 'working'))
  await refreshOnHubReconnect(node)
  await new Promise((resolve) => setTimeout(resolve, 100))

  const guestCalls = calls().filter((c) => c.worker === guestPid)
  assert.deepEqual(guestCalls, [], 'guest worker must never be used for owner usage-window native calls')
  assert.equal(node.last('usage.windows'), undefined)
})

test('refreshUsageWindows and launchers.check never poll non-native OAuth wrapper channels for runtime:agy quota', async (t) => {
  const { home, node, calls, starts } = await fixture(t, ['usage_windows'], { usageWindowsEveryMs: 0 })
  const workDir = join(home, 'work-repo')
  mkdirSync(workDir, { recursive: true })
  const wrapperChannel = {
    id: 'agy-work',
    auth_mode: 'oauth',
    rev: 'rev-work-1',
    env: { AGY_ACCOUNT: 'work' },
  }

  const started = await node.peer.call('session.start', {
    cwd: workDir,
    assistant: true,
    channel: wrapperChannel,
  })
  const sid = started.session.session_id
  await node.peer.call('session.send', {
    session_id: sid,
    assistant: true,
    channel: wrapperChannel,
    text: 'hello from wrapper account',
  })
  await until('wrapper turn completed', () => node.last('runtime.sessions')?.sessions?.some((s) => s.session_id === sid && s.status !== 'working'))
  await refreshOnHubReconnect(node)

  const wrapperCheck = await node.peer.call('launchers.check', {
    cwd: workDir,
    prompt: 'Reply with OK',
    channel: wrapperChannel,
    refresh_quota: true,
  })
  assert.equal(wrapperCheck.ok, true)
  assert.equal(wrapperCheck.quota_refreshed, false)

  const wrapperPids = new Set(starts())
  assert.ok(wrapperPids.size > 0, 'wrapper workers started')
  assert.deepEqual(calls(), [], 'non-native OAuth wrapper workers must never be queried for runtime:agy quota')
  assert.equal(node.last('usage.windows'), undefined)

  // Native OAuth check still refreshes runtime:agy quota using a native worker, never the live wrapper worker.
  const nativeCheck = await node.peer.call('launchers.check', {
    cwd: home,
    prompt: 'Reply with OK',
    refresh_quota: true,
  })
  assert.equal(nativeCheck.ok, true)
  assert.equal(nativeCheck.quota_refreshed, true)
  assert.equal(node.last('usage.windows')?.windows?.[0]?.used_percent, 25)
  assert.ok(calls().length > 0)
  for (const call of calls()) {
    assert.equal(wrapperPids.has(call.worker), false, `native quota call unexpectedly hit wrapper worker ${call.worker}`)
  }
})

test('account switch invalidates cached usage windows within 30s for both live and idle workers', async (t) => {
  const stamp = { value: 'file:account:a keychain:off' }
  const { home, node, quotaFile, starts } = await fixture(t, ['usage_windows'], {
    usageWindowsEveryMs: 0,
    sharedAcpIdleMs: 250,
    credentialCheckMs: 60_000,
    readCredentialStamp: async () => stamp.value,
  })
  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.25, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  writeFileSync(join(home, 'user-status.json'), JSON.stringify({ userStatus: { email: 'a@example.com' } }))

  const checkA = await node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK', refresh_quota: true })
  assert.equal(checkA.ok, true)
  assert.equal(checkA.quota_refreshed, true)
  assert.equal(node.last('usage.windows')?.account_label, 'a@example.com')
  assert.equal(node.last('usage.windows')?.windows?.[0]?.used_percent, 75)

  // Switch accounts while worker A is still live and immediately refresh quota within 30s.
  stamp.value = 'file:account:b keychain:off'
  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.75, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  writeFileSync(join(home, 'user-status.json'), JSON.stringify({ userStatus: { email: 'b@example.com' } }))

  const checkB = await node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK', refresh_quota: true })
  assert.equal(checkB.ok, true)
  assert.equal(checkB.quota_refreshed, true)
  assert.equal(node.last('usage.windows')?.account_label, 'b@example.com')
  assert.equal(node.last('usage.windows')?.windows?.[0]?.used_percent, 25)

  // Let worker B exit idle, switch to Account C on disk, and immediately refresh quota within 30s.
  const workerB = starts().at(-1)
  await waitForWorkerExit(workerB)
  stamp.value = 'file:account:c keychain:off'
  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.5, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  writeFileSync(join(home, 'user-status.json'), JSON.stringify({ userStatus: { email: 'c@example.com' } }))

  const checkC = await node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK', refresh_quota: true })
  assert.equal(checkC.ok, true)
  assert.equal(checkC.quota_refreshed, true)
  assert.equal(node.last('usage.windows')?.account_label, 'c@example.com')
  assert.equal(node.last('usage.windows')?.windows?.[0]?.used_percent, 50)

  // Rapidly switch back to retired Account A within reversionGuardMs after worker C exits idle.
  const workerC = starts().at(-1)
  await waitForWorkerExit(workerC)
  stamp.value = 'file:account:a keychain:off'
  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.25, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  writeFileSync(join(home, 'user-status.json'), JSON.stringify({ userStatus: { email: 'a@example.com' } }))

  const checkBackA = await node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK', refresh_quota: true })
  assert.equal(checkBackA.ok, true)
  assert.equal(checkBackA.quota_refreshed, true)
  assert.equal(node.last('usage.windows')?.account_label, 'a@example.com')
  assert.equal(node.last('usage.windows')?.windows?.[0]?.used_percent, 75)
})

test('in-flight usage window response from a retired account is discarded after sign-in switch', async (t) => {
  const stamp = { value: 'file:account:a keychain:off' }
  const { home, node, runtime, quotaFile } = await fixture(t, ['usage_windows'], {
    usageWindowsEveryMs: 0,
    sharedAcpIdleMs: 60_000,
    readCredentialStamp: async () => stamp.value,
  })
  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.1, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  writeFileSync(join(home, 'user-status.json'), JSON.stringify({ userStatus: { email: 'a@example.com' } }))

  // Start worker A via a non-quota check so its credential stamp is recorded as account A without caching usage windows.
  const warm = await node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK' })
  assert.equal(warm.ok, true)
  assert.equal(node.last('usage.windows'), undefined)
  await runtime._checkCredentials(true)

  // Hold Account A's RetrieveUserQuotaSummary in flight, then switch to Account B before it returns.
  writeFileSync(join(home, 'quota-hold'), '1')
  writeNativeTranscript(home)
  await refreshOnHubReconnect(node)
  await until('account A quota request is in flight', () => existsSync(join(home, 'quota-held')))

  stamp.value = 'file:account:b keychain:off'
  await runtime._checkCredentials(true)
  rmSync(join(home, 'quota-hold'), { force: true })
  await new Promise((resolve) => setTimeout(resolve, 120))

  assert.equal(node.last('usage.windows'), undefined, 'stale account A quota response must be discarded')

  // Subsequent refresh for Account B succeeds cleanly and publishes Account B's quota.
  writeFileSync(quotaFile, JSON.stringify({ buckets: [
    { bucketId: '3p-5h', window: '18000s', remainingFraction: 0.75, resetTime: '2099-01-01T00:00:00Z' },
  ] }))
  writeFileSync(join(home, 'user-status.json'), JSON.stringify({ userStatus: { email: 'b@example.com' } }))
  const checkB = await node.peer.call('launchers.check', { cwd: home, prompt: 'Reply with OK', refresh_quota: true })
  assert.equal(checkB.ok, true)
  assert.equal(checkB.quota_refreshed, true)
  assert.equal(node.last('usage.windows')?.account_label, 'b@example.com')
  assert.equal(node.last('usage.windows')?.windows?.[0]?.used_percent, 25)
})

test('runtime.binary_update clears model-discovery backoffs, channel catalogs, and usage --json 24h blacklist', async (t) => {
  const { home, node, starts, cliCalls, clock } = await knownAccount(t, { catalogEveryMs: 60_000 })

  // 1. Trigger v1 usage --json unsupported refusal (sets 24h usageCliRetryAt blacklist) via idle reconnect.
  clock.advanceMs = 16 * 60_000
  const reports1 = node.all('usage.windows').length
  await refreshOnHubReconnect(node)
  await until('v1 falls back from usage --json to ACP', () => node.all('usage.windows').length > reports1)
  assert.equal(cliCalls().length, 1)
  assert.equal(starts().length, 2)
  await waitForWorkerExit(starts()[1])

  // 2. Make v1 `agy models` fail so both defaultCatalog and a non-default OAuth channel catalog enter backoff.
  const wrapperChannel = { id: 'agy-work', auth_mode: 'oauth', rev: 'rev-1', env: { AGY_ACCOUNT: 'work' } }
  writeFileSync(join(home, 'models-error'), 'v1 binary models failed\n')
  await assert.rejects(
    () => node.peer.call('launchers.models', { refresh: true }),
    /v1 binary models failed/,
  )
  await assert.rejects(
    () => node.peer.call('launchers.models', { refresh: true, channel: wrapperChannel }),
    /v1 binary models failed/,
  )

  // 3. Upgrade live via runtime.binary_update to v2 which succeeds on models and supports `usage --json`.
  rmSync(join(home, 'models-error'), { force: true })
  writeFileSync(join(home, 'usage-cli.json'), CLI_ANSWER)
  const binaryV2 = join(home, 'fake-agy-v2')
  writeFileSync(binaryV2, `#!/bin/sh\nFAKE_AGY_MODELS='v2-model\tV2 Model' exec '${process.execPath}' '${FAKE}' '${home}' "$@"\n`)
  chmodSync(binaryV2, 0o700)

  const updated = await node.peer.call('runtime.binary_update', { path: binaryV2 })
  assert.equal(updated.ok, true)

  // 4. Non-forced launchers.models on both default and channel catalogs must immediately discover v2 models.
  const defModels = await node.peer.call('launchers.models', {})
  assert.equal(defModels.models.some((m) => m.id === 'v2-model'), true, `expected v2-model in default catalog, got ${JSON.stringify(defModels.models)}`)
  const chModels = await node.peer.call('launchers.models', { channel: wrapperChannel })
  assert.equal(chModels.models.some((m) => m.id === 'v2-model'), true, `expected v2-model in channel catalog, got ${JSON.stringify(chModels.models)}`)

  // 5. After 16m TTL (still well inside 24h usageCliRetryMs), quota refresh must use v2's `agy usage --json` without spawning an ACP worker.
  clock.advanceMs += 16 * 60_000
  writeNativeTranscript(home, new Date(Date.now()))
  await refreshOnHubReconnect(node)
  const report2 = await until('v2 quota via usage --json', () => node.last('usage.windows')?.windows?.[0]?.used_percent === 60 && node.last('usage.windows'))
  assert.equal(report2.windows[0].used_percent, 60)
  assert.ok(cliCalls().length >= 2, `v2 usage --json should be retried immediately after binary_update, calls=${cliCalls().length}`)
  assert.equal(starts().length, 2, 'v2 usage --json should avoid spawning a cold ACP worker')
})
