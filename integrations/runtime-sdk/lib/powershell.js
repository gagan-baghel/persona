import { execFileSync } from 'node:child_process'
import { readFileSync, statSync } from 'node:fs'
import { homedir } from 'node:os'
import { win32 } from 'node:path'

const checked = new Map()
function envPathValue(env) {
  const key = Object.keys(env).find(k => k.toUpperCase() === 'PATH')
  return key ? env[key] : ''
}
function unquotePathDir(dir) {
  const trimmed = dir.trim()
  return trimmed.length >= 2 && trimmed.startsWith('"') && trimmed.endsWith('"') ? trimmed.slice(1, -1) : trimmed
}
function probeVersion(path, args, options) {
  return execFileSync(path, args, { ...options, windowsHide: true })
}
function configuredShell(env) {
  const base = env.APPDATA || win32.join(env.USERPROFILE || homedir(), 'AppData', 'Roaming')
  let text
  try { text = readFileSync(win32.join(base, 'herdr', 'config.toml'), 'utf8') } catch (err) { if (err.code === 'ENOENT') return ''; throw err }
  const section = text.match(/^\s*\[terminal\]\s*$([\s\S]*?)(?=^\s*\[|$(?![\s\S]))/m)?.[1] || ''
  const value = section.match(/^\s*default_shell\s*=\s*("(?:[^"\\]|\\.)*"|'[^']*')\s*(?:#.*)?$/m)?.[1]
  if (!value) return ''
  return value.startsWith("'") ? value.slice(1, -1) : JSON.parse(value)
}
/** Select and verify PS7; explicit invalid configuration never chooses another shell. */
export function powerShell({ env = process.env, configured, probe = probeVersion, file = statSync } = {}) {
  const explicit = env.PERSONA_PWSH || (configured ?? configuredShell(env))
  const candidates = explicit ? [explicit] : [
    ...(envPathValue(env) || '').split(';').map(unquotePathDir).filter(Boolean).map(dir => win32.join(dir, 'pwsh.exe')),
    ...[env.ProgramW6432, env.ProgramFiles, env.LOCALAPPDATA && win32.join(env.LOCALAPPDATA, 'Microsoft')].filter(Boolean).map(dir => win32.join(dir, 'PowerShell', '7', 'pwsh.exe')),
  ]
  for (const path of candidates) {
    if (!win32.isAbsolute(path) || win32.basename(path).toLowerCase() !== 'pwsh.exe') {
      if (explicit) throw new Error('PowerShell 7 requires an absolute pwsh.exe path')
      continue
    }
    let info
    try { info = file(path); if (!info.isFile()) throw new Error('not a file') } catch (err) { if (explicit) throw err; continue }
    const key = `${path.toLowerCase()}:${info.size}:${info.mtimeMs}`
    if (!checked.has(key)) {
      try {
        probe(path, ['-NoLogo', '-NoProfile', '-NonInteractive', '-Command', 'if ($PSVersionTable.PSVersion.Major -lt 7) { exit 1 }'], { timeout: 5000, stdio: 'ignore', windowsHide: true })
      } catch (err) {
        if (explicit) throw err
        continue
      }
      checked.set(key, true)
    }
    return path
  }
  throw new Error('PowerShell 7 is required; configure PERSONA_PWSH or install pwsh.exe')
}
export function powerShellEnvironment(path, env = process.env) {
  const result = { ...env }
  const key = Object.keys(result).find(k => k.toUpperCase() === 'PATH')
  const prior = key ? result[key] : ''
  if (key) delete result[key]
  result.PERSONA_PWSH = path
  const dir = win32.dirname(path)
  result.PATH = unquotePathDir((prior || '').split(';')[0]).toLowerCase() === dir.toLowerCase() ? prior : `${dir}${prior ? `;${prior}` : ''}`
  return result
}
