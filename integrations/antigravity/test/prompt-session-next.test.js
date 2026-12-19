import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createPromptRetries, PromptSession } from '../lib/prompt-session.js'

async function openPromptSession() {
  let release
  const acp = {
    proc: {},
    prompt(_sessionId, _blocks, options) {
      options.onSent?.()
      return new Promise((resolve) => { release = resolve })
    },
  }
  const session = new PromptSession(acp, 's1')
  const run = session.run([{ type: 'text', text: 'hold' }], {
    cancelled: () => false,
    continuing: false,
    stopSteering: () => {},
    drain: () => false,
  })
  session.settle()
  assert.deepEqual(await run, { semantic: true })
  assert.equal(session.open, true)
  return { session, close: () => release({ stopReason: 'end_turn' }) }
}

test('next immediately returns a compatible queued entry after expiring and shifting an incompatible head', { timeout: 1_500 }, async () => {
  const { session, close } = await openPromptSession()
  try {
    const first = { id: 'incompatible', compatible: false }
    const second = { id: 'compatible', compatible: true }
    const queue = [first, second]
    const expired = []
    const next = await session.next(() => queue[0], {
      abandoned: () => false,
      ready: () => true,
      compatible: (entry) => entry.compatible,
      timeoutMs: 15,
      expired: (entry) => {
        expired.push(entry.id)
        if (queue[0] === entry) queue.shift()
      },
    })
    assert.deepEqual(expired, ['incompatible'])
    assert.equal(next, second)
  } finally {
    close()
  }
})

test('next arms a fresh deadline for a newly promoted incompatible head after expiring the previous head', { timeout: 1_500 }, async () => {
  const { session, close } = await openPromptSession()
  try {
    const first = { id: 'incompat-1', compatible: false }
    const second = { id: 'incompat-2', compatible: false }
    const third = { id: 'compat-3', compatible: true }
    const queue = [first, second, third]
    const expired = []
    const next = await session.next(() => queue[0], {
      abandoned: () => false,
      ready: () => true,
      compatible: (entry) => entry.compatible,
      timeoutMs: 15,
      expired: (entry) => {
        expired.push(entry.id)
        if (queue[0] === entry) queue.shift()
      },
    })
    assert.deepEqual(expired, ['incompat-1', 'incompat-2'])
    assert.equal(next, third)
  } finally {
    close()
  }
})

test('next exits immediately when expiring the head marks the queue abandoned', { timeout: 1_500 }, async () => {
  const { session, close } = await openPromptSession()
  try {
    const first = { id: 'incompatible', compatible: false }
    let abandoned = false
    const expired = []
    const next = await session.next(() => first, {
      abandoned: () => abandoned,
      ready: () => true,
      compatible: (entry) => entry.compatible,
      timeoutMs: 15,
      expired: (entry) => {
        expired.push(entry.id)
        abandoned = true
      },
    })
    assert.deepEqual(expired, ['incompatible'])
    assert.equal(next, undefined)
  } finally {
    close()
  }
})

test('next expires an unshifted incompatible head once and parks until the prompt closes', { timeout: 1_500 }, async () => {
  const { session, close } = await openPromptSession()
  const first = { id: 'retained', compatible: false }
  const expired = []
  let resolveExpired
  const expiredOnce = new Promise((resolve) => { resolveExpired = resolve })
  const waiting = session.next(() => first, {
    abandoned: () => false,
    ready: () => true,
    compatible: (entry) => entry.compatible,
    timeoutMs: 15,
    expired: (entry) => {
      expired.push(entry.id)
      resolveExpired()
    },
  })
  await expiredOnce
  await new Promise((resolve) => setTimeout(resolve, 40))
  assert.deepEqual(expired, ['retained'], 'retained head must expire once without spinning')
  close()
  const next = await waiting
  assert.equal(next, first)
})

test('retryPrompt does not replay a turn whose exported step failed or cancelled with a CORTEX_STEP_STATUS_* enum', async () => {
  for (const status of ['CORTEX_STEP_STATUS_ERROR', 'CORTEX_STEP_STATUS_CANCELLED', 'CORTEX_STEP_STATUS_CANCELED']) {
    const exportedSteps = [
      { step_index: 1, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: '2026-12-16T00:00:00.000Z', content: 'Hello' },
      { step_index: 2, type: 'PLANNER_RESPONSE', status, content: '' },
    ]
    const retries = createPromptRetries({ exported: () => exportedSteps, signInRequired: /$^/, delayMs: 0 })
    let sent = 0
    const outcome = await retries.retryPrompt('s1', {
      userText: 'Hello',
      streamingText: '',
      pendingThought: '',
      activeThoughtStep: null,
      toolActivity: false,
      liveSteps: [{ type: 'USER_INPUT' }],
      exportedBaseMax: 0,
      priorPending: [],
      inputCount: 1,
      startedIso: '2026-12-16T00:00:00.000Z',
    }, {
      result: { stopReason: 'end_turn' },
      cancelled: () => false,
      closeError: () => undefined,
      send: async () => { sent++; return { result: { stopReason: 'end_turn' } } },
    })
    assert.equal(outcome, undefined, status)
    assert.equal(sent, 0, `${status} must not trigger empty-prompt replay`)
  }
})
