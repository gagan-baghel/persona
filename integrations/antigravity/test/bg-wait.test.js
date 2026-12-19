import assert from 'node:assert/strict'
import { Writable } from 'node:stream'
import { test } from 'node:test'
import { AgyAcpClient } from '../lib/acp.js'
import { BG_WAIT_GRACE_MS, replyMatchesStep, selectForegroundCompletion } from '../lib/turn-lifecycle.js'
import { createWorkProgress, FOREGROUND_LIMIT_MS, PROBE_MS, promptProbeMs } from '../lib/work-progress.js'

// Focused coverage for the "foreground reply finished, only a non-daemon background task keeps
// session/prompt open" state. Every predicate case is fail-closed; T1-T5 map to the RCA fix matrix.

const RAW = '11111111-2222-4333-8444-555555555555'
const NOW = 1_900_000_000_000
const REPLY = 'Here is the finished foreground answer.'
const iso = (ms) => new Date(ms).toISOString()

function completedStep(over = {}) {
  return { step_index: 11, type: 'PLANNER_RESPONSE', status: 'DONE', content: REPLY, created_at: iso(NOW - 20_000), ...over }
}

// Every condition holds unless a test overrides one axis.
function fixture(over = {}) {
  const turn = {
    streamingText: REPLY,
    startedAt: NOW - 60_000,
    foregroundAt: NOW - 10_000, // 10 s of silence > 5 s grace
    activeThoughtStep: null,
    pendingThought: '',
    liveSteps: [],
    exportedBaseMax: 9,
    exportBranch: '',
    inputCount: 1,
    ...over.turn,
  }
  const exported = {
    history: 'test-history',
    branch: '',
    steps: [
      { step_index: 10, type: 'USER_INPUT', status: 'DONE', content: 'do it', created_at: iso(NOW - 59_000) },
      completedStep(over.lastStep),
    ],
    ...over.exported,
  }
  const tasks = over.tasks ?? { runningAll: [{ id: `${RAW}/task-1`, kind: 'shell', started_at: iso(NOW - 5_000) }] }
  const options = { now: NOW, graceMs: 5_000, quietMs: 0, since: turn.startedAt, tasks: () => tasks, ...over.options }
  return { turn, exported, options }
}

function completion({ turn, exported, options }) {
  return selectForegroundCompletion(turn, exported, options)
}

test('T1 positive: a completed reply with fresh background work can settle before the quiet deadline', () => {
  const good = fixture()
  const result = completion(good)
  assert.equal(result?.index, 11)
  assert.equal(result.replyText, REPLY)
  good.turn.bgSettledIndex = result.index
  assert.equal(completion(good), undefined, 'the settled turn needs a wake before it can settle again')
})

test('a compact UTF-8 reply settles at the background grace boundary with the complete stream', () => {
  // Match the observed 2,046 + 734 + 2,048 byte split in agy's compact export (#33494).
  const head = '中'.repeat(682)
  const middle = '答'.repeat(244) + '..'
  const tail = '文'.repeat(682) + '!!'
  const streamingText = head + middle + tail
  assert.equal(Buffer.byteLength(streamingText), 4828)
  for (const separator of ['\n', '']) {
    const content = `${head}${separator}<truncated 734 bytes>${separator}${tail}`
    const fx = fixture({
      turn: { streamingText, foregroundAt: NOW - BG_WAIT_GRACE_MS },
      lastStep: { content, truncated_fields: ['content'] },
    })
    fx.options.now = NOW - 1
    assert.equal(completion(fx), undefined)
    fx.options.now = NOW
    assert.equal(completion(fx)?.replyText, streamingText)
  }
})

test('a compact reply keeps real newlines at both cuts and rejects mismatched streams', () => {
  const head = 'a'.repeat(2047) + '\n'
  const tail = '\n' + 'b'.repeat(2047)
  const step = completedStep({ content: `${head}\n<truncated 6 bytes>\n${tail}`, truncated_fields: ['content'] })
  const full = head + '正文' + tail
  assert.equal(replyMatchesStep(step, full), true)
  assert.equal(replyMatchesStep(step, full, true), true)
  assert.equal(replyMatchesStep(step, full.replace('\n', ' '), true), false)
  for (const streamingText of [
    head + '正文!!' + tail, // Counting the two synthetic newlines would accept this.
    head.slice(0, -1) + ' 正文' + tail,
    head + '正文 ' + tail.slice(1),
  ]) {
    assert.equal(completion(fixture({ turn: { streamingText }, lastStep: step })), undefined)
  }
})

test('T3 long-thinking / no completed disk reply never pauses (mutation M1 guard)', () => {
  // An active thought block blocks on condition 2 even if everything else looks settled.
  const thinking = fixture({ turn: { activeThoughtStep: { step_index: 12, thinking: 'long reasoning…' } } })
  assert.equal(completion(thinking), undefined)
  assert.equal(completion(fixture({ turn: { pendingThought: 'Still checking' } })), undefined)

  // M1 isolation: no active thought, but the last disk step is not a completed matched reply.
  const streaming = fixture({ lastStep: { status: 'RUNNING', content: undefined } })
  delete streaming.exported.steps[1].content
  assert.equal(completion(streaming), undefined)

  const mismatch = fixture({ lastStep: completedStep({ content: 'a different final text' }) })
  assert.equal(completion(mismatch), undefined)

  // A fresh update inside the grace window also waits for more streaming.
  const fresh = fixture({ turn: { foregroundAt: NOW - 500 } })
  assert.equal(completion(fresh), undefined)
})

test('T4 no running background task never pauses (mutation M2 guard)', () => {
  const none = fixture({ tasks: { runningAll: [], ended: [] } })
  assert.equal(completion(none), undefined)

  // An only-ended task list is equally insufficient.
  const endedOnly = fixture({ tasks: { runningAll: [], ended: [{ id: `${RAW}/task-9`, ended_at: iso(NOW - 1000) }] } })
  assert.equal(completion(endedOnly), undefined)

  // Presentation can omit a working task. The full inventory still proves it belongs to the worker.
  const hidden = fixture({ tasks: { running: [], runningAll: [{ started_at: iso(NOW - 2_000) }] } })
  assert.equal(completion(hidden)?.index, 11)
})

test('T5 stale ghost background task from before this turn never pauses (mutation M4 time bound)', () => {
  const ghost = fixture({
    tasks: { runningAll: [{ id: `${RAW}/task-old`, kind: 'shell', started_at: iso(NOW - 3_600_000) }] }, // 1 h ago, << turn.startedAt
  })
  assert.equal(completion(ghost), undefined)

  // A task with an unparseable timestamp cannot prove it belongs to this turn/process.
  const badTime = fixture({ tasks: { runningAll: [{ id: `${RAW}/task-x`, started_at: 'not-a-date' }] } })
  assert.equal(completion(badTime), undefined)


})

test('a previous prompt in the same ACP worker can own the only remaining background task', () => {
  const older = fixture({
    tasks: { runningAll: [{ id: `${RAW}/task-2`, started_at: iso(NOW - 90_000) }] },
    options: { since: NOW - 120_000 },
  })
  assert.equal(completion(older)?.index, 11)
})

test('fast and quiet settlement both require a reply after the wake boundary', () => {
  for (const boundary of ['lastBgReplyIndex', 'wakeCheckedMax']) {
    const stale = fixture({ turn: { [boundary]: 11 }, options: { quietMs: 8_000 } })
    assert.equal(completion(stale), undefined, boundary)
  }
})

test('the hard limit accepts an authoritative reply after a stale live tool', () => {
  const liveSteps = [{ step_index: 10, type: 'PLANNER_RESPONSE', status: 'RUNNING', tool_calls: [{ name: 'run_command' }] }]
  const oldTool = fixture({ turn: { liveSteps }, options: { forceAfter: NOW - 30_000 } })
  assert.equal(completion(oldTool)?.replyText, REPLY)
  const newerWork = fixture({ turn: { liveSteps }, options: { forceAfter: NOW - 10_000 } })
  assert.equal(completion(newerWork), undefined, 'the export predates attributable foreground work')
})

test('work.foreground uses foregroundWorkAt at the 16-minute limit and logs unconfirmed deadline reasons', () => {
  const logs = []
  const epoch = NOW - 1_000_000
  const work = createWorkProgress('', () => false, {
    grace: BG_WAIT_GRACE_MS, quiet: 0, probe: PROBE_MS, limit: FOREGROUND_LIMIT_MS, epoch,
  }, line => logs.push(JSON.parse(line)))
  const worker = { proc: {}, startedAt: NOW - 120_000, loadedSessions: new Map(), isSessionLoaded: id => id === RAW }
  const liveSteps = [{ step_index: 10, type: 'PLANNER_RESPONSE', status: 'RUNNING', tool_calls: [{ name: 'run_command' }] }]
  const fx = fixture({
    turn: {
      liveSteps,
      baseMaxIndex: 9,
      foregroundWorkAt: (NOW - 30_000) - epoch, // tool started before reply (NOW - 20_000)
      foregroundAt: (NOW - 10_000) - epoch,     // message chunk finished after reply created_at
    },
  })
  const expiredAt = fx.turn.foregroundAt + FOREGROUND_LIMIT_MS
  const settled = work.foreground(worker, RAW, fx.turn, fx.exported, expiredAt, () => new Map(), () => ({ runningAll: [] }))
  assert.equal(settled?.kind, 'done')
  assert.equal(settled.reply.replyText, REPLY)
  assert.equal(logs.length, 0)

  // Genuine newer tool work after the exported reply must still fail closed as unknown with a reason log.
  const newerToolTurn = { ...fx.turn, foregroundWorkAt: (NOW - 10_000) - epoch }
  const unknown = work.foreground(worker, RAW, newerToolTurn, fx.exported, expiredAt, () => new Map(), () => ({ runningAll: [] }))
  assert.equal(unknown?.kind, 'unknown')
  const deadlineLog = logs.find(entry => entry.event === 'agy_foreground_deadline')
  assert.ok(deadlineLog, 'expired unknown logs agy_foreground_deadline')
  assert.equal(deadlineLog.outcome, 'unknown')
  assert.equal(deadlineLog.reason, 'foreground_work_active')
  assert.equal(deadlineLog.has_foreground_work, true)
  assert.equal(deadlineLog.last_step_index, 11)
})

test('an unchanged observation cannot earn a second probe or extend the same deadline', () => {
  for (const probe of [PROBE_MS, 0]) {
    const work = createWorkProgress('', () => false, { probe, limit: FOREGROUND_LIMIT_MS }, () => {})
    const turn = { foregroundAt: 0 }
    let firstRelease
    let probes = 0
    for (let tick = 1; tick <= 112; tick++) {
      const elapsed = tick * PROBE_MS
      const phase = work.phase(turn, elapsed)
      if (phase === 'probe') {
        probes++
        turn.workProbed = true
      }
      if (phase === 'expired') firstRelease ??= elapsed
    }
    assert.equal(probes, probe ? 1 : 0)
    assert.equal(firstRelease, FOREGROUND_LIMIT_MS)
  }
})

test('every session/cancel logs the path that sent it', async () => {
  const writes = []
  const logs = []
  const acp = new AgyAcpClient({ log: line => logs.push(line) })
  const stdin = new Writable({ write(chunk, _enc, done) { writes.push(JSON.parse(String(chunk))); done() } })
  acp.proc = { pid: 4321, stdin, exitCode: 0, signalCode: null }
  try {
    await acp.cancel(RAW, 'cancel_turn')
    assert.deepEqual(writes.map(({ method }) => method), ['session/cancel'])
    assert.ok(logs.some((line) => line.includes('session/cancel') && line.includes('path=cancel_turn')))
  } finally { await acp.stop() }
})

test('the runtime probe reads PERSONA_AGY_PROMPT_INACTIVITY_MS, including zero', async () => {
  const saved = process.env.PERSONA_AGY_PROMPT_INACTIVITY_MS
  try {
    process.env.PERSONA_AGY_PROMPT_INACTIVITY_MS = '1234'
    assert.equal(promptProbeMs(), 1234)
    process.env.PERSONA_AGY_PROMPT_INACTIVITY_MS = '0'
    assert.equal(promptProbeMs(), 0)
    process.env.PERSONA_AGY_PROMPT_INACTIVITY_MS = 'nope'
    assert.equal(promptProbeMs(), 8 * 60_000)
    delete process.env.PERSONA_AGY_PROMPT_INACTIVITY_MS
    assert.equal(promptProbeMs(), 8 * 60_000)
  } finally {
    if (saved === undefined) delete process.env.PERSONA_AGY_PROMPT_INACTIVITY_MS
    else process.env.PERSONA_AGY_PROMPT_INACTIVITY_MS = saved
  }
})
