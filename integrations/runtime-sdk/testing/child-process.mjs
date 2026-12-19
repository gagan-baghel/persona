// For a runtime's rule tests: every call a source file makes to a node:child_process function, so a test can require
// options of all of them, such as windowsHide (#24417). It reads source text and runs nothing.

const STARTERS = new Set(['spawn', 'spawnSync', 'exec', 'execSync', 'execFile', 'execFileSync', 'fork'])

/** The local names a file binds to child_process starters: named imports, and promisify(name) wrappers of them. */
function starterNames(source) {
  const names = new Set()
  for (const m of source.matchAll(/import\s*\{([^}]*)\}\s*from\s*["']node:child_process["']/g)) {
    for (const part of m[1].split(',')) {
      const spec = part.trim()
      if (!spec || spec.startsWith('type ')) continue
      const [imported, local = imported] = spec.split(/\s+as\s+/).map(s => s.trim())
      if (STARTERS.has(imported)) names.add(local)
    }
  }
  for (const name of [...names]) {
    for (const m of source.matchAll(new RegExp(`([\\w$]+)\\s*=\\s*promisify\\(\\s*${name}\\s*\\)`, 'g'))) names.add(m[1])
  }
  return names
}

/**
 * Each call of a child_process starter in source, as { name, text } with the call's whole argument list (matched
 * parentheses; parentheses inside string literals are skipped). imports says whether the file imports any starter, so
 * a caller can tell a file without calls from one whose calls were missed.
 * @param {string} source
 * @returns {{ imports: boolean, calls: { name: string, text: string }[] }}
 */
export function childProcessCalls(source) {
  const names = starterNames(source)
  const calls = []
  for (const name of names) {
    for (const m of source.matchAll(new RegExp(`(?<![\\w$.])${name}\\(`, 'g'))) {
      let depth = 0
      let quote = ''
      let i = m.index + name.length
      for (; i < source.length; i++) {
        const c = source[i]
        if (quote) {
          if (c === '\\') i++
          else if (c === quote) quote = ''
          continue
        }
        if (c === '"' || c === "'" || c === '`') quote = c
        else if (c === '(') depth++
        else if (c === ')' && --depth === 0) break
      }
      calls.push({ name, text: source.slice(m.index, i + 1) })
    }
  }
  return { imports: names.size > 0, calls }
}

/** Whether a call's text passes windowsHide: true (or esbuild's !0). */
export const hidesWindow = (text) => /\bwindowsHide\s*:\s*(true|!0)\b/.test(text)
