import assert from 'node:assert/strict'
import { test } from 'node:test'
import { PromptSession } from '../lib/prompt-session.js'

// A stop ends the turn; the prompts still in flight belonged to it. Waiting for their replies (the old bounded drain)
// held the Stop for up to 2 s after the cancelled prompt had already returned.
test('a cancelled prompt aborts its remaining sibling requests without draining', { timeout: 2_000 }, async () => {
  const requests = []
  const acp = {
    proc: {},
    prompt(_sessionId, blocks, options) {
      const request = { blocks, options }
      request.done = new Promise((resolve) => { request.resolve = resolve })
      requests.push(request)
      return request.done
    },
  }
  const session = new PromptSession(acp, 's1')
  let drained = false
  const run = session.run([{ type: 'text', text: 'hold' }], {
    cancelled: () => false,
    continuing: false,
    stopSteering: () => {},
    startSteering: (send) => send([{ type: 'text', text: 'steer' }], { onSent: () => {}, cancelled: () => false }),
    drain: () => {
      drained = true
      return new Promise(() => {}) // the runtime's bounded wait, which must not be entered for a cancelled turn
    },
  })
  await new Promise((resolve) => setTimeout(resolve, 0))
  assert.equal(requests.length, 2)
  requests[0].resolve({ stopReason: 'cancelled' })
  const outcome = await run
  assert.equal(outcome.result?.stopReason, 'cancelled')
  assert.equal(drained, false, 'a cancelled turn must not drain its siblings')
  assert.equal(requests[1].options.signal.aborted, true, 'the sibling prompt is aborted at once')
})
