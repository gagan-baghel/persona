import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { createAgyRuntime } from '../lib/runtime.js'
import {
  REMOTE_DISPLAY_NAME, REMOTE_LAUNCHER, REMOTE_PREFIX, REMOTE_RUNTIME,
  defaultAgyBin, helpFlags, probeRemoteAgent, remoteAcpArgs, remoteInstanceOptions, remoteProject,
} from '../lib/remote-agent.js'

const FAKE_POLICY = fileURLToPath(new URL('./fake-acp-policy.mjs', import.meta.url))
const COMPANION = fileURLToPath(new URL('../companion.mjs', import.meta.url))

const HELP_WITH_REMOTE = `Usage: agy acp [flags]

Start the Agent Client Protocol (ACP) stdio server

Flags:
  --add-dir                         Add a directory to the workspace (repeatable) (default [])
  --project                         Project ID or project name
  --remote-agent                    Run this session's conversations using remote agents
  -h                                Show help
`
const HELP_LOCAL_ONLY = `Usage: agy acp [flags]

Flags:
  --add-dir                         Add a directory to the workspace (repeatable) (default [])
  --dangerously-skip-permissions    Auto-approve all tool permission requests
  --sandbox                         Run in a sandbox with terminal restrictions enabled
`

// A fake agy: `acp --help` prints the help given; `models` lists two models; any other `acp` runs the fake ACP server.
// Every call's arguments are appended to argsLog.
function fakeAgy(home, help, argsLog, recordPath) {
  const wrapper = join(home, 'fake-agy')
  const helpFile = join(home, 'acp-help.txt')
  const logger = join(home, 'log-args.mjs')
  writeFileSync(helpFile, help)
  writeFileSync(logger, `import { appendFileSync } from 'node:fs'
appendFileSync(${JSON.stringify(argsLog)}, JSON.stringify(process.argv.slice(2)) + '\\n')
`)
  writeFileSync(wrapper, `#!/bin/sh
'${process.execPath}' '${logger}' "$@"
if [ "$1" = "acp" ] && [ "$2" = "--help" ]; then cat '${helpFile}'; exit 0; fi
if [ "$1" = "models" ]; then printf 'gemini-3.8-flash\\tGemini 3.8 Flash\\n'; exit 0; fi
exec '${process.execPath}' '${FAKE_POLICY}' --record '${recordPath}' "$@"
`)
  chmodSync(wrapper, 0o700)
  return wrapper
}

function readArgs(path) {
  return readFileSync(path, 'utf8').trim().split('\n').filter(Boolean).map((l) => JSON.parse(l))
}

test('helpFlags reads the flag column of a --help text', () => {
  const flags = helpFlags(HELP_WITH_REMOTE)
  assert.ok(flags.has('--remote-agent'))
  assert.ok(flags.has('--project'))
  assert.ok(flags.has('--add-dir'))
  assert.ok(!flags.has('--remote'), 'a prefix is not a flag')
  assert.equal(helpFlags('Run this session with --remote-agent inside prose').size, 0, 'flags mentioned in prose do not count')
  assert.equal(helpFlags('').size, 0)
})

test('probeRemoteAgent: supported, unsupported and unverified fail closed', async () => {
  const ok = await probeRemoteAgent({ run: async () => ({ code: 0, stdout: HELP_WITH_REMOTE, stderr: '' }) })
  assert.deepEqual([ok.state, ok.project], ['supported', true])

  const noProject = await probeRemoteAgent({ run: async () => ({ code: 0, stdout: '', stderr: '  --remote-agent   remote\n' }) })
  assert.deepEqual([noProject.state, noProject.project], ['supported', false])

  const local = await probeRemoteAgent({ run: async () => ({ code: 0, stdout: HELP_LOCAL_ONLY, stderr: '' }) })
  assert.equal(local.state, 'unsupported')
  assert.match(local.detail, /no --remote-agent/)

  const crashed = await probeRemoteAgent({ run: async () => { throw new Error('ENOENT') } })
  assert.equal(crashed.state, 'unverified')
  assert.match(crashed.detail, /ENOENT/)

  const silent = await probeRemoteAgent({ run: async () => ({ code: 1, stdout: '', stderr: 'boom' }) })
  assert.equal(silent.state, 'unverified')

  let seen
  await probeRemoteAgent({ agyBin: '/opt/agy', run: async (bin, args) => { seen = [bin, ...args]; return { code: 0, stdout: '', stderr: '' } } })
  assert.deepEqual(seen, ['/opt/agy', 'acp', '--help'])
})

test('probeRemoteAgent runs the real binary and reports a missing one as unverified', async () => {
  const home = mkdtempSync(join(tmpdir(), 'agy-remote-probe-'))
  try {
    const bin = fakeAgy(home, HELP_WITH_REMOTE, join(home, 'args.jsonl'), join(home, 'rec.jsonl'))
    assert.equal((await probeRemoteAgent({ agyBin: bin })).state, 'supported')
    assert.equal((await probeRemoteAgent({ agyBin: join(home, 'missing-agy') })).state, 'unverified')
  } finally {
    rmSync(home, { recursive: true, force: true })
  }
})

test('remoteAcpArgs and remoteProject', () => {
  assert.deepEqual(remoteAcpArgs(), ['acp', '--remote-agent'])
  assert.deepEqual(remoteAcpArgs({ project: '  my-project-1 ' }), ['acp', '--remote-agent', '--project', 'my-project-1'])
  assert.throws(() => remoteAcpArgs({ project: 'p1', projectFlag: false }), /no --project/)
  assert.deepEqual(remoteAcpArgs({ project: '', projectFlag: false }), ['acp', '--remote-agent'])
  assert.equal(remoteProject(undefined), '')
  assert.throws(() => remoteProject(true), /--remote-project needs a value/, 'a bare --remote-project parses as true')
  assert.throws(() => remoteProject('--dangerously-skip-permissions'), /Unsupported Antigravity remote project/)
  assert.throws(() => remoteProject('a;rm -rf /'), /Unsupported Antigravity remote project/)
})

test('remoteInstanceOptions defaults to its own runtime, launcher, prefix and config directory', () => {
  const env = { home: '/home/u', env: {} }
  assert.deepEqual(remoteInstanceOptions({}, env), {
    remoteAgent: true, runtime: REMOTE_RUNTIME, launcher: REMOTE_LAUNCHER, displayName: REMOTE_DISPLAY_NAME, prefix: REMOTE_PREFIX,
    agyDir: '/home/u/.gemini/antigravity-cli-remote',
  })
  assert.equal(remoteInstanceOptions({ agyDir: '/srv/agy-remote' }, env).agyDir, '/srv/agy-remote')
  assert.throws(() => remoteInstanceOptions({ launcher: 'agy' }, env), /own launcher/)
  for (const prefix of ['agy-', 'agy-x-', 'agy', 'a']) {
    assert.throws(() => remoteInstanceOptions({ prefix }, env), /own session prefix/, prefix)
  }
  assert.throws(() => remoteInstanceOptions({ agyDir: '/home/u/.gemini/antigravity-cli/' }, env), /own agy config directory/)
  assert.throws(() => remoteInstanceOptions({ agyDir: '/srv/shared' }, { home: '/home/u', env: { ANTIGRAVITY_CLI_CONFIG_DIR: '/srv/shared' } }),
    /own agy config directory/, 'the directory the local companion takes from its environment')
  assert.throws(() => createAgyRuntime({ remoteAgent: true, runtime: 'agy-remote', launcher: 'agy' }), /own launcher and session prefix/)
  assert.throws(() => createAgyRuntime({ remoteAgent: true, runtime: 'agy-remote', prefix: 'agy-' }), /own launcher and session prefix/)
  assert.equal(defaultAgyBin('/home/u'), '/home/u/.local/bin/agy')
  assert.ok(!REMOTE_PREFIX.startsWith('agy-'), 'remote session ids must not look like local agy- ids')
  assert.equal(remoteInstanceOptions({ runtime: 'agy-remote-2', prefix: ' r2- ' }).prefix, 'r2-')
  assert.throws(() => remoteInstanceOptions({ runtime: 'agy' }), /own runtime id/)
  assert.throws(() => createAgyRuntime({ remoteAgent: true }), /own runtime id/)
  assert.throws(() => createAgyRuntime({ remoteAgent: true, runtime: 'agy' }), /own runtime id/)
})

test('a remote-agent instance declares remote_agent and drops the local-only capabilities', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-remote-hello-'))
  const agyDir = join(home, 'agy-dir')
  mkdirSync(agyDir, { recursive: true })
  const argsLog = join(home, 'args.jsonl')
  const recordPath = join(home, 'rec.jsonl')
  writeFileSync(argsLog, '')
  writeFileSync(recordPath, '')
  const bin = fakeAgy(home, HELP_WITH_REMOTE, argsLog, recordPath)
  const node = await startFakeNode(t, { features: ['assistant_pids', 'remote_agent', 'memory_tools'] })
  const runtime = createAgyRuntime({
    home, agyBin: bin, personadBin: bin, socketPath: node.path, log: () => {},
    ...remoteInstanceOptions({ agyDir }, { home, env: {} }), agyArgs: remoteAcpArgs({ project: 'p1' }),
  })
  t.after(async () => {
    await runtime.stop()
    rmSync(home, { recursive: true, force: true })
  })
  runtime.start()
  await node.ready

  assert.equal(node.hello.runtime, 'agy-remote')
  assert.equal(node.hello.launcher, 'agy-remote')
  assert.equal(node.hello.name, 'Antigravity Remote')
  assert.equal(node.hello.agent, 'agy')
  assert.equal(node.hello.caps.assistant, true)
  assert.equal(node.hello.caps.remote_agent, true)
  assert.equal(node.hello.data_dir, undefined, 'a remote agent runs on no local agy directory')
  assert.equal(node.hello.caps.assistant_environment, undefined, 'a remote agent has no local environment')
  assert.equal(node.hello.caps.inbox_policy, undefined, 'Inbox isolation is local-only')
  assert.equal(node.hello.caps.guest_isolation, undefined, 'guest isolation is local-only')

  const started = await node.peer.call('session.start', { cwd: home, assistant: true })
  const sid = started.session.session_id
  assert.ok(sid.startsWith(REMOTE_PREFIX), `expected the remote prefix, got ${sid}`)
  await until('agy started over ACP with the remote flags', () =>
    readArgs(argsLog).some((a) => a[0] === 'acp' && a[1] !== '--help'))
  const acp = readArgs(argsLog).find((a) => a[0] === 'acp' && a[1] !== '--help')
  assert.deepEqual(acp.slice(0, 4), ['acp', '--remote-agent', '--project', 'p1'])
})

test('the local agy instance keeps its local capabilities and never declares remote_agent', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-local-hello-'))
  const node = await startFakeNode(t, { features: ['assistant_pids', 'remote_agent'] })
  const runtime = createAgyRuntime({ home, agyDir: join(home, 'agy'), agyBin: join(home, 'none'), socketPath: node.path, log: () => {} })
  t.after(async () => {
    await runtime.stop()
    rmSync(home, { recursive: true, force: true })
  })
  runtime.start()
  await node.ready
  assert.equal(node.hello.runtime, 'agy')
  assert.equal(node.hello.data_dir, join(home, 'agy'))
  assert.equal(node.hello.caps.remote_agent, undefined)
  assert.equal(node.hello.caps.assistant_environment, true)
  assert.equal(node.hello.caps.inbox_policy, true)
  assert.equal(node.hello.caps.guest_isolation, true)
})

test('a remote-agent instance does not connect to a node without remote_agent', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-remote-old-node-'))
  const node = await startFakeNode(t, { features: ['assistant_pids'] })
  const logs = []
  const runtime = createAgyRuntime({
    home, agyBin: join(home, 'none'), socketPath: node.path, log: (m) => logs.push(String(m)),
    ...remoteInstanceOptions({ agyDir: join(home, 'agy') }, { home, env: {} }),
  })
  t.after(async () => {
    await runtime.stop()
    rmSync(home, { recursive: true, force: true })
  })
  runtime.start()
  await node.ready
  await until('the runtime refuses the old node', () => logs.some((m) => m.includes('lacks remote_agent')))
  await assert.rejects(node.peer.call('session.start', { cwd: home, assistant: true }), 'the runtime hung up: nothing can start')
})

function runCompanion(t, home, flags) {
  const stderr = []
  const child = spawn(process.execPath, [COMPANION, '--no-media-guard', '--no-update', ...flags], {
    env: { ...process.env, HOME: home }, stdio: ['ignore', 'pipe', 'pipe'],
  })
  child.stderr.on('data', (c) => stderr.push(String(c)))
  const exited = new Promise((resolve) => child.once('exit', (code) => resolve(code)))
  t.after(async () => {
    if (child.exitCode === null) child.kill('SIGTERM')
    await exited
  })
  return { child, stderr, exited }
}

test('companion.mjs --remote-agent starts its own instance with the remote ACP flags', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-remote-cli-'))
  t.after(() => rmSync(home, { recursive: true, force: true }))
  const agyDir = join(home, 'agy-dir')
  mkdirSync(agyDir, { recursive: true })
  const argsLog = join(home, 'args.jsonl')
  const recordPath = join(home, 'rec.jsonl')
  writeFileSync(argsLog, '')
  writeFileSync(recordPath, '')
  const bin = fakeAgy(home, HELP_WITH_REMOTE, argsLog, recordPath)
  const node = await startFakeNode(t, { features: ['assistant_pids', 'remote_agent', 'memory_tools'] })
  const { stderr } = runCompanion(t, home, ['--remote-agent', '--remote-project', 'p1', '--socket', node.path, '--agy-bin', bin, '--agy-dir', agyDir])

  await node.ready
  assert.equal(node.hello.runtime, 'agy-remote')
  assert.equal(node.hello.caps.remote_agent, true)
  assert.equal(node.hello.caps.assistant_environment, undefined)
  await until('startup log line', () => stderr.join('').includes('started Antigravity Remote (agy-remote) runtime for Persona'))
  assert.deepEqual(readArgs(argsLog)[0], ['acp', '--help'], 'the probe runs first')

  const started = await node.peer.call('session.start', { cwd: home, assistant: true })
  assert.ok(started.session.session_id.startsWith(REMOTE_PREFIX))
  await until('remote ACP process', () => readArgs(argsLog).some((a) => a[0] === 'acp' && a[1] === '--remote-agent'))
  const acp = readArgs(argsLog).find((a) => a[0] === 'acp' && a[1] === '--remote-agent')
  assert.deepEqual(acp.slice(0, 4), ['acp', '--remote-agent', '--project', 'p1'])
})

for (const [name, flags, help, message] of [
  ['an agy without remote agents over ACP', ['--remote-agent'], HELP_LOCAL_ONLY, /remote agent unsupported: .*no --remote-agent/],
  ['the shared agy runtime id', ['--remote-agent', '--runtime', 'agy'], HELP_WITH_REMOTE, /own runtime id/],
  ['an invalid remote project', ['--remote-agent', '--remote-project', '--sandbox'], HELP_WITH_REMOTE, /Unsupported Antigravity remote project/],
  ['--remote-project without --remote-agent', ['--remote-project', 'p1'], HELP_WITH_REMOTE, /--remote-project needs --remote-agent/],
  ['a bare --remote-project', ['--remote-agent', '--remote-project'], HELP_WITH_REMOTE, /--remote-project needs a value/],
  ['the local session prefix', ['--remote-agent', '--prefix', 'agy-'], HELP_WITH_REMOTE, /own session prefix/],
  ['the local launcher', ['--remote-agent', '--launcher', 'agy'], HELP_WITH_REMOTE, /own launcher/],
  ['the local agy config directory', ['--remote-agent', '--agy-dir', '<HOME>/.gemini/antigravity-cli'], HELP_WITH_REMOTE, /own agy config directory/],
]) {
  test(`companion.mjs fails closed and never says hello for ${name}`, async (t) => {
    const home = mkdtempSync(join(tmpdir(), 'agy-remote-refuse-'))
    t.after(() => rmSync(home, { recursive: true, force: true }))
    const argsLog = join(home, 'args.jsonl')
    writeFileSync(argsLog, '')
    const bin = fakeAgy(home, help, argsLog, join(home, 'rec.jsonl'))
    const node = await startFakeNode(t, { features: ['remote_agent'] })
    const { stderr, exited } = runCompanion(t, home, ['--agy-dir', join(home, 'agy'), '--socket', node.path, '--agy-bin', bin, ...flags.map((f) => f.replace('<HOME>', home))])
    assert.equal(await exited, 2)
    assert.match(stderr.join(''), message)
    assert.equal(node.hello, undefined, 'nothing registered with the node')
    assert.ok(!readArgs(argsLog).some((a) => a[0] === 'acp' && a[1] !== '--help'), 'agy never started over ACP')
  })
}
