import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { childProcessCalls, hidesWindow } from '../../runtime-sdk/testing/child-process.mjs'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')

// The companion runs in a runner, which has no console on Windows: a console child started without windowsHide gets a
// console of its own there, which Windows 11 shows as a Windows Terminal window (#24417). Its children (agy acp,
// agy usage, agy models, the remote-agent probe, the MCP proxy's server) all hide theirs.
test('every child process the Antigravity runtime starts hides its window on Windows', () => {
  const files = [...readdirSync(root).filter(f => f.endsWith('.mjs')),
    ...readdirSync(join(root, 'lib')).filter(f => f.endsWith('.js')).map(f => join('lib', f))]
  const starts = []
  for (const file of files) {
    const { imports, calls } = childProcessCalls(readFileSync(join(root, file), 'utf8'))
    if (imports) assert.ok(calls.length > 0, `${file} imports node:child_process but no call of it was found`)
    for (const call of calls) starts.push({ file, ...call })
  }
  for (const file of ['lib/acp.js', 'lib/models.js', 'lib/remote-agent.js', 'mcp-proxy.mjs']) {
    assert.ok(starts.some(s => s.file === join(...file.split('/'))), `no child process start found in ${file}`)
  }
  for (const s of starts) assert.ok(hidesWindow(s.text), `${s.file}: ${s.name}(...) has no windowsHide: true`)
})
