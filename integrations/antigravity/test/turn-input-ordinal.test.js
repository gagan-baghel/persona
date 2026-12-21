import assert from 'node:assert/strict'
import { test } from 'node:test'
import { capturePendingInput } from '../lib/prompt-session.js'
import { reconcileExportedInputOrdinal } from '../lib/turn-lifecycle.js'

const iso = ms => new Date(ms).toISOString()
const input = (step_index, content, ms) => ({
  type: 'USER_INPUT', step_index, content, ...(ms === undefined ? {} : { created_at: iso(ms) }),
})
const reply = content => ({ type: 'PLANNER_RESPONSE', step_index: 5, status: 'DONE', content })
const cursor = (userText, ...priorPending) => capturePendingInput({
  userText, priorPending, startedIso: iso(10_200), inputCount: 2 + priorPending.length,
  exportBaseInputs: 1, exportedBaseMax: 3, exportBranch: '',
}, { replyText: 'Earlier.', expiresAt: 20_000 })

test('only new explicit inputs can repair an ordinal in a full or incremental export', () => {
  const prompt = cursor('/plan Finish.', input(4, 'Skipped.', 8_000), input(5, 'Skipped too.', 9_000))
  const base = input(0, 'Finish.', 10_200)
  const current = input(4, 'Finish.', 10_200)
  const match = steps => reconcileExportedInputOrdinal(prompt, steps, '', 11_000)
  assert.equal(match([base, current]), 2)
  assert.equal(reconcileExportedInputOrdinal(prompt, [current], '', 11_000, 1), 2)
  assert.equal(match([base, input(4, 'Skipped too.', 9_000), input(5, 'Finish.', 10_200)]), 3)
  assert.equal(match([base, { ...current, source: 'SYSTEM' }]), 4)
  assert.equal(match([base, { ...current, step_index: 3 }]), 4)
  assert.equal(match([base, input(4, 'Finish.', 10_199)]), 4)
  assert.equal(match([base, input(4, 'Unrelated.', 10_200)]), 4)
  assert.equal(match([base, input(4, 'Finish.')]), 2)
})

test('a repeated prompt needs a distinct reply, a later timestamp or an expired grace period', () => {
  const prompt = cursor('Continue', input(4, 'Continue', 10_000))
  const retry = input(4, 'Continue', 10_000)
  const match = (steps, text = '', now = 11_000) => reconcileExportedInputOrdinal(prompt, steps, text, now, 1)
  assert.equal(match([retry, reply('Earlier.')], 'Earlier.'), 3)
  assert.equal(match([retry, reply('Earlier.')], 'Later.'), 3)
  assert.equal(match([retry, reply('Later.')], 'Later.'), 2)
  assert.equal(match([retry, input(5, 'Another prompt', 11_000), reply('Later.')], 'Later.'), 3)
  assert.equal(match([input(4, 'Continue', 11_000)]), 3)
  assert.equal(match([input(4, 'Continue', 11_001)]), 2)
  assert.equal(match([retry], '', 20_000), 2)
  assert.equal(match([retry, input(5, 'Continue', 11_500)], '', 20_000), 3)
  assert.equal(match([input(4, 'Continue', 9_999)], '', 20_000), 3)
})

test('an image-only prompt requires a timestamp and cannot claim a text input', () => {
  const prompt = cursor('', input(4, 'Skipped.', 9_000))
  const match = step => reconcileExportedInputOrdinal(prompt, [step], '', 11_000, 1)
  assert.equal(match(input(4, '')), 3)
  assert.equal(match(input(4, 'Text.', 10_200)), 3)
  assert.equal(match(input(4, '<attached_images>image</attached_images>', 10_000)), 2)
})
