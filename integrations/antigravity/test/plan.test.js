import assert from 'node:assert/strict'
import { appendFileSync, chmodSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { describe, it, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { LIVE_TOOL_USE_ID, readTranscript, readTranscriptAsync, stepsToItems, stepsToItemsAsync } from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

const FAKE = fileURLToPath(new URL('./fake-acp-stream.mjs', import.meta.url))
const RAW = '11111111-2222-4333-8444-555555555555'
const SESSION = `agy-${RAW}`

const t = (sec) => `2026-12-01T10:00:${String(sec).padStart(2, '0')}.000Z`

function callStep(index, args, { at = t(index), name = 'update_steps', extraCalls = [], beforeCalls = [], liveId } = {}) {
  const tc = liveId ? { [LIVE_TOOL_USE_ID]: liveId, name, args } : { name, args }
  return {
    step_index: index,
    type: 'PLANNER_RESPONSE',
    source: 'MODEL',
    status: 'DONE',
    created_at: at,
    tool_calls: [...beforeCalls, tc, ...extraCalls],
  }
}

function resultStep(index, { at = t(index), status = 'DONE', content = `Created At: ${at}\nCompleted At: ${at}\nOK`, error, liveId } = {}) {
  return {
    ...(liveId ? { [LIVE_TOOL_USE_ID]: liveId } : {}),
    step_index: index,
    type: 'GENERIC',
    source: 'MODEL',
    ...(status !== undefined ? { status } : {}),
    created_at: at,
    content,
    ...(error !== undefined ? { error } : {}),
  }
}

describe('update_steps -> Session.plan mapping', () => {
  it('counts done/skipped/failed/in_progress/pending identically to Claude/Codex PlanInfo semantics', () => {
    const steps = [
      callStep(0, {
        steps: [
          { title: 'Inspect contracts', status: 'done' },
          { title: 'Optional cleanup', status: 'skipped' },
          { title: 'Initial probe', status: 'failed' },
          { title: 'Implement plan sync', status: 'in_progress' },
          { title: 'Secondary active step', status: 'in_progress' },
          { title: 'Verify checks', status: 'pending' },
        ],
      }, { at: t(1) }),
      resultStep(1, { at: t(2) }),
    ]

    for (const opts of [{}, { summaryOnly: true }]) {
      const out = stepsToItems(steps, opts)
      assert.deepEqual(out.plan, {
        done: 1,
        total: 6,
        current: 'Implement plan sync',
        at: t(2),
        items: [
          { text: 'Inspect contracts', status: 'done' },
          { text: 'Optional cleanup', status: 'skipped' },
          { text: 'Initial probe', status: 'failed' },
          { text: 'Implement plan sync', status: 'in_progress' },
          { text: 'Secondary active step', status: 'in_progress' },
          { text: 'Verify checks', status: 'pending' },
        ],
      })
    }
  })

  it('omits current when no step is in_progress (never falls back to pending) and keeps N/N when all done', () => {
    const pendingOnly = [
      callStep(0, {
        steps: [
          { title: 'Step A', status: 'done' },
          { title: 'Step B', status: 'skipped' },
          { title: 'Step C', status: 'pending' },
        ],
      }, { at: t(1) }),
      resultStep(1, { at: t(2) }),
    ]
    const pendingPlan = stepsToItems(pendingOnly, { summaryOnly: true }).plan
    assert.deepEqual(pendingPlan, {
      done: 1,
      total: 3,
      at: t(2),
      items: [
        { text: 'Step A', status: 'done' },
        { text: 'Step B', status: 'skipped' },
        { text: 'Step C', status: 'pending' },
      ],
    })
    assert.equal('current' in pendingPlan, false)

    const allDone = [
      ...pendingOnly,
      callStep(2, {
        steps: [
          { title: 'Step A', status: 'done' },
          { title: 'Step B', status: 'done' },
        ],
      }, { at: t(3) }),
      resultStep(3, { at: t(4) }),
    ]
    const donePlan = stepsToItems(allDone, { summaryOnly: true }).plan
    assert.deepEqual(donePlan, {
      done: 2,
      total: 2,
      at: t(4),
      items: [
        { text: 'Step A', status: 'done' },
        { text: 'Step B', status: 'done' },
      ],
    })
    assert.equal('current' in donePlan, false)
  })

  it('supports JSON-stringified steps from compact transcript.jsonl and default_api:update_steps', () => {
    const encoded = JSON.stringify([
      { title: 'Prepare workspace', status: 'done' },
      { title: 'Run unit tests', status: 'in_progress' },
      { title: 'Open PR', status: 'pending' },
    ])
    const steps = [
      callStep(0, { steps: encoded }, { name: 'default_api:update_steps', at: t(5) }),
      resultStep(1, { at: t(6) }),
    ]
    assert.deepEqual(stepsToItems(steps).plan, {
      done: 1,
      total: 3,
      current: 'Run unit tests',
      at: t(6),
      items: [
        { text: 'Prepare workspace', status: 'done' },
        { text: 'Run unit tests', status: 'in_progress' },
        { text: 'Open PR', status: 'pending' },
      ],
    })
  })

  it('sanitizes whitespace/newlines and rune-safely clips current to <= 120 characters', () => {
    const multiline = [
      callStep(0, {
        steps: [{ title: '\n  First line title  \r\nSecond line ignored\nThird', status: 'in_progress' }],
      }, { at: t(1) }),
      resultStep(1, { at: t(2) }),
    ]
    assert.equal(stepsToItems(multiline).plan.current, 'First line title')

    const exact120 = '🚀'.repeat(120)
    const exactOut = stepsToItems([
      callStep(0, { steps: [{ title: exact120, status: 'in_progress' }] }, { at: t(1) }),
      resultStep(1, { at: t(2) }),
    ]).plan
    assert.equal(exactOut.current, exact120)
    assert.equal([...exactOut.current].length, 120)

    const longEmoji = '🚀'.repeat(125)
    const clipped = stepsToItems([
      callStep(0, { steps: [{ title: longEmoji, status: 'in_progress' }] }, { at: t(1) }),
      resultStep(1, { at: t(2) }),
    ]).plan
    assert.equal([...clipped.current].length, 120)
    assert.equal(clipped.current.endsWith('…'), true)
    assert.equal(clipped.current.isWellFormed(), true)
    assert.equal(clipped.current, '🚀'.repeat(119) + '…')

    const longMixed = '检查计划进度' + 'a'.repeat(150) + '\nignored tail'
    const clippedMixed = stepsToItems([
      callStep(0, { steps: [{ title: longMixed, status: 'in_progress' }] }, { at: t(1) }),
      resultStep(1, { at: t(2) }),
    ]).plan
    assert.equal([...clippedMixed.current].length, 120)
    assert.equal(clippedMixed.current.includes('\n'), false)
    assert.equal(clippedMixed.current.endsWith('…'), true)
    assert.deepEqual(clippedMixed.items, [{ text: clippedMixed.current, status: 'in_progress' }])
  })

  it('caps PlanInfo.items to a 12-step active window while keeping full done/total counts and advances at on item-only changes', () => {
    const rawSteps = Array.from({ length: 18 }, (_, i) => ({
      title: `Step ${i + 1}`,
      status: i < 7 ? 'done' : i === 7 ? 'in_progress' : 'pending',
    }))
    const first = stepsToItems([
      callStep(0, { steps: rawSteps }, { at: t(1) }),
      resultStep(1, { at: t(2) }),
    ]).plan
    assert.equal(first.done, 7)
    assert.equal(first.total, 18)
    assert.equal(first.current, 'Step 8')
    assert.equal(first.items.length, 12)
    // anchor=7 -> start=4 -> Steps 5..16
    assert.deepEqual(first.items[0], { text: 'Step 5', status: 'done' })
    assert.deepEqual(first.items[3], { text: 'Step 8', status: 'in_progress' })
    assert.deepEqual(first.items[11], { text: 'Step 16', status: 'pending' })

    // Changing a non-done step status from pending to skipped updates items and advances at
    const updatedSteps = rawSteps.map((s, i) => (i === 9 ? { ...s, status: 'skipped' } : s))
    const second = stepsToItems([
      callStep(0, { steps: rawSteps }, { at: t(1) }),
      resultStep(1, { at: t(2) }),
      callStep(2, { steps: updatedSteps }, { at: t(5) }),
      resultStep(3, { at: t(6) }),
    ]).plan
    assert.equal(second.at, t(6))
    assert.deepEqual(second.items[5], { text: 'Step 10', status: 'skipped' })
  })

  it('clears an existing plan on confirmed empty update_steps ([] and "[]") and stays empty without churn when no prior plan exists', async () => {
    const valid = [
      callStep(0, {
        steps: [
          { title: 'Step 1', status: 'done' },
          { title: 'Step 2', status: 'in_progress' },
          { title: 'Step 3', status: 'pending' },
        ],
      }, { at: t(1) }),
      resultStep(1, { at: t(2) }),
    ]
    const expectedItems = [
      { text: 'Step 1', status: 'done' },
      { text: 'Step 2', status: 'in_progress' },
      { text: 'Step 3', status: 'pending' },
    ]
    const expected = { done: 1, total: 3, current: 'Step 2', at: t(2), items: expectedItems }

    const clearCases = [
      ['empty array', [callStep(2, { steps: [] }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['empty json string', [callStep(2, { steps: '[]' }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['default_api empty array', [callStep(2, { steps: [] }, { name: 'default_api:update_steps', at: t(3) }), resultStep(3, { at: t(4) })]],
    ]

    for (const [label, suffix] of clearCases) {
      const alone = stepsToItems(suffix)
      assert.equal(alone.plan, undefined, `${label} alone should produce no plan`)
      assert.equal('plan' in alone, false, `${label} alone should omit plan field`)

      const cleared = stepsToItems([...valid, ...suffix])
      assert.equal(cleared.plan, undefined, `${label} must clear existing plan`)
      assert.equal('plan' in cleared, false, `${label} must omit plan field after clearing`)

      const clearedSummary = stepsToItems([...valid, ...suffix], { summaryOnly: true })
      assert.equal(clearedSummary.plan, undefined, `${label} summaryOnly must clear existing plan`)
      assert.equal(clearedSummary.summaryState.plan, undefined, `${label} summaryState must clear plan`)
    }

    // Unconfirmed, failed, or rejected empty update_steps must NOT clear the prior plan
    const rejectedClearCases = [
      ['unconfirmed empty', [callStep(2, { steps: [] }, { at: t(3) })]],
      ['failed empty ERROR', [callStep(2, { steps: [] }, { at: t(3) }), resultStep(3, { at: t(4), status: 'ERROR', error: 'Denied' })]],
      ['cancelled empty', [callStep(2, { steps: [] }, { at: t(3) }), resultStep(3, { at: t(4), status: 'CANCELLED', content: 'Cancelled' })]],
      ['rejected empty success:false', [callStep(2, { steps: [] }, { at: t(3) }), resultStep(3, { at: t(4), content: '{"success":false}' })]],
      ['rejected empty error', [callStep(2, { steps: [] }, { at: t(3) }), resultStep(3, { at: t(4), content: '{"error":"denied"}' })]],
    ]
    for (const [label, suffix] of rejectedClearCases) {
      assert.deepEqual(stepsToItems([...valid, ...suffix]).plan, expected, `${label} must preserve existing plan`)
      assert.deepEqual(stepsToItems([...valid, ...suffix], { summaryOnly: true }).plan, expected, `${label} summaryOnly must preserve existing plan`)
    }

    // After clearing, a new valid plan (even with identical done/total/current) starts fresh with a new timestamp
    const seq = [
      ...valid,
      callStep(2, { steps: [] }, { at: t(3) }),
      resultStep(3, { at: t(4) }),
      callStep(4, {
        steps: [
          { title: 'Step 1', status: 'done' },
          { title: 'Step 2', status: 'in_progress' },
          { title: 'Step 3', status: 'pending' },
        ],
      }, { at: t(9) }),
      resultStep(5, { at: t(10) }),
    ]
    assert.deepEqual(stepsToItems(seq).plan, { done: 1, total: 3, current: 'Step 2', at: t(10), items: expectedItems })

    // Incremental summaryState split after valid plan and between empty call and result
    const prefixBeforeClear = stepsToItems(seq.slice(0, 2), { summaryOnly: true })
    const resumedCleared = await stepsToItemsAsync(seq.slice(0, 4), { summaryOnly: true, startIndex: 2, summaryState: prefixBeforeClear.summaryState })
    assert.equal(resumedCleared.plan, undefined)
    assert.deepEqual(prefixBeforeClear.summaryState.plan, expected)

    const prefixPendingClear = stepsToItems(seq.slice(0, 3), { summaryOnly: true })
    assert.deepEqual(prefixPendingClear.plan, expected)
    const resumedAfterPendingClear = await stepsToItemsAsync(seq.slice(0, 4), { summaryOnly: true, startIndex: 3, summaryState: prefixPendingClear.summaryState })
    assert.equal(resumedAfterPendingClear.plan, undefined)

    // Incremental cacheKey path clearing prior cached plan
    const cacheKey = 'plan-cache-key-clear-test'
    assert.deepEqual(stepsToItems(seq.slice(0, 2), { cacheKey, immutablePrefix: 2 }).plan, expected)
    const cachedCleared = stepsToItems(seq.slice(0, 4), { cacheKey, immutablePrefix: 4 })
    assert.equal(cachedCleared.plan, undefined)
    assert.equal('plan' in cachedCleared, false)
  })

  it('never overwrites or clears an existing valid plan on malformed, partially invalid, unconfirmed, failed, or non-plan calls', () => {
    const valid = [
      callStep(0, {
        steps: [
          { title: 'Step 1', status: 'done' },
          { title: 'Step 2', status: 'in_progress' },
          { title: 'Step 3', status: 'pending' },
        ],
      }, { at: t(1) }),
      resultStep(1, { at: t(2) }),
    ]
    const expected = {
      done: 1,
      total: 3,
      current: 'Step 2',
      at: t(2),
      items: [
        { text: 'Step 1', status: 'done' },
        { text: 'Step 2', status: 'in_progress' },
        { text: 'Step 3', status: 'pending' },
      ],
    }

    const badCases = [
      ['missing steps field', [callStep(2, {}, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['null steps field', [callStep(2, { steps: null }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['corrupted json string', [callStep(2, { steps: '[{"title":' }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['json string object', [callStep(2, { steps: '{}' }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['non-array steps', [callStep(2, { steps: { title: 'x', status: 'done' } }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['null args', [callStep(2, null, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['blank title item', [callStep(2, { steps: [{ title: '   ', status: 'done' }] }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['partially invalid blank title', [callStep(2, { steps: [{ title: 'Valid', status: 'done' }, { title: '   ', status: 'pending' }] }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['partially invalid unknown status', [callStep(2, { steps: [{ title: 'Valid', status: 'done' }, { title: 'Bad', status: 'bogus' }] }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['non-object item', [callStep(2, { steps: [null] }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['unknown status', [callStep(2, { steps: [{ title: 'Step X', status: 'bogus' }] }, { at: t(3) }), resultStep(3, { at: t(4) })]],
      ['other tool with empty steps', [callStep(2, { steps: [] }, { name: 'read_file', at: t(3) }), resultStep(3, { at: t(4) })]],
      ['unconfirmed call', [callStep(2, { steps: [{ title: 'Unconfirmed', status: 'in_progress' }] }, { at: t(3) })]],
      ['failed status ERROR', [callStep(2, { steps: [{ title: 'Err', status: 'in_progress' }] }, { at: t(3) }), resultStep(3, { at: t(4), status: 'ERROR', error: 'Denied' })]],
      ['cancelled status', [callStep(2, { steps: [{ title: 'Cancel', status: 'in_progress' }] }, { at: t(3) }), resultStep(3, { at: t(4), status: 'CANCELLED', content: 'Cancelled' })]],
      ['still running status', [callStep(2, { steps: [{ title: 'Run', status: 'in_progress' }] }, { at: t(3) }), resultStep(3, { at: t(4), status: 'RUNNING', content: '' })]],
      ['rejected json success:false', [callStep(2, { steps: [{ title: 'Rej', status: 'in_progress' }] }, { at: t(3) }), resultStep(3, { at: t(4), content: `Created At: ${t(4)}\nCompleted At: ${t(4)}\n{"success":false}` })]],
      ['rejected json error', [callStep(2, { steps: [{ title: 'Rej2', status: 'in_progress' }] }, { at: t(3) }), resultStep(3, { at: t(4), content: '{"error":"policy denied"}' })]],
    ]

    for (const [label, suffix] of badCases) {
      assert.equal(stepsToItems(suffix).plan, undefined, `${label} alone should produce no plan`)
      assert.deepEqual(stepsToItems([...valid, ...suffix]).plan, expected, `${label} must preserve existing plan`)
      assert.deepEqual(stepsToItems([...valid, ...suffix], { summaryOnly: true }).plan, expected, `${label} summaryOnly must preserve existing plan`)
    }
  })

  it('keeps at stable on identical updates, advances on changes, handles parallel tools, SYSTEM_MESSAGE, and incremental caching', async () => {
    const seq = [
      callStep(0, {
        steps: [
          { title: 'Read docs', status: 'in_progress' },
          { title: 'Code fix', status: 'pending' },
        ],
      }, {
        at: t(1),
        beforeCalls: [{ name: 'read_file', args: { Path: '/tmp/a.js' } }],
        extraCalls: [{ name: 'run_command', args: { CommandLine: 'false' } }],
      }),
      { step_index: 1, type: 'SYSTEM_MESSAGE', content: 'background notice', created_at: t(2) },
      resultStep(2, { at: t(2), content: 'file contents' }),
      resultStep(3, { at: t(3), content: 'OK' }),
      resultStep(4, { at: t(4), status: 'ERROR', error: 'exit 1' }),
      // Identical effective plan at later time -> at must NOT move
      callStep(5, {
        steps: [
          { title: 'Read docs', status: 'in_progress' },
          { title: 'Code fix', status: 'pending' },
        ],
      }, { at: t(10) }),
      resultStep(6, { at: t(11) }),
      // Next iteration advances done & current -> at moves (falls back to callAt when result has no created_at)
      callStep(7, {
        steps: [
          { title: 'Read docs', status: 'done' },
          { title: 'Code fix', status: 'in_progress' },
        ],
      }, { at: t(20) }),
      { step_index: 8, type: 'GENERIC', source: 'MODEL', status: 'DONE', content: 'OK' },
    ]

    const p1 = {
      done: 0,
      total: 2,
      current: 'Read docs',
      at: t(3),
      items: [
        { text: 'Read docs', status: 'in_progress' },
        { text: 'Code fix', status: 'pending' },
      ],
    }
    const p2 = {
      done: 1,
      total: 2,
      current: 'Code fix',
      at: t(20),
      items: [
        { text: 'Read docs', status: 'done' },
        { text: 'Code fix', status: 'in_progress' },
      ],
    }
    assert.deepEqual(stepsToItems(seq.slice(0, 5)).plan, p1)
    assert.deepEqual(stepsToItems(seq.slice(0, 7)).plan, p1)
    assert.deepEqual(stepsToItems(seq).plan, p2)

    // Incremental summaryState split right between PLANNER_RESPONSE (index 7) and GENERIC (index 8)
    const prefix = stepsToItems(seq.slice(0, 8), { summaryOnly: true })
    assert.deepEqual(prefix.plan, p1)
    const resumed = await stepsToItemsAsync(seq, { summaryOnly: true, startIndex: 8, summaryState: prefix.summaryState })
    assert.deepEqual(resumed.plan, p2)
    // Re-verifying prefix summaryState was not mutated by resumed run
    assert.deepEqual(prefix.summaryState.plan, p1)

    // Incremental cacheKey path
    const cacheKey = 'plan-cache-key-test'
    const firstCached = stepsToItems(seq.slice(0, 8), { cacheKey, immutablePrefix: 8 })
    assert.deepEqual(firstCached.plan, p1)
    const secondCached = stepsToItems(seq, { cacheKey, immutablePrefix: seq.length })
    assert.deepEqual(secondCached.plan, p2)
  })

  it('replays update_steps from transcript.jsonl and transcript_full.jsonl on disk', async () => {
    const brainDir = mkdtempSync(join(tmpdir(), 'agy-plan-transcript-'))
    try {
      const logsDir = join(brainDir, '.system_generated', 'logs')
      mkdirSync(logsDir, { recursive: true })
      const stepsPayload = [
        { title: 'Clone repo', status: 'done' },
        { title: 'Write tests', status: 'in_progress' },
        { title: 'Push PR', status: 'pending' },
      ]
      const compactLines = [
        { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: t(0), content: 'Ship it' },
        callStep(1, { steps: JSON.stringify(stepsPayload) }, { at: t(1) }),
        resultStep(2, { at: t(2) }),
      ]
      writeFileSync(join(logsDir, 'transcript.jsonl'), compactLines.map((s) => JSON.stringify(s)).join('\n') + '\n')

      const expectedReplay = {
        done: 1,
        total: 3,
        current: 'Write tests',
        at: t(2),
        items: [
          { text: 'Clone repo', status: 'done' },
          { text: 'Write tests', status: 'in_progress' },
          { text: 'Push PR', status: 'pending' },
        ],
      }
      const syncRead = readTranscript(brainDir, false)
      assert.deepEqual(stepsToItems(syncRead.steps, { summaryOnly: true }).plan, expectedReplay)

      const fullLines = [
        { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: t(0), content: 'Ship it' },
        callStep(1, { steps: stepsPayload }, { at: t(1) }),
        resultStep(2, { at: t(2) }),
      ]
      writeFileSync(join(logsDir, 'transcript_full.jsonl'), fullLines.map((s) => JSON.stringify(s)).join('\n') + '\n')
      const asyncRead = await readTranscriptAsync(brainDir, true)
      assert.deepEqual((await stepsToItemsAsync(asyncRead.steps, { summaryOnly: true })).plan, expectedReplay)

      // Appending a confirmed empty update_steps clears the replayed plan on both compact and full transcripts
      const clearCompact = [
        ...compactLines,
        callStep(3, { steps: '[]' }, { at: t(3) }),
        resultStep(4, { at: t(4) }),
      ]
      writeFileSync(join(logsDir, 'transcript.jsonl'), clearCompact.map((s) => JSON.stringify(s)).join('\n') + '\n')
      assert.equal(stepsToItems(readTranscript(brainDir, false).steps, { summaryOnly: true }).plan, undefined)

      const clearFull = [
        ...fullLines,
        callStep(3, { steps: [] }, { at: t(3) }),
        resultStep(4, { at: t(4) }),
      ]
      writeFileSync(join(logsDir, 'transcript_full.jsonl'), clearFull.map((s) => JSON.stringify(s)).join('\n') + '\n')
      assert.equal((await stepsToItemsAsync((await readTranscriptAsync(brainDir, true)).steps, { summaryOnly: true })).plan, undefined)
    } finally {
      rmSync(brainDir, { recursive: true, force: true })
    }
  })
})

async function runtimeFixture(tctx) {
  const directory = mkdtempSync(join(tmpdir(), 'agy-plan-live-'))
  writeFileSync(join(directory, 'updates.jsonl'), '')
  writeFileSync(join(directory, 'calls.jsonl'), '')
  const win = process.platform === 'win32'
  const binary = join(directory, 'agy')
  writeFileSync(binary, `#!/bin/sh\nexec '${process.execPath}' '${FAKE}' '${directory}' "$@"\n`)
  chmodSync(binary, 0o700)
  mkdirSync(join(directory, 'config/brain', RAW), { recursive: true })
  const node = await startFakeNode(tctx)
  const runtime = createAgyRuntime({
    ...(win ? { agyBin: process.execPath, agyArgs: [FAKE, directory, 'acp'] } : { agyBin: binary }),
    agyDir: join(directory, 'config'),
    home: directory,
    socketPath: node.path,
    log: () => {},
  })
  tctx.after(async () => {
    await runtime.stop()
    rmSync(directory, { recursive: true, force: true })
  })
  runtime.start()
  await node.ready
  const update = (value) => appendFileSync(join(directory, 'updates.jsonl'), `${JSON.stringify(value)}\n`)
  const row = () => node.last('runtime.sessions')?.sessions.find((s) => s.session_id === SESSION)
  return { node, directory, update, row }
}

test('AGY companion publishes Session.plan from live ACP update_steps, preserves across invalid/failed calls, and clears on empty steps', { timeout: 20_000 }, async (tctx) => {
  const { node, directory, update, row } = await runtimeFixture(tctx)
  await node.peer.call('session.start', { cwd: directory })
  await until('initial session listed', () => !!row(), 5_000)
  assert.equal(row().plan, undefined)

  // Start a live turn (session NOT watched, proving plan updates still push runtime.sessions immediately)
  await node.peer.call('session.send', { session_id: SESSION, text: 'Build feature' })

  // Empty update_steps when there is no prior plan keeps plan omitted
  update({ sessionUpdate: 'tool_call', toolCallId: 'plan-init-empty', name: 'update_steps', rawInput: { steps: [] }, status: 'in_progress' })
  update({ sessionUpdate: 'tool_call_update', toolCallId: 'plan-init-empty', status: 'completed', rawOutput: 'OK' })

  // Parallel tool calls: a slow run_command plus update_steps
  update({ sessionUpdate: 'tool_call', toolCallId: 'cmd-1', name: 'run_command', rawInput: { CommandLine: 'echo hi' }, status: 'in_progress' })
  update({
    sessionUpdate: 'tool_call',
    toolCallId: 'plan-1',
    name: 'update_steps',
    rawInput: {
      steps: [
        { title: 'Design schema', status: 'done' },
        { title: 'Implement mapper', status: 'in_progress' },
        { title: 'Verify tests', status: 'pending' },
      ],
    },
    status: 'in_progress',
  })
  // Confirm the tool call
  update({ sessionUpdate: 'tool_call_update', toolCallId: 'plan-1', status: 'completed', rawOutput: 'OK' })

  const first = await until('first live plan published', () => row()?.plan?.total === 3 && row().plan, 5_000)
  assert.equal(first.done, 1)
  assert.equal(first.total, 3)
  assert.equal(first.current, 'Implement mapper')
  assert.equal(Number.isFinite(Date.parse(first.at)), true)

  // Failed, rejected, malformed, and failed-empty live update_steps must NOT overwrite or clear the valid plan
  update({
    sessionUpdate: 'tool_call',
    toolCallId: 'plan-fail',
    name: 'update_steps',
    rawInput: { steps: [{ title: 'Should not appear', status: 'in_progress' }] },
    status: 'in_progress',
  })
  update({ sessionUpdate: 'tool_call_update', toolCallId: 'plan-fail', status: 'failed', rawOutput: 'Permission denied' })
  update({
    sessionUpdate: 'tool_call',
    toolCallId: 'plan-rej',
    name: 'update_steps',
    rawInput: { steps: [{ title: 'Rejected', status: 'in_progress' }] },
    status: 'in_progress',
  })
  update({ sessionUpdate: 'tool_call_update', toolCallId: 'plan-rej', status: 'completed', rawOutput: { success: false } })
  update({
    sessionUpdate: 'tool_call',
    toolCallId: 'plan-bad',
    name: 'update_steps',
    rawInput: { steps: [{ title: 'Ok', status: 'done' }, { title: '   ', status: 'pending' }] },
    status: 'in_progress',
  })
  update({ sessionUpdate: 'tool_call_update', toolCallId: 'plan-bad', status: 'completed', rawOutput: 'OK' })
  update({
    sessionUpdate: 'tool_call',
    toolCallId: 'plan-empty-fail',
    name: 'update_steps',
    rawInput: { steps: [] },
    status: 'in_progress',
  })
  update({ sessionUpdate: 'tool_call_update', toolCallId: 'plan-empty-fail', status: 'failed', rawOutput: 'Denied' })

  // Next valid update_steps where rawInput arrives via tool_call_update before completion
  update({ sessionUpdate: 'tool_call', toolCallId: 'plan-2', name: 'update_steps', rawInput: {}, status: 'pending' })
  update({
    sessionUpdate: 'tool_call_update',
    toolCallId: 'plan-2',
    status: 'in_progress',
    rawInput: {
      steps: [
        { title: 'Design schema', status: 'done' },
        { title: 'Implement mapper', status: 'done' },
        { title: 'Verify tests', status: 'in_progress' },
      ],
    },
  })
  update({ sessionUpdate: 'tool_call_update', toolCallId: 'plan-2', status: 'completed', rawOutput: 'OK' })

  const second = await until('second live plan published', () => row()?.plan?.done === 2 && row().plan, 5_000)
  assert.equal(second.done, 2)
  assert.equal(second.total, 3)
  assert.equal(second.current, 'Verify tests')
  assert.deepEqual(second.items, [
    { text: 'Design schema', status: 'done' },
    { text: 'Implement mapper', status: 'done' },
    { text: 'Verify tests', status: 'in_progress' },
  ])
  assert.equal(Number.isFinite(Date.parse(second.at)), true)

  // Confirmed empty update_steps clears the prior live plan immediately
  update({
    sessionUpdate: 'tool_call',
    toolCallId: 'plan-clear',
    name: 'update_steps',
    rawInput: { steps: [] },
    status: 'in_progress',
  })
  update({ sessionUpdate: 'tool_call_update', toolCallId: 'plan-clear', status: 'completed', rawOutput: 'OK' })

  await until('live plan cleared by empty update_steps', () => row() && row().plan === undefined, 5_000)
  assert.equal('plan' in row(), false)

  // A subsequent valid update_steps restores Session.plan after clearing
  update({
    sessionUpdate: 'tool_call',
    toolCallId: 'plan-3',
    name: 'update_steps',
    rawInput: { steps: [{ title: 'Follow-up check', status: 'in_progress' }] },
    status: 'completed',
    rawOutput: 'OK',
  })
  const third = await until('restored live plan published', () => row()?.plan?.total === 1 && row().plan, 5_000)
  assert.equal(third.done, 0)
  assert.equal(third.total, 1)
  assert.equal(third.current, 'Follow-up check')

  // Finish the turn cleanly
  update({ sessionUpdate: 'tool_call_update', toolCallId: 'cmd-1', status: 'completed', rawOutput: 'hi' })
  update({ sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'Done.' } })
  update({ finish: true })
})

test('AGY companion publishes Session.plan from historical transcript replay on listSessions', { timeout: 20_000 }, async (tctx) => {
  const { node, directory, row } = await runtimeFixture(tctx)
  const logs = join(directory, 'config', 'brain', RAW, '.system_generated', 'logs')
  mkdirSync(logs, { recursive: true })
  const replaySteps = [
    { step_index: 0, type: 'USER_INPUT', source: 'USER_EXPLICIT', status: 'DONE', created_at: t(0), content: 'Replay me' },
    callStep(1, {
      steps: JSON.stringify([
        { title: 'Step 1', status: 'done' },
        { title: 'Step 2', status: 'skipped' },
        { title: 'Step 3', status: 'in_progress' },
      ]),
    }, { at: t(1) }),
    resultStep(2, { at: t(2) }),
  ]
  writeFileSync(join(logs, 'transcript.jsonl'), replaySteps.map((s) => JSON.stringify(s)).join('\n') + '\n')

  await node.peer.call('session.watch', { session_id: SESSION }).catch(() => {})
  const listed = await until('historical transcript plan listed', () => row()?.plan?.total === 3 && row(), 5_000)
  assert.deepEqual(listed.plan, {
    done: 1,
    total: 3,
    current: 'Step 3',
    at: t(2),
    items: [
      { text: 'Step 1', status: 'done' },
      { text: 'Step 2', status: 'skipped' },
      { text: 'Step 3', status: 'in_progress' },
    ],
  })
})

test('parallel update_steps results pair by step_index instead of FIFO', () => {
  // 1. Sibling run_command (step 2) still running while update_steps (step 3) already succeeded.
  const planSecond = [
    callStep(
      1,
      { steps: [{ title: 'Track parallel plan', status: 'in_progress' }] },
      { at: t(1), beforeCalls: [{ name: 'run_command', args: { CommandLine: 'sleep 10' } }] },
    ),
    resultStep(3, { at: t(3) }),
  ]
  for (const opts of [{}, { summaryOnly: true }]) {
    const out = stepsToItems(planSecond, opts)
    assert.deepEqual(out.plan, {
      done: 0,
      total: 1,
      current: 'Track parallel plan',
      at: t(3),
      items: [{ text: 'Track parallel plan', status: 'in_progress' }],
    })
  }

  // 2. update_steps (step 2) still running while sibling run_command (step 3) succeeded:
  // must NOT prematurely apply the unconfirmed plan using step 3's result.
  const planFirst = [
    callStep(
      1,
      { steps: [{ title: 'Pending plan', status: 'in_progress' }] },
      { at: t(1), extraCalls: [{ name: 'run_command', args: { CommandLine: 'echo hi' } }] },
    ),
    resultStep(3, { at: t(3) }),
  ]
  for (const opts of [{}, { summaryOnly: true }]) {
    const out = stepsToItems(planFirst, opts)
    assert.equal(out.plan, undefined)
  }
})

test('update_steps projects TodoWrite tool_use and confirmed plan_snapshot on tool_result, and RequestFeedback maps to ExitPlanMode', () => {
  const steps = [
    callStep(0, {
      steps: [
        { title: 'Inspect files', status: 'done' },
        { title: 'Edit parser', status: 'in_progress' },
        { title: 'Optional cleanup', status: 'skipped' },
      ],
    }, { at: t(1) }),
    resultStep(1, { at: t(2) }),
    callStep(2, { steps: [{ title: 'Rejected', status: 'pending' }] }, { at: t(3) }),
    resultStep(3, { at: t(4), status: 'ERROR', error: 'Denied' }),
    callStep(4, { steps: [] }, { at: t(5) }),
    resultStep(5, { at: t(6) }),
    {
      step_index: 6,
      type: 'PLANNER_RESPONSE',
      source: 'MODEL',
      status: 'DONE',
      created_at: t(7),
      tool_calls: [{
        name: 'write_file',
        args: {
          Path: '/tmp/implementation_plan.md',
          Content: '# Plan\n\n1. Ship fix',
          ArtifactMetadata: { RequestFeedback: true, Summary: 'Plan', UserFacing: true },
        },
      }],
    },
  ]

  const out = stepsToItems(steps)
  const uses = out.items.filter((it) => it.kind === 'tool_use')
  const results = out.items.filter((it) => it.kind === 'tool_result')

  assert.equal(uses[0].tool_name, 'TodoWrite')
  assert.deepEqual(uses[0].tool_input, {
    todos: [
      { content: 'Inspect files', status: 'completed' },
      { content: 'Edit parser', status: 'in_progress' },
      { content: 'Optional cleanup', status: 'pending' },
    ],
  })
  assert.deepEqual(results[0].plan_snapshot, {
    items: [
      { id: 'todo:0', subject: 'Inspect files', status: 'completed' },
      { id: 'todo:1', subject: 'Edit parser', status: 'in_progress' },
      { id: 'todo:2', subject: 'Optional cleanup', status: 'pending' },
    ],
    done: 1,
    total: 3,
    current: 'Edit parser',
  })

  // Failed update_steps must not attach plan_snapshot.
  assert.equal(results[1].plan_snapshot, undefined)

  // Confirmed empty update_steps emits an empty snapshot so clients clear the plan pill.
  assert.deepEqual(results[2].plan_snapshot, { items: [], done: 0, total: 0 })

  // RequestFeedback artifact write maps to ExitPlanMode with plan markdown.
  assert.equal(uses[3].tool_name, 'ExitPlanMode')
  assert.equal(uses[3].tool_input.plan, '# Plan\n\n1. Ship fix')
})
