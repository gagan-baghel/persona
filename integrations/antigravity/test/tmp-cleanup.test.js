import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
  symlinkSync,
  utimesSync,
  writeFileSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { basename, join } from 'node:path'
import { describe, it } from 'node:test'
import { fileURLToPath } from 'node:url'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { AgyAcpClient, OWNER_FILE, isPidDead, sweepOrphanLaunchDirs } from '../lib/acp.js'
import { createAgyRuntime } from '../lib/runtime.js'

const FAKE = fileURLToPath(new URL('./fake-acp-process.mjs', import.meta.url))
const TIMEOUT = { timeout: 15_000 }

function spawnSleeper(t) {
  const child = spawn(process.execPath, ['-e', 'setInterval(() => {}, 1000)'], { stdio: 'ignore' })
  t.after(() => {
    try {
      process.kill(child.pid, 'SIGKILL')
    } catch {}
  })
  return child
}

async function waitDead(pid, ms = 3000) {
  const deadline = Date.now() + ms
  while (!isPidDead(pid)) {
    if (Date.now() > deadline) throw new Error(`timed out waiting for pid ${pid} to exit`)
    await new Promise((r) => setTimeout(r, 20))
  }
}

describe('persona-agy-* launch dir cleanup on SIGKILL and orphan sweep', () => {
  it('immediately removes a worker launch dir after SIGKILL without touching sibling live workers', TIMEOUT, async (t) => {
    const scratch = mkdtempSync(join(tmpdir(), 'agy-sigkill-test-'))
    t.after(() => rmSync(scratch, { recursive: true, force: true }))
    const makeClient = (tag) =>
      new AgyAcpClient({
        bin: process.execPath,
        args: [FAKE, join(scratch, `pids-${tag}`), 'ok', join(scratch, `marker-${tag}`)],
        log: () => {},
      })
    const victim = makeClient('victim')
    const survivor = makeClient('survivor')
    t.after(async () => {
      await Promise.all([victim.stop(), survivor.stop()])
    })

    await victim.ensureStarted()
    await survivor.ensureStarted()

    const victimProc = victim.proc
    const victimPaths = victim.nativeLogs.get(victimProc)
    const survivorProc = survivor.proc
    const survivorPaths = survivor.nativeLogs.get(survivorProc)

    assert.ok(victimPaths?.directory && existsSync(victimPaths.directory))
    assert.ok(survivorPaths?.directory && existsSync(survivorPaths.directory))
    assert.match(basename(victimPaths.directory), /^persona-agy-/)
    assert.match(basename(survivorPaths.directory), /^persona-agy-/)

    const ownerFile = join(victimPaths.directory, OWNER_FILE)
    assert.equal(existsSync(ownerFile), true, 'launch directory records owner metadata')
    assert.deepEqual(JSON.parse(readFileSync(ownerFile, 'utf8')), {
      pid: process.pid,
      childPid: victimProc.pid,
    })
    if (process.platform !== 'win32') {
      assert.equal(statSync(ownerFile).mode & 0o777, 0o600)
    }

    const exited = once(victimProc, 'exit')
    process.kill(victimProc.pid, 'SIGKILL')
    await exited

    await until('killed worker launch dir removed', () => !existsSync(victimPaths.directory))
    assert.equal(victim.nativeLogs.has(victimProc), false)

    // Sibling live worker and its directory must stay completely intact.
    assert.equal(existsSync(survivorPaths.directory), true)
    assert.equal(existsSync(survivorPaths.file), true)
    assert.equal(isPidDead(survivorProc.pid), false)

    await survivor.stop()
    assert.equal(existsSync(survivorPaths.directory), false)
  })

  it('cleans up its persona-agy-* directory when spawn fails with ENOENT', TIMEOUT, async (t) => {
    const tmpRoot = mkdtempSync(join(tmpdir(), 'agy-spawn-fail-'))
    const prevTmp = process.env.TMPDIR
    const prevTemp = process.env.TEMP
    process.env.TMPDIR = tmpRoot
    process.env.TEMP = tmpRoot
    t.after(() => {
      if (prevTmp === undefined) delete process.env.TMPDIR
      else process.env.TMPDIR = prevTmp
      if (prevTemp === undefined) delete process.env.TEMP
      else process.env.TEMP = prevTemp
      rmSync(tmpRoot, { recursive: true, force: true })
    })

    const client = new AgyAcpClient({ bin: join(tmpRoot, 'missing-agy-bin'), log: () => {} })
    t.after(() => client.stop())
    await assert.rejects(client.ensureStarted(), /ENOENT/)
    await until('failed spawn launch dir cleaned', () =>
      readdirSync(tmpRoot).filter((name) => name.startsWith('persona-agy-')).length === 0,
    )
  })

  it('sweeps dead-PID orphan dirs and preserves live, EPERM, dead-parent-with-live-child, corrupt, and unrelated dirs', TIMEOUT, async (t) => {
    const dir = mkdtempSync(join(tmpdir(), 'agy-sweep-pids-'))
    t.after(() => rmSync(dir, { recursive: true, force: true }))

    // Create a real exited PID for dead-PID checks and a real live child for live checks.
    const deadChild = spawn(process.execPath, ['-e', 'setInterval(() => {}, 1000)'], { stdio: 'ignore' })
    const exited = once(deadChild, 'exit')
    process.kill(deadChild.pid, 'SIGKILL')
    await exited
    await waitDead(deadChild.pid)

    const liveChild = spawnSleeper(t)

    const mk = (name, ownerContent, withLog = true) => {
      const p = join(dir, name)
      mkdirSync(p, { mode: 0o700 })
      if (withLog) writeFileSync(join(p, 'native.log'), 'log\n')
      if (ownerContent !== undefined) writeFileSync(join(p, OWNER_FILE), ownerContent, { mode: 0o600 })
      return p
    }

    const deadBoth = mk('persona-agy-dead-both', JSON.stringify({ pid: deadChild.pid, childPid: deadChild.pid }))
    const deadOwnerOnly = mk('persona-agy-dead-owner', JSON.stringify({ pid: deadChild.pid }))
    const deadOwnerLiveChild = mk('persona-agy-live-child', JSON.stringify({ pid: deadChild.pid, childPid: liveChild.pid }))
    const liveOwner = mk('persona-agy-live-owner', JSON.stringify({ pid: liveChild.pid, childPid: deadChild.pid }))
    const selfOwner = mk('persona-agy-self-owner', JSON.stringify({ pid: process.pid }))
    const corruptOwner = mk('persona-agy-corrupt', '{not-json')
    const invalidPid = mk('persona-agy-badpid', JSON.stringify({ pid: -5 }))
    const unrelated = mk('other-agy-dead', JSON.stringify({ pid: deadChild.pid }))
    const regularFile = join(dir, 'persona-agy-plain-file')
    writeFileSync(regularFile, 'not a dir')

    const res = sweepOrphanLaunchDirs({ dir })
    assert.equal(res.removed, 2)
    assert.equal(existsSync(deadBoth), false, 'dead owner + dead child dir must be removed')
    assert.equal(existsSync(deadOwnerOnly), false, 'dead owner dir without childPid must be removed')
    assert.equal(existsSync(deadOwnerLiveChild), true, 'dead owner with live child must be preserved')
    assert.equal(existsSync(liveOwner), true, 'live owner dir must be preserved')
    assert.equal(existsSync(selfOwner), true, 'current process owner dir must be preserved')
    assert.equal(existsSync(corruptOwner), true, 'corrupt owner marker must be preserved')
    assert.equal(existsSync(invalidPid), true, 'invalid PID marker must be preserved')
    assert.equal(existsSync(unrelated), true, 'non-persona-agy-* dir must be untouched')
    assert.equal(existsSync(regularFile), true, 'regular file with prefix must be untouched')

    // EPERM from kill(pid, 0) means another alive process owns that PID -> MUST NEVER delete.
    const epermDir = mk('persona-agy-eperm', JSON.stringify({ pid: 424242 }))
    const esrchDir = mk('persona-agy-esrch', JSON.stringify({ pid: 424243 }))
    const mockKill = (pid, sig) => {
      assert.equal(sig, 0)
      if (pid === 424242) throw Object.assign(new Error('Operation not permitted'), { code: 'EPERM' })
      if (pid === 424243) throw Object.assign(new Error('No such process'), { code: 'ESRCH' })
      return process.kill(pid, sig)
    }
    const res2 = sweepOrphanLaunchDirs({ dir, kill: mockKill })
    assert.equal(res2.removed, 1)
    assert.equal(existsSync(epermDir), true, 'EPERM PID must be preserved')
    assert.equal(existsSync(esrchDir), false, 'ESRCH PID must be removed')
  })

  it('enforces symlink, UID, cwd, and active-launch safety boundaries', TIMEOUT, async (t) => {
    const dir = mkdtempSync(join(tmpdir(), 'agy-sweep-safety-'))
    const outside = mkdtempSync(join(tmpdir(), 'agy-victim-target-'))
    t.after(() => {
      rmSync(dir, { recursive: true, force: true })
      rmSync(outside, { recursive: true, force: true })
    })

    const deadMeta = JSON.stringify({ pid: 999991 })
    const esrchKill = () => {
      throw Object.assign(new Error('ESRCH'), { code: 'ESRCH' })
    }

    // 1. Symlink directory pointing to an outside target containing dead-PID marker -> MUST NOT follow or delete.
    writeFileSync(join(outside, OWNER_FILE), deadMeta)
    writeFileSync(join(outside, 'keep.txt'), 'important')
    const symDir = join(dir, 'persona-agy-symlink')
    symlinkSync(outside, symDir)

    // 2. Real directory whose .persona-owner is a symlink to a dead-PID marker -> MUST NOT follow or delete.
    const symOwnerDir = join(dir, 'persona-agy-sym-owner')
    mkdirSync(symOwnerDir)
    symlinkSync(join(outside, OWNER_FILE), join(symOwnerDir, OWNER_FILE))

    const res = sweepOrphanLaunchDirs({ dir, kill: esrchKill })
    assert.equal(res.removed, 0)
    assert.equal(existsSync(symDir), true, 'symlink entry must not be removed')
    assert.equal(existsSync(join(outside, 'keep.txt')), true, 'symlink target must remain intact')
    assert.equal(existsSync(symOwnerDir), true, 'dir with symlink owner file must not be removed')

    // 3. Different UID check on POSIX -> MUST NOT delete.
    if (typeof process.geteuid === 'function') {
      const foreignDir = join(dir, 'persona-agy-foreign-uid')
      mkdirSync(foreignDir)
      writeFileSync(join(foreignDir, OWNER_FILE), deadMeta)
      const foreignRes = sweepOrphanLaunchDirs({ dir, kill: esrchKill, uid: process.geteuid() + 1 })
      assert.equal(foreignRes.removed, 0)
      assert.equal(existsSync(foreignDir), true, 'different-UID dir must be skipped')
      rmSync(foreignDir, { recursive: true, force: true })
    }

    // 4. Current working directory (or ancestor of cwd) must NEVER be deleted.
    const cwdTarget = join(dir, 'persona-agy-cwd-dir')
    const cwdSub = join(cwdTarget, 'nested')
    mkdirSync(cwdSub, { recursive: true })
    writeFileSync(join(cwdTarget, OWNER_FILE), deadMeta)
    const prevCwd = process.cwd()
    process.chdir(cwdSub)
    try {
      const cwdRes = sweepOrphanLaunchDirs({ dir, kill: esrchKill })
      assert.equal(cwdRes.removed, 0)
      assert.equal(existsSync(cwdTarget), true, 'ancestor of process.cwd() must never be deleted')
    } finally {
      process.chdir(prevCwd)
    }

    // 5. Active launch dir tracked by a live AgyAcpClient in this process is never swept even under a hostile kill mock.
    const tmpRoot = mkdtempSync(join(tmpdir(), 'agy-active-guard-'))
    const prevTmp = process.env.TMPDIR
    const prevTemp = process.env.TEMP
    process.env.TMPDIR = tmpRoot
    process.env.TEMP = tmpRoot
    const client = new AgyAcpClient({
      bin: process.execPath,
      args: [FAKE, join(tmpRoot, 'pids'), 'ok', join(tmpRoot, 'marker')],
      log: () => {},
    })
    t.after(async () => {
      await client.stop()
      if (prevTmp === undefined) delete process.env.TMPDIR
      else process.env.TMPDIR = prevTmp
      if (prevTemp === undefined) delete process.env.TEMP
      else process.env.TEMP = prevTemp
      rmSync(tmpRoot, { recursive: true, force: true })
    })
    await client.ensureStarted()
    const activeDir = client.nativeLogs.get(client.proc).directory
    const activeSweep = sweepOrphanLaunchDirs({ dir: tmpRoot, kill: esrchKill })
    assert.equal(activeSweep.removed, 0)
    assert.equal(existsSync(activeDir), true, 'active tracked launch dir must never be swept')
  })

  it('conservatively handles unmarked legacy dirs: spares fresh, non-log, active-log, symlink-child, subdir, foreign-UID, and <7d dirs', TIMEOUT, (t) => {
    const dir = mkdtempSync(join(tmpdir(), 'agy-sweep-legacy-'))
    t.after(() => rmSync(dir, { recursive: true, force: true }))

    const now = Date.now()
    const maxAge = 60_000
    const oldTime = new Date(now - maxAge - 10_000)
    const freshTime = new Date(now - 5_000)

    const mkLegacy = (name, { withLog = true, dirTime = oldTime, logTime = oldTime, extra } = {}) => {
      const p = join(dir, name)
      mkdirSync(p)
      if (withLog) {
        const log = join(p, 'native.log')
        writeFileSync(log, 'legacy\n')
        utimesSync(log, logTime, logTime)
      }
      extra?.(p)
      utimesSync(p, dirTime, dirTime)
      return p
    }

    const freshUnmarked = mkLegacy('persona-agy-fresh', { dirTime: freshTime, logTime: freshTime })
    const oldNoLog = mkLegacy('persona-agy-status-old', { withLog: false, dirTime: oldTime })
    const oldActiveLog = mkLegacy('persona-agy-active-log', { dirTime: oldTime, logTime: freshTime })
    const oldWithSymChild = mkLegacy('persona-agy-sym-child', {
      extra: (p) => symlinkSync(join(p, 'native.log'), join(p, 'link')),
    })
    const oldWithSubdir = mkLegacy('persona-agy-subdir-child', {
      extra: (p) => {
        const sub = join(p, 'nested')
        mkdirSync(sub)
        writeFileSync(join(sub, 'keep.txt'), 'keep')
        utimesSync(join(sub, 'keep.txt'), oldTime, oldTime)
        utimesSync(sub, oldTime, oldTime)
      },
    })
    const oldDeadLegacy = mkLegacy('persona-agy-legacy-old')

    const res = sweepOrphanLaunchDirs({ dir, now, legacyMaxAgeMs: maxAge })
    assert.equal(res.removed, 1)
    assert.equal(existsSync(freshUnmarked), true, 'fresh unmarked dir must not be deleted')
    assert.equal(existsSync(oldNoLog), true, 'unmarked dir without native.log must not be deleted')
    assert.equal(existsSync(oldActiveLog), true, 'unmarked dir with fresh native.log must not be deleted')
    assert.equal(existsSync(oldWithSymChild), true, 'unmarked dir containing symlink must not be deleted')
    assert.equal(existsSync(oldWithSubdir), true, 'unmarked dir containing subdirectory must not be deleted')
    assert.equal(existsSync(join(oldWithSubdir, 'nested', 'keep.txt')), true)
    assert.equal(existsSync(oldDeadLegacy), false, 'stale unmarked legacy dir with old native.log is cleaned up')

    // Foreign-UID unmarked legacy dir must not be removed on POSIX.
    if (typeof process.geteuid === 'function') {
      const foreignLegacy = mkLegacy('persona-agy-legacy-foreign')
      const foreignRes = sweepOrphanLaunchDirs({ dir, now, legacyMaxAgeMs: maxAge, uid: process.geteuid() + 1 })
      assert.equal(foreignRes.removed, 0)
      assert.equal(existsSync(foreignLegacy), true, 'foreign-UID legacy dir must not be deleted')
      rmSync(foreignLegacy, { recursive: true, force: true })
    }

    // Default cooldown is 7 days: 2-day-old unmarked dir is preserved, 8-day-old unmarked dir is removed.
    const twoDaysAgo = new Date(now - 2 * 864e5)
    const eightDaysAgo = new Date(now - 8 * 864e5)
    const twoDayLegacy = mkLegacy('persona-agy-legacy-2d', { dirTime: twoDaysAgo, logTime: twoDaysAgo })
    const eightDayLegacy = mkLegacy('persona-agy-legacy-8d', { dirTime: eightDaysAgo, logTime: eightDaysAgo })
    const defaultRes = sweepOrphanLaunchDirs({ dir, now })
    assert.equal(defaultRes.removed, 1)
    assert.equal(existsSync(twoDayLegacy), true, '2-day-old unmarked legacy dir must be spared under 7-day default')
    assert.equal(existsSync(eightDayLegacy), false, '8-day-old unmarked legacy dir must be cleaned under 7-day default')
  })

  it('caps scan entries without being starved by >256 unrelated files and fails open on ENOENT and EACCES', TIMEOUT, (t) => {
    // Missing base directory -> fail-open no-op.
    const missing = sweepOrphanLaunchDirs({ dir: join(tmpdir(), 'persona-agy-nonexistent-root-xyz') })
    assert.deepEqual(missing, { scanned: 0, removed: 0, skipped: 0 })

    const dir = mkdtempSync(join(tmpdir(), 'agy-sweep-cap-'))
    t.after(() => rmSync(dir, { recursive: true, force: true }))
    const esrchKill = () => {
      throw Object.assign(new Error('ESRCH'), { code: 'ESRCH' })
    }

    // >256 unrelated files before persona-agy-* must NOT starve orphan sweeping.
    const crowded = mkdtempSync(join(tmpdir(), 'agy-sweep-crowded-'))
    t.after(() => rmSync(crowded, { recursive: true, force: true }))
    for (let i = 0; i < 300; i++) writeFileSync(join(crowded, `aaa-unrelated-${String(i).padStart(3, '0')}`), 'x')
    const deadInCrowded = join(crowded, 'persona-agy-after-unrelated')
    mkdirSync(deadInCrowded)
    writeFileSync(join(deadInCrowded, OWNER_FILE), JSON.stringify({ pid: 900777 }))
    const crowdedRes = sweepOrphanLaunchDirs({ dir: crowded, maxEntries: 256, kill: esrchKill })
    assert.equal(crowdedRes.scanned, 1)
    assert.equal(crowdedRes.removed, 1)
    assert.equal(existsSync(deadInCrowded), false, 'orphan dir behind >256 unrelated entries must still be swept')
    assert.equal(readdirSync(crowded).length, 300)

    for (let i = 0; i < 5; i++) {
      const p = join(dir, `persona-agy-cap-${i}`)
      mkdirSync(p)
      writeFileSync(join(p, OWNER_FILE), JSON.stringify({ pid: 900000 + i }))
    }
    const capped = sweepOrphanLaunchDirs({ dir, maxEntries: 2, kill: esrchKill })
    assert.equal(capped.scanned, 2)
    assert.equal(capped.removed, 2)
    assert.equal(readdirSync(dir).length, 3)

    // EACCES on one unreadable directory must not abort sweeping other dead orphan dirs.
    if (process.platform !== 'win32' && process.getuid?.() !== 0) {
      const locked = join(dir, 'persona-agy-locked')
      mkdirSync(locked)
      writeFileSync(join(locked, OWNER_FILE), JSON.stringify({ pid: 900099 }))
      chmodSync(locked, 0o000)
      try {
        const second = sweepOrphanLaunchDirs({ dir, maxEntries: 10, kill: esrchKill })
        assert.equal(second.removed, 3, 'remaining readable orphan dirs are cleaned despite EACCES sibling')
        assert.equal(existsSync(locked), true)
      } finally {
        chmodSync(locked, 0o700)
      }
    }
  })

  it('runs orphan sweep on createAgyRuntime().start()', TIMEOUT, async (t) => {
    const home = mkdtempSync(join(tmpdir(), 'agy-rt-sweep-home-'))
    const sweepDir = mkdtempSync(join(tmpdir(), 'agy-rt-sweep-tmp-'))
    t.after(() => {
      rmSync(home, { recursive: true, force: true })
      rmSync(sweepDir, { recursive: true, force: true })
    })

    const deadOrphan = join(sweepDir, 'persona-agy-dead-startup')
    mkdirSync(deadOrphan)
    writeFileSync(join(deadOrphan, OWNER_FILE), JSON.stringify({ pid: 999998 }))

    const liveFresh = join(sweepDir, 'persona-agy-fresh-startup')
    mkdirSync(liveFresh)
    writeFileSync(join(liveFresh, 'native.log'), '')

    const node = await startFakeNode(t)
    const runtime = createAgyRuntime({
      home,
      agyDir: join(home, 'agy'),
      agyBin: join(home, 'missing-agy'),
      socketPath: node.path,
      log: () => {},
      orphanSweep: {
        dir: sweepDir,
        kill: (pid) => {
          if (pid === 999998) throw Object.assign(new Error('ESRCH'), { code: 'ESRCH' })
          return process.kill(pid, 0)
        },
      },
    })
    t.after(() => runtime.stop())
    runtime.start()
    await node.ready

    assert.equal(existsSync(deadOrphan), false, 'runtime.start() sweeps dead orphan launch dir')
    assert.equal(existsSync(liveFresh), true, 'runtime.start() spares fresh unmarked dir')
  })

  it('sweeps a leaked persona-agy-* dir left behind when the parent companion process itself is SIGKILLed', TIMEOUT, async (t) => {
    const tmpRoot = mkdtempSync(join(tmpdir(), 'agy-companion-sigkill-'))
    t.after(() => rmSync(tmpRoot, { recursive: true, force: true }))
    const readyFile = join(tmpRoot, 'ready.json')
    const acpModuleUrl = new URL('../lib/acp.js', import.meta.url).href
    const script = `
import { writeFileSync } from 'node:fs'
import { AgyAcpClient } from ${JSON.stringify(acpModuleUrl)}
const client = new AgyAcpClient({
  bin: process.execPath,
  args: [${JSON.stringify(FAKE)}, ${JSON.stringify(join(tmpRoot, 'pids'))}, 'ok', ${JSON.stringify(join(tmpRoot, 'marker'))}],
  log: () => {},
})
await client.ensureStarted()
const info = client.nativeLogs.get(client.proc)
writeFileSync(${JSON.stringify(readyFile)}, JSON.stringify({
  companionPid: process.pid,
  workerPid: client.proc.pid,
  directory: info.directory,
}))
setInterval(() => {}, 1000)
`
    const companion = spawn(process.execPath, ['--input-type=module', '-e', script], {
      env: { ...process.env, TMPDIR: tmpRoot, TEMP: tmpRoot },
      stdio: 'ignore',
    })
    t.after(() => {
      try {
        process.kill(companion.pid, 'SIGKILL')
      } catch {}
    })

    await until('companion started worker and wrote ready metadata', () => existsSync(readyFile))
    const { companionPid, workerPid, directory } = JSON.parse(readFileSync(readyFile, 'utf8'))
    t.after(() => {
      try {
        process.kill(workerPid, 'SIGKILL')
      } catch {}
    })
    assert.equal(existsSync(directory), true)

    // Hard-kill the companion process itself (SIGKILL skips all exit/SIGTERM hooks).
    const companionExited = once(companion, 'exit')
    process.kill(companionPid, 'SIGKILL')
    await companionExited
    await waitDead(companionPid)

    // Ensure worker is also gone (stdin closed on companion death; SIGKILL fallback if still shutting down).
    try {
      process.kill(workerPid, 'SIGKILL')
    } catch {}
    await waitDead(workerPid)

    // Because companion was SIGKILLed, the launch directory leaked on disk with owner metadata.
    assert.equal(existsSync(directory), true, 'SIGKILLed companion leaves behind its persona-agy-* dir')
    assert.deepEqual(JSON.parse(readFileSync(join(directory, OWNER_FILE), 'utf8')), {
      pid: companionPid,
      childPid: workerPid,
    })

    // Startup orphan sweep proves both companion and worker are dead (ESRCH) and removes the leaked dir.
    const swept = sweepOrphanLaunchDirs({ dir: tmpRoot })
    assert.equal(swept.removed, 1)
    assert.equal(existsSync(directory), false, 'startup sweep removes SIGKILL-leaked dir')
  })
})
