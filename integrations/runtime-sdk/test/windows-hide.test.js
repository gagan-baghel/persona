import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { childProcessCalls, hidesWindow } from '../testing/child-process.mjs'

const root = join(dirname(fileURLToPath(import.meta.url)), '..')

// A runtime runs in a runner, which has no console on Windows: a console child started without windowsHide gets a
// console of its own there, which Windows 11 shows as a Windows Terminal window (#24417).
test('every child process the SDK starts hides its window on Windows', () => {
  const files = ['index.js', ...readdirSync(join(root, 'lib')).filter(f => f.endsWith('.js')).map(f => join('lib', f))]
  const starts = []
  for (const file of files) {
    const { imports, calls } = childProcessCalls(readFileSync(join(root, file), 'utf8'))
    if (imports) assert.ok(calls.length > 0, `${file} imports node:child_process but no call of it was found`)
    for (const call of calls) starts.push({ file, ...call })
  }
  assert.ok(starts.some(s => s.file === join('lib', 'package.js')), 'the PowerShell start-time probe in lib/package.js was not found')
  for (const s of starts) assert.ok(hidesWindow(s.text), `${s.file}: ${s.name}(...) has no windowsHide: true`)
})

test('childProcessCalls finds named, aliased and promisified starters and skips parentheses in strings', () => {
  const source = 'import{spawn as sp,execFile,type X}from"node:child_process";const run=promisify(execFile);' +
    'sp("a(",[")"],{windowsHide:!0});run(bin,[],{env});execFile(p,[],(e)=>{f("x)")})'
  const { imports, calls } = childProcessCalls(source)
  assert.equal(imports, true)
  assert.deepEqual(calls.map(c => [c.name, hidesWindow(c.text)]), [['sp', true], ['execFile', false], ['run', false]])
  assert.equal(calls.find(c => c.name === 'execFile').text, 'execFile(p,[],(e)=>{f("x)")})')
  assert.deepEqual(childProcessCalls('import { readFileSync } from "node:fs"; spawn("x")'), { imports: false, calls: [] })
})
