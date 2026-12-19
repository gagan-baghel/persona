import assert from 'node:assert/strict'
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { HermesAcp } from '../lib/acp.js'

const ACP_SCRIPT = `
const { createInterface } = require('node:readline');
const send = (v) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...v }) + '\\n');
createInterface({ input: process.stdin }).on('line', (line) => {
  const v = JSON.parse(line);
  if (v.method === 'initialize') {
    send({
      id: v.id,
      result: {
        protocolVersion: 1,
        agentInfo: { name: 'hermes-agent' },
        agentCapabilities: { loadSession: true, sessionCapabilities: { list: {} } },
      },
    });
  } else if (v.method === 'hang') {
    // Intentionally hold open to verify fail-fast teardown.
  } else if (v.id !== undefined) {
    send({ id: v.id, result: {} });
  }
});
`

async function startWorker(t, onExit) {
  const dir = await mkdtemp(join(tmpdir(), 'hermes-acp-write-'))
  await writeFile(join(dir, 'acp'), ACP_SCRIPT)
  const worker = new HermesAcp({ bin: process.execPath, cwd: dir, env: process.env, onExit })
  t.after(async () => {
    try { await worker.stop() } catch {}
    await rm(dir, { recursive: true, force: true })
  })
  await worker.initialize()
  return worker
}

test('HermesAcp tears down worker and fails in-flight calls fast on synchronous stdin.write throw', async (t) => {
  let exited = 0
  const exitedDone = Promise.withResolvers()
  const worker = await startWorker(t, () => {
    exited++
    exitedDone.resolve()
  })
  const inFlight = worker.call('hang', {}, 5_000)

  worker.child.stdin.write = () => { throw new Error('broken pipe sync') }
  await assert.rejects(worker.call('ping', {}, 5_000), /Hermes ACP disconnected/)
  await assert.rejects(inFlight, /Hermes ACP disconnected/)
  await exitedDone.promise
  assert.equal(exited, 1)
  assert.equal(worker.closed, true)
  assert.equal(worker.writable, false)
  await worker.stop()
  assert.ok(worker.child.exitCode !== null || worker.child.signalCode !== null)
})

test('HermesAcp tears down worker and fails in-flight calls fast on async stdin.write callback error', async (t) => {
  let exited = 0
  const exitedDone = Promise.withResolvers()
  const worker = await startWorker(t, () => {
    exited++
    exitedDone.resolve()
  })
  const inFlight = worker.call('hang', {}, 5_000)

  worker.child.stdin.write = (_line, cb) => {
    queueMicrotask(() => cb?.(new Error('broken pipe async')))
    return false
  }
  await assert.rejects(worker.call('ping', {}, 5_000), /Hermes ACP disconnected/)
  await assert.rejects(inFlight, /Hermes ACP disconnected/)
  await exitedDone.promise
  assert.equal(exited, 1)
  assert.equal(worker.closed, true)
  assert.equal(worker.writable, false)
  await worker.stop()
  assert.ok(worker.child.exitCode !== null || worker.child.signalCode !== null)
})
