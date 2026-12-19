import assert from 'node:assert/strict'
import { test } from 'node:test'
import { applyUpdate, flush, insertCreditNotices, transcript } from '../lib/items.js'

const text = (sessionUpdate, value) => ({ sessionUpdate, content: { type: 'text', text: value } })
const image = { sessionUpdate: 'user_message_chunk', content: { type: 'image', mimeType: 'image/png', data: 'AAAA' } }

function replay(updates) {
  const state = transcript()
  for (const update of updates) applyUpdate(state, update, true)
  flush(state)
  return state
}

const shape = (state) => state.items.map((item) => item.kind === 'notice' ? `notice:${item.text}` : `${item.role}:${item.kind}`)

test('a reloaded credit notice stays ahead of the next turn\'s images, where the live turn ended', () => {
  const state = replay([
    text('user_message_chunk', 'first'),
    text('agent_message_chunk', 'one'),
    image,
    image,
    text('user_message_chunk', 'second'),
    text('agent_message_chunk', 'two'),
  ])
  assert.equal(insertCreditNotices(state, [0.5, 0.25]), true)
  assert.deepEqual(shape(state), [
    'user:text', 'assistant:text', 'notice:Credits: turn 0.50 · session 0.50',
    'user:image', 'user:image', 'user:text', 'assistant:text', 'notice:Credits: turn 0.25 · session 0.75',
  ])
})

test('a text-only turn keeps its reloaded credit notice right before the next user text', () => {
  const state = replay([
    text('user_message_chunk', 'first'),
    text('agent_message_chunk', 'one'),
    text('user_message_chunk', 'second'),
    text('agent_message_chunk', 'two'),
  ])
  assert.equal(insertCreditNotices(state, [0.5, 0.25]), true)
  assert.deepEqual(shape(state), [
    'user:text', 'assistant:text', 'notice:Credits: turn 0.50 · session 0.50',
    'user:text', 'assistant:text', 'notice:Credits: turn 0.25 · session 0.75',
  ])
})
