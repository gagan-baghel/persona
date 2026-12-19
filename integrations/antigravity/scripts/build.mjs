#!/usr/bin/env node
import { createHash } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { basename, dirname, extname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import * as esbuild from 'esbuild'

const __dirname = dirname(fileURLToPath(import.meta.url))
const PKG_ROOT = resolve(__dirname, '..')
const SRC_DIR = join(PKG_ROOT, 'src')
const TSCONFIG_PATH = join(PKG_ROOT, 'tsconfig.json')
const BUILD_SCRIPT_PATH = join(PKG_ROOT, 'scripts', 'build.mjs')
const MANIFEST_PATH = join(PKG_ROOT, '.build-manifest.json')
const TSC_BIN = join(PKG_ROOT, 'node_modules', 'typescript', 'bin', 'tsc')

function sha256(data) {
  return createHash('sha256').update(data).digest('hex')
}

function writeAtomic(targetPath, data) {
  mkdirSync(dirname(targetPath), { recursive: true })
  const tmpPath = `${targetPath}.${process.pid}.tmp`
  try {
    writeFileSync(tmpPath, data)
    renameSync(tmpPath, targetPath)
  } catch (err) {
    rmSync(tmpPath, { force: true })
    throw err
  }
}

function collectInputs() {
  if (!existsSync(SRC_DIR)) {
    throw new Error(`Missing source directory: ${SRC_DIR}`)
  }
  const sources = []
  const typeDeclarations = []
  function walk(dir, relPrefix) {
    const entries = readdirSync(dir, { withFileTypes: true }).sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0))
    for (const entry of entries) {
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
      if (rel.includes('/')) {
        throw new Error(`Unexpected nested source src/${rel}; place build inputs directly under src/`)
      }
      sources.push(entry.name)
    }
  }
  walk(SRC_DIR, '')
  sources.sort((a, b) => (a < b ? -1 : a > b ? 1 : 0))
  typeDeclarations.sort((a, b) => (a < b ? -1 : a > b ? 1 : 0))
  return { sources, typeDeclarations }
}

function runTypecheck() {
  if (!existsSync(TSC_BIN)) {
    throw new Error(
      'Missing TypeScript compiler in integrations/antigravity/node_modules. Run:\n' +
        '  cd integrations/antigravity && npm ci --registry=https://registry.npmjs.org/ --no-audit --no-fund',
    )
  }
  execFileSync(process.execPath, [TSC_BIN, '--noEmit', '-p', TSCONFIG_PATH], {
    cwd: PKG_ROOT,
    stdio: 'inherit',
  })
}

async function compileSources(sources) {
  const outputs = []
  const destinations = new Set()
  for (const name of sources) {
    const extension = extname(name)
    const relSrc = `src/${name}`
    const relOut = `lib/${basename(name, extension)}.js`
    if (destinations.has(relOut)) throw new Error(`Multiple sources build to ${relOut}`)
    destinations.add(relOut)
    const absSrc = join(SRC_DIR, name)
    const srcBuf = readFileSync(absSrc)
    const loader = extension === '.ts' ? 'ts' : 'js'
    // Keep the established TypeScript artifacts reproducible. The Windows check follows named import aliases.
    const keepProcessCallNames = loader === 'ts' && srcBuf.includes('node:child_process')
    const result = await esbuild.transform(srcBuf.toString('utf8'), {
      loader,
      sourcefile: relSrc,
      format: 'esm',
      platform: 'node',
      target: 'node20',
      minifySyntax: true,
      minifyWhitespace: true,
      minifyIdentifiers: !keepProcessCallNames,
      legalComments: 'none',
    })
    const normalized = result.code.replace(/\r\n/g, '\n').replace(/\n*$/, '\n')
    const outBuf = Buffer.from(normalized, 'utf8')
    outputs.push({
      relSrc,
      relOut,
      absOut: join(PKG_ROOT, relOut),
      srcSha256: sha256(srcBuf),
      outBuf,
      outSha256: sha256(outBuf),
    })
  }
  return outputs
}

function buildManifest(outputs, typeDeclarationPaths) {
  const typeDeclarations = {}
  for (const rel of typeDeclarationPaths) {
    const relSrc = `src/${rel}`
    typeDeclarations[relSrc] = sha256(readFileSync(join(SRC_DIR, rel)))
  }
  const files = {}
  for (const item of outputs) {
    files[item.relSrc] = {
      srcSha256: item.srcSha256,
      out: item.relOut,
      outSha256: item.outSha256,
    }
  }
  const manifest = {
    version: 1,
    esbuildVersion: esbuild.version,
    tsconfigSha256: sha256(readFileSync(TSCONFIG_PATH)),
    buildScriptSha256: sha256(readFileSync(BUILD_SCRIPT_PATH)),
    typeDeclarations,
    files,
  }
  return Buffer.from(`${JSON.stringify(manifest, null, 2)}\n`, 'utf8')
}

async function main() {
  const args = process.argv.slice(2)
  let checkOnly = false
  for (const arg of args) {
    if (arg === '--check') checkOnly = true
    else {
      console.error(`Usage: node scripts/build.mjs [--check]`)
      process.exit(2)
    }
  }

  runTypecheck()
  const { sources, typeDeclarations } = collectInputs()
  const outputs = await compileSources(sources)
  const manifestBuf = buildManifest(outputs, typeDeclarations)

  if (checkOnly) {
    const mismatches = []
    for (const item of outputs) {
      if (!existsSync(item.absOut)) {
        mismatches.push(`missing built file ${item.relOut} for ${item.relSrc}`)
        continue
      }
      const existing = readFileSync(item.absOut)
      if (!existing.equals(item.outBuf)) {
        mismatches.push(`stale built file ${item.relOut} (differs from ${item.relSrc})`)
      }
    }
    if (!existsSync(MANIFEST_PATH)) {
      mismatches.push('missing .build-manifest.json')
    } else if (!readFileSync(MANIFEST_PATH).equals(manifestBuf)) {
      mismatches.push('stale .build-manifest.json')
    }
    if (mismatches.length > 0) {
      for (const line of mismatches) {
        console.error(`antigravity build check failed: ${line}`)
      }
      console.error('Regenerate with:\n  cd integrations/antigravity && npm run build')
      process.exit(1)
    }
    return
  }

  for (const item of outputs) {
    writeAtomic(item.absOut, item.outBuf)
  }
  writeAtomic(MANIFEST_PATH, manifestBuf)
}

await main()
