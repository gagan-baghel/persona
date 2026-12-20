import assert from 'node:assert/strict'
import { chmodSync, lstatSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createAgyRuntime } from '../lib/runtime.js'

const FAKE = fileURLToPath(new URL('./fake-acp-stream.mjs', import.meta.url))
const STARTED = '11111111-2222-4333-8444-555555555555'
const NATIVE = 'aaaaaaaa-1111-4222-8333-444444444444'

function writeTranscript(configDir, rawId, text) {
  const logs = join(configDir, 'brain', rawId, '.system_generated/logs')
  mkdirSync(logs, { recursive: true })
  writeFileSync(join(logs, 'transcript.jsonl'), [
    { step_index: 0, source: 'USER_EXPLICIT', type: 'USER_INPUT', status: 'DONE', content: text },
    { step_index: 1, source: 'MODEL', type: 'PLANNER_RESPONSE', status: 'DONE', content: 'Done.' },
  ].map((row) => JSON.stringify(row)).join('\n') + '\n')
}

function fixture(t) {
  const directory = mkdtempSync(join(tmpdir(), 'agy-rename-'))
  const updatesPath = join(directory, 'updates.jsonl')
  writeFileSync(updatesPath, '')
  writeFileSync(join(directory, 'calls.jsonl'), '')
  const binary = join(directory, 'agy')
  writeFileSync(binary, `#!/bin/sh\nexec '${process.execPath}' '${FAKE}' '${directory}' "$@"\n`)
  chmodSync(binary, 0o700)
  const configDir = join(directory, 'config')
  mkdirSync(join(configDir, 'brain', STARTED), { recursive: true })
  writeTranscript(configDir, NATIVE, 'Greeting and quick hello')
  const runtimes = []
  t.after(async () => {
    for (const runtime of runtimes) await runtime.stop()
    rmSync(directory, { recursive: true, force: true })
  })
  const start = async () => {
    const node = await startFakeNode(t)
    const runtime = createAgyRuntime({ agyBin: binary, agyDir: configDir, home: directory, socketPath: node.path, exportPollMs: 40, log: () => {} })
    runtimes.push(runtime)
    runtime.start()
    await node.ready
    return { node, runtime }
  }
  const rows = (node) => new Map((node.last('runtime.sessions')?.sessions ?? []).map((row) => [row.session_id, row]))
  return { directory, configDir, updatesPath, start, rows }
}

test('AGY manual rename sets title_manual/title_source, resists session_info_update, and persists for native & Persona sessions', { timeout: 30_000 }, async (t) => {
  const f = fixture(t)
  let { node, runtime } = await f.start()
  await node.peer.call('session.start', { cwd: f.directory })
  await until('both sessions listed', () => {
    const rows = f.rows(node)
    return rows.has(`agy-${STARTED}`) && rows.has(`agy-${NATIVE}`)
  })
  assert.equal(f.rows(node).get(`agy-${NATIVE}`).agy_native, true)

  // Rename both the Persona-started session and the native/terminal-started session.
  await node.peer.call('session.rename', { session_id: `agy-${STARTED}`, title: '  Custom Started  ' })
  await node.peer.call('session.rename', { session_id: `agy-${NATIVE}`, title: '  Custom Native  ' })

  const afterRename = await until('manual titles pushed', () => {
    const rows = f.rows(node)
    return rows.get(`agy-${STARTED}`)?.title === 'Custom Started' && rows.get(`agy-${NATIVE}`)?.title === 'Custom Native' && rows
  })
  assert.equal(afterRename.get(`agy-${STARTED}`).title_manual, true)
  assert.equal(afterRename.get(`agy-${STARTED}`).title_source, 'manual')
  assert.equal(afterRename.get(`agy-${NATIVE}`).title_manual, true)
  assert.equal(afterRename.get(`agy-${NATIVE}`).title_source, 'manual')
  assert.equal(afterRename.get(`agy-${NATIVE}`).agy_native, true, 'renaming must not clear agy_native')
  assert.equal(afterRename.get(`agy-${NATIVE}`).started_by_persona, undefined)

  const titleFile = join(f.configDir, 'brain', NATIVE, '.persona-title')
  assert.ok(lstatSync(titleFile).isFile())
  if (process.platform !== 'win32') assert.equal(lstatSync(titleFile).mode & 0o777, 0o600)

  // A subsequent ACP session_info_update auto-title must not overwrite the manual title.
  writeFileSync(f.updatesPath, [
    JSON.stringify({ sessionUpdate: 'session_info_update', title: 'Auto Overwrite Title' }),
    JSON.stringify({ sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'Reply.' } }),
  ].join('\n') + '\n')
  await node.peer.call('session.send', { session_id: `agy-${STARTED}`, text: 'Ping' })
  await until('turn processed without overwriting manual title', () => {
    const row = f.rows(node).get(`agy-${STARTED}`)
    return row && row.title === 'Custom Started' && row.title_manual === true
  })
  assert.equal(f.rows(node).get(`agy-${STARTED}`).title, 'Custom Started')

  // Across companion restart, both manual titles and provenance persist cleanly.
  await runtime.stop();
  ({ node, runtime } = await f.start())
  const restarted = await until('restarted sessions listed', () => {
    const rows = f.rows(node)
    return rows.has(`agy-${STARTED}`) && rows.has(`agy-${NATIVE}`) && rows
  })
  assert.equal(restarted.get(`agy-${STARTED}`).title, 'Custom Started')
  assert.equal(restarted.get(`agy-${STARTED}`).title_manual, true)
  assert.equal(restarted.get(`agy-${STARTED}`).title_source, 'manual')
  assert.equal(restarted.get(`agy-${STARTED}`).started_by_persona, true)
  assert.equal(restarted.get(`agy-${NATIVE}`).title, 'Custom Native')
  assert.equal(restarted.get(`agy-${NATIVE}`).title_manual, true)
  assert.equal(restarted.get(`agy-${NATIVE}`).title_source, 'manual')
  assert.equal(restarted.get(`agy-${NATIVE}`).agy_native, true)
  assert.equal(restarted.get(`agy-${NATIVE}`).started_by_persona, undefined)
})

test('AGY rename creates missing brain dir for metadata-only native sessions and normalizes multiline/oversized titles', { timeout: 30_000 }, async (t) => {
  const f = fixture(t)
  const metaOnly = 'cccccccc-1111-4222-8333-444444444444'
  const cacheDir = join(f.configDir, 'cache')
  mkdirSync(cacheDir, { recursive: true })
  writeFileSync(join(cacheDir, 'conversation_metadata.json'), JSON.stringify({
    conversations: {
      [metaOnly]: {
        summary: { ID: metaOnly, Title: 'Initial Meta Title', Preview: 'Hello', NumSteps: 1, WorkspaceURIs: [`file://${f.directory}`] },
        is_internal: false,
        last_modified_time: new Date().toISOString(),
      },
    },
  }))

  let { node, runtime } = await f.start()
  const hugeTitle = `  Line1\n\tLine2  ${'😀'.repeat(1100)}  `
  const expected = [...`Line1 Line2 ${'😀'.repeat(1100)}`].slice(0, 1000).join('').trim()
  await node.peer.call('session.rename', { session_id: `agy-${metaOnly}`, title: hugeTitle })

  const titleFile = join(f.configDir, 'brain', metaOnly, '.persona-title')
  assert.ok(lstatSync(titleFile).isFile(), 'brain dir and .persona-title created for metadata-only native conversation')
  assert.ok(lstatSync(titleFile).size <= 4096, 'persisted .persona-title stays within restorePersonaTitle 4096 B bound')
  writeTranscript(f.configDir, metaOnly, 'Hello')

  await runtime.stop();
  ({ node, runtime } = await f.start())
  const restarted = await until('metadata-only native session listed after restart', () => {
    const row = f.rows(node).get(`agy-${metaOnly}`)
    return row && row.title === expected && row
  })
  assert.equal(restarted.title, expected)
  assert.equal(restarted.title_manual, true)
  assert.equal(restarted.title_source, 'manual')
  assert.equal(restarted.agy_native, true)
})
