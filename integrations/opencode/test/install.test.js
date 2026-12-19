import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'
import { install, MARK, shimText } from '../install.mjs'

test('installs a one-line shim, is idempotent, refuses a file that is not its own, uninstalls', (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'ocinst-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const entry = '/opt/persona/integrations/opencode/index.js'
  assert.equal(install({ configDir: dir, entry }), 'installed')
  const file = join(dir, 'plugins', 'persona.js')
  assert.equal(readFileSync(file, 'utf8'), shimText(entry))
  assert.ok(readFileSync(file, 'utf8').includes(`export { default } from ${JSON.stringify(pathToFileURL(entry).href)}`))
  assert.equal(install({ configDir: dir, entry }), 'unchanged')
  assert.equal(install({ configDir: dir, entry: '/elsewhere/index.js' }), 'updated')
  assert.equal(install({ configDir: dir, entry, uninstall: true }), 'removed')
  assert.equal(install({ configDir: dir, entry, uninstall: true }), 'absent')
  mkdirSync(join(dir, 'plugins'), { recursive: true })
  writeFileSync(file, 'export default {}\n')
  assert.equal(install({ configDir: dir, entry }), 'foreign')
  assert.equal(install({ configDir: dir, entry, uninstall: true }), 'foreign')
  assert.equal(readFileSync(file, 'utf8'), 'export default {}\n', 'left alone')
  assert.equal(install({ configDir: dir, entry, force: true }), 'updated')
  assert.ok(readFileSync(file, 'utf8').startsWith(MARK))
})

test('plugin hot-reload stops and replaces a stale global host while reusing one host within a module load', async (t) => {
  const cfgDir = mkdtempSync(join(tmpdir(), 'occfg-'))
  const prevCfg = process.env.XDG_CONFIG_HOME
  const prevSock = process.env.PERSONA_RUNTIME_SOCKET
  process.env.XDG_CONFIG_HOME = cfgDir
  process.env.PERSONA_RUNTIME_SOCKET = join(cfgDir, 'missing.sock')
  const prevGlobal = globalThis.__personaOpencode
  t.after(() => {
    try { globalThis.__personaOpencode?.host?.stop?.() } catch {}
    if (prevGlobal === undefined) delete globalThis.__personaOpencode
    else globalThis.__personaOpencode = prevGlobal
    if (prevCfg === undefined) delete process.env.XDG_CONFIG_HOME
    else process.env.XDG_CONFIG_HOME = prevCfg
    if (prevSock === undefined) delete process.env.PERSONA_RUNTIME_SOCKET
    else process.env.PERSONA_RUNTIME_SOCKET = prevSock
    rmSync(cfgDir, { recursive: true, force: true })
  })

  const makeCtx = (directory) => ({
    location: { directory },
    session: {},
    model: { list: async () => [] },
    event: {
      async *subscribe({ signal }) {
        await new Promise((r) => signal?.addEventListener('abort', r, { once: true }))
      },
    },
  })

  let staleStopped = 0
  globalThis.__personaOpencode = { host: { stop() { staleStopped++ } } }

  const mod1 = await import('../index.js?hot_reload_test=1')
  const dispose1 = await mod1.default.setup(makeCtx('/w/one'))
  assert.equal(staleStopped, 1)
  const host1 = globalThis.__personaOpencode.host
  assert.ok(host1 && typeof host1.stop === 'function')

  // Second location in the same module reuses the same process-wide host.
  const dispose2 = await mod1.default.setup(makeCtx('/w/two'))
  assert.equal(globalThis.__personaOpencode.host, host1)

  // Hot-reloaded module instance stops the previous host and installs a fresh one.
  let host1Stopped = 0
  const origStop = host1.stop
  host1.stop = () => { host1Stopped++; origStop() }
  const mod2 = await import('../index.js?hot_reload_test=2')
  const dispose3 = await mod2.default.setup(makeCtx('/w/three'))
  assert.equal(host1Stopped, 1)
  const host2 = globalThis.__personaOpencode.host
  assert.ok(host2 && host2 !== host1)

  dispose1?.()
  dispose2?.()
  dispose3?.()
})
