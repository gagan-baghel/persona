import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { basename, dirname, extname, join, resolve } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const PKG_ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const SRC_DIR = join(PKG_ROOT, 'src')
const MANIFEST_PATH = join(PKG_ROOT, '.build-manifest.json')
const TSCONFIG_PATH = join(PKG_ROOT, 'tsconfig.json')
const BUILD_SCRIPT_PATH = join(PKG_ROOT, 'scripts', 'build.mjs')

function sha256File(filePath) {
  return createHash('sha256').update(readFileSync(filePath)).digest('hex')
}

function collectInputs() {
  const sources = []
  const nested = []
  const typeDeclarations = []
  function walk(dir, relPrefix) {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const rel = relPrefix ? `${relPrefix}/${entry.name}` : entry.name
      if (entry.isDirectory()) {
        walk(join(dir, entry.name), rel)
        continue
      }
      if (!entry.isFile()) continue
      if (entry.name.endsWith('.d.ts')) {
        typeDeclarations.push(rel)
        continue
      }
      if (!/\.(?:ts|js)$/.test(entry.name)) continue
      if (rel.includes('/')) nested.push(rel)
      else sources.push(entry.name)
    }
  }
  walk(SRC_DIR, '')
  sources.sort()
  typeDeclarations.sort()
  return { sources, nested, typeDeclarations }
}

test('runtime sources and compiled lib outputs match .build-manifest.json', () => {
  assert.equal(existsSync(MANIFEST_PATH), true, 'missing .build-manifest.json; run npm run build')
  const { sources, nested, typeDeclarations } = collectInputs()
  assert.deepEqual(nested, [], `nested sources are unsupported: ${nested.join(', ')}`)

  const manifest = JSON.parse(readFileSync(MANIFEST_PATH, 'utf8'))
  assert.equal(manifest.version, 1)
  assert.equal(sha256File(TSCONFIG_PATH), manifest.tsconfigSha256, 'tsconfig.json changed without running npm run build')
  assert.equal(sha256File(BUILD_SCRIPT_PATH), manifest.buildScriptSha256, 'scripts/build.mjs changed without running npm run build')

  assert.ok(
    manifest.typeDeclarations && typeof manifest.typeDeclarations === 'object',
    'missing typeDeclarations map in .build-manifest.json; run npm run build',
  )
  const expectedTypeKeys = typeDeclarations.map((rel) => `src/${rel}`).sort()
  assert.deepEqual(
    Object.keys(manifest.typeDeclarations).sort(),
    expectedTypeKeys,
    '.build-manifest.json typeDeclarations set diverges from src/**/*.d.ts',
  )
  for (const declKey of expectedTypeKeys) {
    assert.equal(
      sha256File(join(PKG_ROOT, declKey)),
      manifest.typeDeclarations[declKey],
      `${declKey} changed without rebuilding .build-manifest.json`,
    )
  }

  const expectedKeys = new Set(sources.map((name) => `src/${name}`))
  assert.deepEqual(
    Object.keys(manifest.files ?? {}).sort(),
    [...expectedKeys].sort(),
    '.build-manifest.json file set diverges from the runtime sources',
  )

  for (const name of sources) {
    const srcKey = `src/${name}`
    const expectedOut = `lib/${basename(name, extname(name))}.js`
    const entry = manifest.files[srcKey]
    assert.ok(entry, `missing manifest entry for ${srcKey}`)
    assert.equal(sha256File(join(PKG_ROOT, srcKey)), entry.srcSha256, `${srcKey} is newer than .build-manifest.json`)
    assert.equal(entry.out, expectedOut)
    const outPath = join(PKG_ROOT, expectedOut)
    assert.equal(existsSync(outPath), true, `missing compiled output ${expectedOut}`)
    assert.equal(sha256File(outPath), entry.outSha256, `${expectedOut} does not match .build-manifest.json`)
  }
})

test('npm run check:build passes when TypeScript build dependencies are installed', (t) => {
  const tscBin = join(PKG_ROOT, 'node_modules', 'typescript', 'bin', 'tsc')
  const esbuildDir = join(PKG_ROOT, 'node_modules', 'esbuild')
  if (!existsSync(tscBin) || !existsSync(esbuildDir)) {
    t.skip('node_modules build dependencies not installed; manifest SHA-256 test still ran')
    return
  }
  execFileSync(process.execPath, [BUILD_SCRIPT_PATH, '--check'], {
    cwd: PKG_ROOT,
    stdio: 'pipe',
    encoding: 'utf8',
  })
})
