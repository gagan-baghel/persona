import assert from 'node:assert/strict'
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { discoverModels } from '../lib/models.js'
import { credentialStampReader, fileSignInEnv, signInIdentity, tokenFileStamp } from '../lib/sign-in.js'

const FORCE = 'AGY_CLI_FORCE_FILE_TOKEN_STORAGE'

/** A HOME whose agy data directory optionally holds a token file. */
function home(t, { token = false } = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'agy-home-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const agyDir = join(dir, '.gemini', 'antigravity-cli')
  mkdirSync(agyDir, { recursive: true })
  if (token) writeFileSync(join(agyDir, 'antigravity-oauth-token'), '{}')
  return { dir, agyDir }
}

/** The test's environment without the inherited data directory and storage choice, plus `extra`. */
function bareEnv(extra) {
  const env = { ...process.env }
  delete env.ANTIGRAVITY_CLI_CONFIG_DIR
  delete env[FORCE]
  return { ...env, ...extra }
}

test('a token file in the default data directory keeps agy on the file', (t) => {
  const { dir } = home(t, { token: true })
  assert.deepEqual(fileSignInEnv(bareEnv({ HOME: dir })), { [FORCE]: '1' })
})

test('without a token file agy picks its own sign-in store', (t) => {
  const { dir } = home(t)
  assert.deepEqual(fileSignInEnv(bareEnv({ HOME: dir })), {})
})

test('the configured data directory decides, not HOME', (t) => {
  const withToken = home(t, { token: true })
  const without = home(t)
  assert.deepEqual(fileSignInEnv(bareEnv({ HOME: without.dir, ANTIGRAVITY_CLI_CONFIG_DIR: withToken.agyDir })), { [FORCE]: '1' })
  assert.deepEqual(fileSignInEnv(bareEnv({ HOME: withToken.dir, ANTIGRAVITY_CLI_CONFIG_DIR: without.agyDir })), {})
})

test('a linked token file counts, a dangling link does not', (t) => {
  const real = home(t, { token: true })
  const linked = home(t)
  symlinkSync(join(real.agyDir, 'antigravity-oauth-token'), join(linked.agyDir, 'antigravity-oauth-token'))
  assert.deepEqual(fileSignInEnv(bareEnv({ HOME: linked.dir })), { [FORCE]: '1' })
  rmSync(join(real.agyDir, 'antigravity-oauth-token'))
  assert.deepEqual(fileSignInEnv(bareEnv({ HOME: linked.dir })), {})
})

for (const value of ['', '0', 'false', '1']) {
  test(`a value the environment sets wins (${JSON.stringify(value)})`, (t) => {
    const { dir } = home(t, { token: true })
    assert.deepEqual(fileSignInEnv(bareEnv({ HOME: dir, [FORCE]: value })), {})
  })
}

test('agy models runs on the token file when the data directory holds one', async (t) => {
  const scratch = mkdtempSync(join(tmpdir(), 'agy-models-'))
  t.after(() => rmSync(scratch, { recursive: true, force: true }))
  const seen = join(scratch, 'seen')
  const fake = join(scratch, 'models.mjs')
  writeFileSync(fake, `
    import { writeFileSync } from 'node:fs'
    writeFileSync(${JSON.stringify(seen)}, process.env.${FORCE} ?? 'unset')
    console.log('gemini-4-neon-high\\tGemini 4 Neon (High)')
  `)
  const bin = join(scratch, 'agy')
  writeFileSync(bin, `#!/bin/sh\nexec '${process.execPath}' '${fake}' "$@"\n`)
  chmodSync(bin, 0o755)

  const withToken = home(t, { token: true })
  await discoverModels(bin, { env: bareEnv({ HOME: withToken.dir }) })
  assert.equal(readFileSync(seen, 'utf8'), '1')

  const without = home(t)
  await discoverModels(bin, { env: bareEnv({ HOME: without.dir }) })
  assert.equal(readFileSync(seen, 'utf8'), 'unset')

  const unified = home(t)
  writeFileSync(join(unified.agyDir, 'antigravity-oauth-token-unified'), '{}')
  writeFileSync(join(unified.agyDir, 'antigravity-oauth-token-unified-session'), '')
  await discoverModels(bin, { env: bareEnv({ HOME: unified.dir }) })
  assert.equal(readFileSync(seen, 'utf8'), '1')
})

test('agy 1.5.31 unified token pair keeps agy on file storage and drives the sign-in stamp', async (t) => {
  const { dir, agyDir } = home(t)
  const unifiedTok = JSON.stringify({
    id_token_email: 'unified@example.com',
    unified: true,
    token: { access_token: 'at-u1', refresh_token: 'rt-u1' },
  })
  const legacyTok = JSON.stringify({
    id_token_email: 'legacy@example.com',
    token: { access_token: 'at-l1', refresh_token: 'rt-l1' },
  })

  // Unified token without the session marker is not active in agy 1.5.31.
  writeFileSync(join(agyDir, 'antigravity-oauth-token-unified'), unifiedTok)
  assert.deepEqual(fileSignInEnv(bareEnv({ HOME: dir })), {})
  assert.equal(await tokenFileStamp(agyDir), 'file:none')

  // Adding the 0-byte session marker activates antigravity-oauth-token-unified.
  writeFileSync(join(agyDir, 'antigravity-oauth-token-unified-session'), '')
  assert.deepEqual(fileSignInEnv(bareEnv({ HOME: dir })), { [FORCE]: '1' })
  const wantUnified = signInIdentity(unifiedTok)
  assert.equal(await tokenFileStamp(agyDir), `file:${wantUnified}`)
  const reader = credentialStampReader({ agyDir, env: bareEnv({ HOME: dir }) })
  assert.equal(await reader(), wantUnified)

  // When both legacy and unified+session exist, unified takes precedence (matching agy 1.5.31).
  writeFileSync(join(agyDir, 'antigravity-oauth-token'), legacyTok)
  assert.equal(await tokenFileStamp(agyDir), `file:${wantUnified}`)
  assert.equal(await reader(), wantUnified)

  // Session marker without the unified token file is treated as signed out.
  rmSync(join(agyDir, 'antigravity-oauth-token-unified'))
  assert.deepEqual(fileSignInEnv(bareEnv({ HOME: dir })), {})
  assert.equal(await tokenFileStamp(agyDir), 'file:none')
})
