import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createQueueJournal } from '../lib/queue-journal.js'

function fixture(initial) {
  let snapshot = JSON.stringify(initial), fail = false
  const open = (owner = 'a') => createQueueJournal({
    owner, read: () => snapshot && JSON.parse(snapshot),
    write(id, json) { if (fail) throw new Error('disk full'); snapshot = json },
    validMarker: marker => Number.isSafeInteger(marker?.cursor),
    validEcho: echo => Number.isSafeInteger(echo?.index),
  })
  return { open, failing: next => { fail = next }, snapshot: () => snapshot }
}

test('a dequeue is not a receipt and an edit cannot discard an in-flight prompt', () => {
  const { open, snapshot } = fixture()
  const queue = open()
  const a = { text: 'Same', images: [], clientMsgId: 'one', env: { secret: 'not-stored' } }
  const b = { text: 'Same', images: [], clientMsgId: 'two' }
  const c = { text: '', images: [{ mime: 'image/png', data: 'aW1hZ2U=' }], clientMsgId: 'three' }
  queue.replace('s', [], [a, b, c])
  queue.replace('s', [b, c], [c])
  assert.doesNotMatch(snapshot(), /not-stored/)
  queue.dispatch('s', a, { cursor: 1 })
  const restored = open()
  const inputs = restored.restore('s')
  assert.deepEqual(inputs.map(input => input.clientMsgId), ['one', 'three'])
  assert.equal(restored.lookup('s', 'one'), 'uncertain')
  assert.equal(restored.lookup('s', 'two'), 'withdrawn')
  assert.equal(restored.lookup('s', 'three'), 'waiting')
  restored.confirm('s', new Map(inputs.map((input, i) => [input, { index: i }])))
  assert.equal(restored.lookup('s', 'one'), 'confirmed')
  assert.equal(restored.lookup('s', 'three'), 'waiting')
  assert.deepEqual(open().restore('s'), [c])
})

test('failed dispatch and foreign snapshots leave both memory and disk unchanged', () => {
  const { open, snapshot, failing } = fixture()
  const queue = open(), a = { text: 'Keep', images: [] }
  queue.replace('s', [], [a])
  const prior = snapshot()
  failing(true)
  assert.throws(() => queue.dispatch('s', a, { cursor: 4 }))
  assert.equal(a.dispatch, undefined)
  assert.throws(() => queue.clear('s'))
  assert.deepEqual(queue.state('s').inputs, [a])
  failing(false)
  const other = open('different')
  assert.deepEqual(other.restore('s'), [])
  assert.equal(other.unavailable('s'), true)
  assert.throws(() => other.replace('s', [], []))
  assert.equal(snapshot(), prior)
})

test('the first edit after a restart cannot overwrite an unread queue or another owner', () => {
  const { open, snapshot } = fixture()
  const first = { text: 'First', images: [], clientMsgId: 'one' }
  const next = { text: 'Next', images: [], clientMsgId: 'two' }
  open().replace('s', [], [first])
  const prior = snapshot()
  assert.throws(() => open('other').replace('s', [], [next]))
  assert.equal(snapshot(), prior)
  open().replace('s', [], [next])
  assert.deepEqual(open().restore('s'), [first, next])
  assert.throws(() => open('other').clear('s'))
  open().clear('s')
  const cleared = open()
  assert.deepEqual(cleared.restore('s'), [])
  assert.equal(cleared.lookup('s', 'one'), 'withdrawn')
  assert.equal(cleared.lookup('s', 'two'), 'withdrawn')
})

test('a failed confirmation keeps the dispatch uncertain across a restart', () => {
  const { open, failing } = fixture()
  const queue = open(), input = { text: 'Check', images: [], clientMsgId: 'one' }
  queue.replace('s', [], [input])
  queue.dispatch('s', input, { cursor: 1 })
  failing(true)
  assert.throws(() => queue.confirm('s', new Map([[input, { index: 2 }]])))
  assert.equal(queue.lookup('s', 'one'), 'uncertain')
  const cold = open()
  const [recovered] = cold.restore('s')
  assert.equal(cold.lookup('s', 'one'), 'uncertain')
  failing(false)
  cold.confirm('s', new Map([[recovered, { index: 2 }]]))
  const final = open()
  assert.deepEqual(final.restore('s'), [])
  assert.equal(final.lookup('s', 'one'), 'confirmed')
})

test('amend updates only confirmed receipts with matching ordinal and valid echo', () => {
  const { open } = fixture()
  const queue = open()
  const confirmed = { text: 'First', images: [], clientMsgId: 'one' }
  const withdrawn = { text: 'Drop', images: [], clientMsgId: 'two' }
  queue.replace('s', [], [confirmed, withdrawn])
  queue.replace('s', [withdrawn], [])
  queue.dispatch('s', confirmed, { cursor: 1 })
  queue.confirm('s', new Map([[confirmed, { index: 1, ordinal: 1, tag: 'a' }]]))
  assert.equal(queue.amend('s', new Map([['two', { index: 2, ordinal: 1 }]])), undefined)
  assert.equal(queue.amend('s', new Map([['one', { index: 1, ordinal: 9 }]])), undefined)
  assert.equal(queue.amend('s', new Map([['one', { index: 'bad', ordinal: 1 }]])), undefined)
  assert.deepEqual(queue.amend('s', new Map([['one', { index: 1, ordinal: 1, tag: 'b' }]])), [])
  const reloaded = open()
  reloaded.restore('s')
  assert.equal(reloaded.state('s').receipts.find(r => r.clientMsgId === 'one').echo.tag, 'b')
  assert.equal(reloaded.lookup('s', 'two'), 'withdrawn')
})

test('onceId deduplicates waiting, uncertain, confirmed, and withdrawn inputs without setting clientMsgId', () => {
  const { open, snapshot } = fixture()
  const queue = open()
  const relayA = { text: 'Supervision digest A', images: [], onceId: 'relay-aaa' }
  const relayB = { text: 'Supervision digest B', images: [], onceId: 'relay-bbb' }
  queue.replace('s', [], [relayA, relayB])
  assert.equal(queue.lookup('s', undefined, 'relay-aaa'), 'waiting')
  assert.equal(queue.lookup('s', 'relay-aaa', undefined), undefined, 'onceId must not match clientMsgId namespace')

  queue.replace('s', [relayB], [])
  assert.equal(queue.lookup('s', undefined, 'relay-bbb'), 'withdrawn')

  queue.dispatch('s', relayA, { cursor: 1 })
  const restarted = open()
  const [restoredA] = restarted.restore('s')
  assert.equal(restoredA.onceId, 'relay-aaa')
  assert.equal(restoredA.clientMsgId, undefined)
  assert.equal(restarted.lookup('s', undefined, 'relay-aaa'), 'uncertain')
  assert.equal(restarted.lookup('s', undefined, 'relay-bbb'), 'withdrawn')

  restarted.confirm('s', new Map([[restoredA, { index: 1, ordinal: 1 }]]))
  const afterConfirm = open()
  assert.deepEqual(afterConfirm.restore('s'), [])
  assert.equal(afterConfirm.lookup('s', undefined, 'relay-aaa'), 'confirmed')
  assert.equal(afterConfirm.state('s').receipts.find(r => r.onceId === 'relay-aaa').clientMsgId, undefined)
  assert.doesNotMatch(snapshot(), /"clientMsgId":"relay-aaa"/)
})

test('v1 rollback can still read and edit a queue after relay confirmation and withdrawal', () => {
  const legacy = { version: 1, owner: 'a', id: 's', inputs: [], receipts: [{ clientMsgId: 'old' }] }
  const { open, snapshot } = fixture(legacy)
  const queue = open()
  const a = { text: 'First', images: [], onceId: 'sent' }
  const b = { text: 'Second', images: [], onceId: 'removed' }
  const kept = { text: 'Third', images: [], clientMsgId: 'owner' }
  queue.replace('s', [], [a, b, kept])
  queue.replace('s', [b], [])
  queue.dispatch('s', a, { cursor: 1 })
  queue.confirm('s', new Map([[a, { index: 2 }]]))
  const disk = JSON.parse(snapshot())
  // Before onceId, v1 rejected the entire journal if any receipt failed this check.
  assert.equal(disk.version, 1)
  assert.ok(disk.receipts.every(r => typeof r?.clientMsgId === 'string' &&
    (r.echo === undefined || Number.isSafeInteger(r.echo?.index))))
  assert.deepEqual(disk.receipts, legacy.receipts)
  const restored = open()
  assert.deepEqual(restored.restore('s'), [kept])
  assert.equal(restored.unavailable('s'), false)
  assert.equal(restored.lookup('s', 'old'), 'withdrawn')
  assert.equal(restored.lookup('s', undefined, 'sent'), 'confirmed')
  assert.equal(restored.lookup('s', undefined, 'removed'), 'withdrawn')
  // A legacy writer retains the fields it knows and can edit the remaining owner input.
  const upgraded = fixture({ ...legacy, inputs: disk.inputs, receipts: disk.receipts }).open()
  upgraded.clear('s')
  assert.equal(upgraded.lookup('s', 'owner'), 'withdrawn')
})

test('mixed v1 receipts migrate on save and share one FIFO limit across restarts', () => {
  const receipts = Array.from({ length: 512 }, (_, i) => i % 2 ? { clientMsgId: String(i) } : { onceId: String(i) })
  const { open, snapshot } = fixture({ version: 1, owner: 'a', id: 's', inputs: [], receipts })
  const first = open()
  first.restore('s')
  assert.equal(first.lookup('s', undefined, '0'), 'withdrawn')
  first.replace('s', [], [{ text: 'wait', images: [], onceId: 'next' }])
  const disk = JSON.parse(snapshot())
  assert.equal(disk.receipts.length, 256)
  assert.equal(disk.onceReceipts.length, 256)
  const second = open()
  second.clear('s')
  const third = open()
  third.restore('s')
  assert.deepEqual(third.state('s').receipts, [...receipts.slice(1), { onceId: 'next' }])
  const invalid = fixture({ ...disk, onceReceipts: [...disk.onceReceipts, disk.onceReceipts[0]] }).open()
  invalid.restore('s')
  assert.equal(invalid.unavailable('s'), true)
})
