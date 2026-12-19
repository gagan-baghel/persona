import assert from 'node:assert/strict'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { createQueuedInputs } from '../lib/queued-inputs.js'

test('onceId queued relay deduplicates across restarts without backfilling transcript clientMsgId', async (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-once-dedup-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))

  const rawId = '11111111-2222-4333-8444-555555555555'
  const id = { runtime: 'agy', launcher: 'agy', prefix: 'agy-' }
  const q1 = createQueuedInputs(dir, id)
  const relayInput = { text: 'Supervision digest body', images: [], onceId: 'relay-deadbeef' }
  q1.replace(rawId, [], [relayInput])
  assert.equal(q1.lookup(rawId, undefined, 'relay-deadbeef'), 'waiting')

  q1.dispatch(rawId, relayInput, 1, 0)
  const q2 = createQueuedInputs(dir, id)
  const restored = q2.restore(rawId)
  assert.equal(restored.length, 1)
  assert.equal(restored[0].onceId, 'relay-deadbeef')
  assert.equal(restored[0].clientMsgId, undefined)
  assert.equal(q2.lookup(rawId, undefined, 'relay-deadbeef'), 'uncertain')

  const createdAt = new Date(Date.now() + 1000).toISOString()
  const steps = [{
    step_index: 1,
    native_step_index: 1,
    type: 'USER_INPUT',
    status: 'DONE',
    created_at: createdAt,
    content: 'Supervision digest body',
  }]
  await q2.reconcile(rawId, steps, () => false)
  assert.equal(q2.lookup(rawId, undefined, 'relay-deadbeef'), 'confirmed')
  assert.equal(q2.clientMsgId(rawId, 1, 'Supervision digest body', 1, createdAt), undefined)
  assert.equal(q2.needsReconcile(rawId, steps), false)

  const q3 = createQueuedInputs(dir, id)
  assert.deepEqual(q3.restore(rawId), [])
  assert.equal(q3.lookup(rawId, undefined, 'relay-deadbeef'), 'confirmed')
  assert.equal(q3.clientMsgId(rawId, 1, 'Supervision digest body', 1, createdAt), undefined)
})
