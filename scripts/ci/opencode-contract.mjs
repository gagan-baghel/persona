// Real-engine contracts use verified native executables and fake local models.
// No package lifecycle scripts, login, or provider credentials are used.
import { createHash } from 'node:crypto'
import { mkdtemp, writeFile, rm, chmod } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { promisify } from 'node:util'
import { execFile } from 'node:child_process'

const run = promisify(execFile)
// Every engine in integrations/opencode/lib/supervision.js VERIFIED_POLICY_VERSIONS is pinned here: the
// supervision capability is advertised only for a version these contracts pass on.
const engines = [
  { version: '1.19.6', url: 'https://registry.npmjs.org/opencode-linux-x64/-/opencode-linux-x64-1.19.6.tgz',
    algorithm: 'sha512', encoding: 'base64', digest: 'SUQS023u46+2+wMUej1Cm8VSFpHUd2c6cO4m2r7suRaCgrdIjR1iXr7ebl31xb/gHzaYS65xnj1fxRqHpzhU1A==',
    member: 'package/bin/opencode' },
  // 2.x is published as a GitHub release asset rather than an npm package.
  { version: '2.5.1', url: 'https://github.com/sst/opencode/releases/download/v2.5.1/opencode-linux-x64.tar.gz',
    algorithm: 'sha256', encoding: 'hex', digest: '44fb9fb3de611c98ea42a1f5b5fc016952044f69afafd392b86f867b64291def',
    member: 'opencode' },
]
const tests = ['integrations/opencode/test/real-acp-isolation.test.js', 'integrations/opencode/test/real-acp-policy.test.js', 'integrations/opencode/test/real-acp-policy-guards.test.js']
if (process.platform !== 'linux' || process.arch !== 'x64') {
  process.stdout.write('SKIP pinned OpenCode native contract: Linux x64 only; portable runtime tests still apply\n')
  process.exit(0)
}
for (const engine of engines) {
  const directory = await mkdtemp(join(tmpdir(), 'persona-opencode-contract-'))
  try {
    const response = await fetch(engine.url, { signal: AbortSignal.timeout(120_000) })
    if (!response.ok) throw new Error(`OpenCode ${engine.version} download failed: HTTP ${response.status}`)
    const bytes = Buffer.from(await response.arrayBuffer())
    if (createHash(engine.algorithm).update(bytes).digest(engine.encoding) !== engine.digest) throw new Error(`OpenCode ${engine.version} integrity mismatch`)
    const archive = join(directory, 'engine.tgz')
    await writeFile(archive, bytes)
    await run('tar', ['-xzf', archive, '-C', directory, engine.member])
    const bin = join(directory, engine.member)
    await chmod(bin, 0o700)
    process.stdout.write(`# OpenCode ${engine.version}\n`)
    // The tests create a separate HOME and remove all provider credentials.
    const child = await run(process.execPath, ['--test', ...tests], {
      cwd: resolve(process.cwd()), env: { ...process.env, OPENCODE_CONTRACT_BIN: bin, OPENCODE_CONTRACT_VERSION: engine.version }, timeout: 240_000, maxBuffer: 4 * 1024 * 1024,
    })
    process.stdout.write(child.stdout)
    process.stderr.write(child.stderr)
  } catch (error) {
    if (error.stdout) process.stdout.write(error.stdout)
    if (error.stderr) process.stderr.write(error.stderr)
    throw error
  } finally {
    await rm(directory, { recursive: true, force: true })
  }
}
