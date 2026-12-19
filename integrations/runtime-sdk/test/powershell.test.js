import test from 'node:test'
import assert from 'node:assert/strict'
import { powerShell, powerShellEnvironment } from '../lib/powershell.js'
test('PowerShell selects and checks explicit PS7 and preserves child environment', () => {
  const path = 'C:\\Program Files\\PowerShell\\7\\pwsh.exe'; let calls = 0
  const got = powerShell({ env: { PERSONA_PWSH: path }, file: () => ({ isFile: () => true, size: 1, mtimeMs: 2 }), probe: (bin, args) => { calls++; assert.equal(bin, path); assert.ok(args.includes('-NoProfile')) } })
  assert.equal(got, path); assert.equal(calls, 1)
  const env = powerShellEnvironment(path, { Path: 'C:\\Other', KEEP: 'yes' })
  assert.equal(env.KEEP, 'yes'); assert.equal(env.PERSONA_PWSH, path); assert.equal(env.PATH, 'C:\\Program Files\\PowerShell\\7;C:\\Other')
  assert.throws(() => powerShell({ env: { PERSONA_PWSH: 'powershell.exe' } }), /pwsh/)
  assert.throws(() => powerShell({ env: {}, configured: '', file: () => { throw new Error('missing') } }), /required/)
})

test('non-explicit PowerShell discovery skips failing probes while explicit configuration fails fast', () => {
  const ps6 = 'C:\\Program Files\\PowerShell\\6\\pwsh.exe'
  const ps7 = 'C:\\Program Files\\PowerShell\\7\\pwsh.exe'
  const probed = []
  const file = (p) => {
    if (p === ps6 || p === ps7) return { isFile: () => true, size: 10, mtimeMs: 20 }
    const err = new Error('ENOENT')
    err.code = 'ENOENT'
    throw err
  }
  const probe = (bin) => {
    probed.push(bin)
    if (bin === ps6) throw new Error('Command failed: PS6')
  }

  // Non-explicit discovery skips PS6 on PATH and falls through to ProgramFiles\PowerShell\7\pwsh.exe.
  const discovered = powerShell({
    env: { PATH: 'C:\\Program Files\\PowerShell\\6', ProgramFiles: 'C:\\Program Files' },
    configured: '',
    file,
    probe,
  })
  assert.equal(discovered, ps7)
  assert.deepEqual(probed, [ps6, ps7])

  // Explicit configuration pointing at PS6 must fail without choosing another shell.
  probed.length = 0
  assert.throws(
    () => powerShell({
      env: { PERSONA_PWSH: ps6, ProgramFiles: 'C:\\Program Files' },
      file,
      probe,
    }),
    /PS6/,
  )
  assert.deepEqual(probed, [ps6])
})

test('PowerShell discovery handles quoted Windows PATH entries and case-insensitive PATH keys', () => {
  const ps7 = 'C:\\Tools With Spaces\\PowerShell\\7\\pwsh.exe'
  const probed = []
  const discovered = powerShell({
    env: { path: '"C:\\Tools With Spaces\\PowerShell\\7";C:\\Windows\\System32' },
    configured: '',
    file: (p) => {
      if (p === ps7) return { isFile: () => true, size: 11, mtimeMs: 21 }
      throw new Error('missing')
    },
    probe: (bin) => { probed.push(bin) },
  })
  assert.equal(discovered, ps7)
  assert.deepEqual(probed, [ps7])

  const childEnv = powerShellEnvironment(ps7, { path: '"C:\\Tools With Spaces\\PowerShell\\7";C:\\Other' })
  assert.equal(childEnv.PATH, '"C:\\Tools With Spaces\\PowerShell\\7";C:\\Other')
})
