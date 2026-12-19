import assert from 'node:assert/strict'
import { test } from 'node:test'
import { GrokAcp } from '../lib/acp.js'

const SCRIPT = `
const { createInterface } = require('node:readline');
const send = (v) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...v }) + '\\n');
let pending;
createInterface({ input: process.stdin }).on('line', (line) => {
  const v = JSON.parse(line);
  if (v.method === 'initialize') send({ id: v.id, result: { agentCapabilities: { _meta: { 'x.ai/hooks': { blockingEvents: process.env.NO_HOOKS ? [] : ['pre_tool_use'] } } } } });
  else if (v.method === 'exit') process.exit(1);
  else if (v.method === 'permission') { pending = v.id; send({ id: 'reverse1', method: 'session/request_permission', params: { options: [{ kind: 'allow_once', optionId: 'yes' }] } }); }
  else if (v.id === 'reverse1') send({ id: pending, result: v });
  else if (v.id !== undefined) send({ id: v.id, result: v.params });
});
`

test('Grok transport rejects in-flight requests on exit and initializes a successor', async (t) => {
  const acp = new GrokAcp({ bin: process.execPath, args: ['-e', SCRIPT] })
  t.after(() => acp.stop())
  await acp.ready()
  assert.equal(acp.generation, 1)
  await assert.rejects(acp.call('exit', {}), /Grok exited/)
  assert.deepEqual(await acp.call('echo', { value: 1 }), { value: 1 })
  assert.equal(acp.generation, 2)
})

test('an unhandled reverse permission request never silently approves a tool', async (t) => {
  const acp = new GrokAcp({ bin: process.execPath, args: ['-e', SCRIPT] })
  t.after(() => acp.stop())
  const reply = await acp.call('permission', {})
  assert.equal(reply.result, undefined)
  assert.match(reply.error.message, /Unsupported Grok request/)
})

test('a Grok version lacking mandatory tool hooks is refused', async (t) => {
  const acp = new GrokAcp({ bin: process.execPath, args: ['-e', SCRIPT], env: { ...process.env, NO_HOOKS: '1' } })
  t.after(() => acp.stop())
  await assert.rejects(acp.ready(), /does not support the tool hooks/)
  assert.equal(acp.child, null)
})

test('GrokAcp ignores non-object JSON stdout lines and rejects null initialize replies', async (t) => {
  const noisy = `
    const { createInterface } = require('node:readline');
    process.stdout.write('null\\n42\\n[]\\n"str"\\n');
    createInterface({ input: process.stdin }).on('line', (line) => {
      const v = JSON.parse(line);
      process.stdout.write('null\\n');
      if (v.method === 'initialize') {
        const result = process.env.NULL_INIT ? null : { agentCapabilities: { _meta: { 'x.ai/hooks': { blockingEvents: ['pre_tool_use'] } } } };
        process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: v.id, result }) + '\\n');
      } else if (v.id !== undefined) {
        process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: v.id, result: v.params }) + '\\n');
      }
    });
  `
  const acp = new GrokAcp({ bin: process.execPath, args: ['-e', noisy] })
  t.after(() => acp.stop())
  await acp.ready()
  assert.deepEqual(await acp.call('echo', { ok: true }), { ok: true })

  const badInit = new GrokAcp({ bin: process.execPath, args: ['-e', noisy], env: { ...process.env, NULL_INIT: '1' } })
  t.after(() => badInit.stop())
  await assert.rejects(badInit.ready(), /does not support the tool hooks/)
  assert.equal(badInit.child, null)
})

test('GrokAcp cleans up pending entries on write errors, closes readline on lost, and shares in-flight stop()', async (t) => {
  const trapScript = `
    const { createInterface } = require('node:readline');
    process.on('SIGTERM', () => {});
    process.on('SIGUSR2', () => process.exit(0));
    createInterface({ input: process.stdin }).on('line', (line) => {
      const v = JSON.parse(line);
      if (v.method === 'initialize') {
        process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: v.id, result: { agentCapabilities: { _meta: { 'x.ai/hooks': { blockingEvents: ['pre_tool_use'] } } } } }) + '\\n');
      }
    });
  `
  const acp = new GrokAcp({ bin: process.execPath, args: ['-e', trapScript] })
  t.after(async () => {
    try { child?.kill('SIGKILL') } catch {}
    await acp.stop()
  })
  await acp.ready()
  const child = acp.child
  assert.ok(child)

  const originalWrite = child.stdin.write.bind(child.stdin)
  child.stdin.write = () => { throw new Error('broken pipe') }
  await assert.rejects(acp.raw('echo', {}), /broken pipe/)
  assert.equal(acp.pending.size, 0, 'synchronous write failure must clean up pending map and timer')
  child.stdin.write = originalWrite

  const stop1 = acp.stop()
  const stop2 = acp.stop()
  let stop2Resolved = false
  stop2.then(() => { stop2Resolved = true })
  await Promise.resolve()
  await Promise.resolve()
  assert.equal(child.stdout.listenerCount('data'), 0, 'lost() must close stdout readline interface')
  assert.equal(stop2Resolved, false, 'concurrent stop() must wait for the child process to exit')
  child.kill('SIGUSR2')
  await Promise.all([stop1, stop2])
})

test('GrokAcp handles unwritable or throwing stdin in answer(), notify(), and raw() without unhandled rejections', async (t) => {
  const logs = []
  const unhandled = []
  const onUnhandled = (reason) => unhandled.push(reason)
  process.on('unhandledRejection', onUnhandled)
  t.after(() => process.off('unhandledRejection', onUnhandled))

  const acp = new GrokAcp({
    bin: process.execPath,
    args: ['-e', SCRIPT],
    log: (msg) => logs.push(msg),
    request: async () => ({ outcome: { outcome: 'cancelled' } }),
  })
  t.after(() => acp.stop())

  // 1. answer() throwing on broken stdin must not reject or leak an unhandledRejection.
  await acp.ready()
  const child1 = acp.child
  assert.ok(child1)
  child1.stdin.write = () => { throw new Error('broken pipe in answer') }
  await assert.doesNotReject(acp.answer(child1, { id: 'rev-1', method: 'session/request_permission', params: {} }))
  assert.equal(acp.child, null, 'failed answer write should transition child to lost')
  assert.equal(unhandled.length, 0)

  // 2. notify() throwing on broken stdin must not throw synchronously and should mark child lost.
  await acp.ready()
  const child2 = acp.child
  assert.ok(child2)
  child2.stdin.write = () => { throw new Error('broken pipe in notify') }
  assert.equal(acp.notify('session/cancel', { sessionId: 's1' }), false)
  assert.equal(acp.child, null, 'failed notify write should transition child to lost')

  // 3. ended stdin (writableEnded === true) must be rejected before calling write().
  await acp.ready()
  const child3 = acp.child
  assert.ok(child3)
  let wroteAfterEnd = false
  child3.stdin.write = () => { wroteAfterEnd = true; return true }
  Object.defineProperty(child3.stdin, 'writableEnded', { value: true, configurable: true })
  assert.equal(acp.notify('session/cancel', { sessionId: 's1' }), false)
  await assert.rejects(acp.raw('echo', {}), /not connected/)
  await assert.doesNotReject(acp.answer(child3, { id: 'rev-2', method: 'session/request_permission', params: {} }))
  assert.equal(wroteAfterEnd, false, 'must not write to an ended stdin stream')
  assert.ok(logs.length > 0)
  assert.equal(unhandled.length, 0)
})

test('failed initialize and write errors escalate SIGTERM-ignoring children to SIGKILL and stop() awaits exit', async (t) => {
  const ignoreTermScript = `
    const { createInterface } = require('node:readline');
    process.on('SIGTERM', () => {});
    createInterface({ input: process.stdin }).on('line', (line) => {
      const v = JSON.parse(line);
      if (v.method === 'initialize') {
        const events = process.env.NO_HOOKS ? [] : ['pre_tool_use'];
        process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: v.id, result: { agentCapabilities: { _meta: { 'x.ai/hooks': { blockingEvents: events } } } } }) + '\\n');
      }
    });
  `

  // 1. initialize fails (missing required hooks) on a child ignoring SIGTERM.
  const acp1 = new GrokAcp({
    bin: process.execPath,
    args: ['-e', ignoreTermScript],
    env: { ...process.env, NO_HOOKS: '1' },
    killGraceMs: 100,
  })
  const readyPromise = acp1.ready()
  const child1 = acp1.child
  assert.ok(child1?.pid)
  t.after(() => { try { process.kill(child1.pid, 'SIGKILL') } catch {} })

  await assert.rejects(readyPromise, /does not support the tool hooks/)
  assert.equal(acp1.child, null)
  await acp1.stop()
  assert.equal(child1.signalCode, 'SIGKILL', 'stop() must await SIGKILL escalation of a child retired during failed initialize')
  assert.throws(() => process.kill(child1.pid, 0), { code: 'ESRCH' })

  // 2. notify() write failure retires a child ignoring SIGTERM; stop() must still wait for SIGKILL.
  const acp2 = new GrokAcp({
    bin: process.execPath,
    args: ['-e', ignoreTermScript],
    killGraceMs: 100,
  })
  await acp2.ready()
  const child2 = acp2.child
  assert.ok(child2?.pid)
  t.after(() => { try { process.kill(child2.pid, 'SIGKILL') } catch {} })

  child2.stdin.write = () => { throw new Error('broken pipe in notify') }
  assert.equal(acp2.notify('session/cancel', { sessionId: 's1' }), false)
  assert.equal(acp2.child, null)
  await acp2.stop()
  assert.equal(child2.signalCode, 'SIGKILL', 'stop() must await SIGKILL escalation of a child retired on notify write error')
  assert.throws(() => process.kill(child2.pid, 0), { code: 'ESRCH' })
})

test('stdout, stderr, and readline error events are handled without crashing and retire the child', async (t) => {
  const logs = []
  const acp1 = new GrokAcp({ bin: process.execPath, args: ['-e', SCRIPT], log: (m) => logs.push(m), killGraceMs: 100 })
  await acp1.ready()
  const child1 = acp1.child
  assert.ok(child1?.pid)
  t.after(async () => {
    try { process.kill(child1.pid, 'SIGKILL') } catch {}
    await acp1.stop()
  })

  // stderr errors are logged without killing the live ACP child.
  assert.doesNotThrow(() => child1.stderr.emit('error', new Error('stderr pipe reset')))
  assert.equal(acp1.child, child1)

  // stdout errors must retire and terminate the child cleanly without throwing an unhandled error event.
  const gone1 = new Promise((resolve) => acp1.once('gone', resolve))
  assert.doesNotThrow(() => child1.stdout.emit('error', new Error('stdout pipe reset')))
  const err1 = await gone1
  assert.match(err1.message, /stdout pipe reset/)
  assert.equal(acp1.child, null)
  await acp1.stop()
  assert.ok(child1.exitCode !== null || child1.signalCode !== null)

  // readline errors must also retire and terminate the child cleanly.
  const acp2 = new GrokAcp({ bin: process.execPath, args: ['-e', SCRIPT], log: (m) => logs.push(m), killGraceMs: 100 })
  await acp2.ready()
  const child2 = acp2.child
  const lines2 = acp2.lines
  assert.ok(child2?.pid && lines2)
  t.after(async () => {
    try { process.kill(child2.pid, 'SIGKILL') } catch {}
    await acp2.stop()
  })
  const gone2 = new Promise((resolve) => acp2.once('gone', resolve))
  assert.doesNotThrow(() => lines2.emit('error', new Error('readline failure')))
  const err2 = await gone2
  assert.match(err2.message, /readline failure/)
  assert.equal(acp2.child, null)
  await acp2.stop()
  assert.ok(child2.exitCode !== null || child2.signalCode !== null)
})

test('synchronous kill() failure or false return does not leak retiring entry or hang stop()', async (t) => {
  // Case 1: child.kill('SIGTERM') returns false synchronously.
  const acp1 = new GrokAcp({ bin: process.execPath, args: ['-e', SCRIPT], killGraceMs: 100 })
  await acp1.ready()
  const child1 = acp1.child
  assert.ok(child1?.pid)
  const realKill1 = child1.kill.bind(child1)
  t.after(() => { try { realKill1('SIGKILL') } catch {} })
  child1.kill = () => false

  await acp1.stop()
  assert.equal(acp1.retiring.size, 0, 'synchronous false kill() must not leave a stale retiring entry')

  // Case 2: child.kill('SIGTERM') throws synchronously.
  const acp2 = new GrokAcp({ bin: process.execPath, args: ['-e', SCRIPT], killGraceMs: 100 })
  await acp2.ready()
  const child2 = acp2.child
  assert.ok(child2?.pid)
  const realKill2 = child2.kill.bind(child2)
  t.after(() => { try { realKill2('SIGKILL') } catch {} })
  child2.kill = () => { throw new Error('ESRCH') }

  await acp2.stop()
  assert.equal(acp2.retiring.size, 0, 'synchronous throwing kill() must not leave a stale retiring entry')
})

test('synchronous stdin.write failure in raw() retires the child and fails other pending calls fast', async (t) => {
  const holdScript = `
    const { createInterface } = require('node:readline');
    const send = (v) => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...v }) + '\\n');
    createInterface({ input: process.stdin }).on('line', (line) => {
      const v = JSON.parse(line);
      if (v.method === 'initialize') send({ id: v.id, result: { agentCapabilities: { _meta: { 'x.ai/hooks': { blockingEvents: ['pre_tool_use'] } } } } });
      else if (v.method === 'hang') { /* intentionally hold open */ }
      else if (v.id !== undefined) send({ id: v.id, result: v.params });
    });
  `
  const logs = []
  const acp = new GrokAcp({ bin: process.execPath, args: ['-e', holdScript], log: (m) => logs.push(m), killGraceMs: 100 })
  await acp.ready()
  const child = acp.child
  assert.ok(child?.pid)
  t.after(async () => {
    try { process.kill(child.pid, 'SIGKILL') } catch {}
    await acp.stop()
  })

  const gone = new Promise((resolve) => acp.once('gone', resolve))
  const inFlight = acp.raw('hang', {}, 5000)

  child.stdin.write = () => { throw new Error('broken pipe in raw') }
  await assert.rejects(acp.raw('echo', {}, 5000), /broken pipe in raw/)
  await assert.rejects(inFlight, /broken pipe in raw/)
  const goneErr = await gone
  assert.match(goneErr.message, /broken pipe in raw/)
  assert.equal(acp.child, null)
  assert.ok(logs.some((line) => line.includes('broken pipe in raw')))
  await acp.stop()
  assert.ok(child.exitCode !== null || child.signalCode !== null)
})



