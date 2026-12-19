import { randomUUID } from 'node:crypto'
import { mkdir, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises'
import { homedir } from 'node:os'
import { join, resolve } from 'node:path'

export const nativeID = /^[a-zA-Z0-9_-]{1,120}$/
export const personaID = /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$/

export function stateHome(env) {
  const configured = env.KIRO_PERSONA_STATE?.trim()
  if (configured) return resolve(configured)
  return join(env.USERPROFILE || env.HOME || homedir(), '.persona', 'kiro-runtime')
}

// Kiro owns transcript storage. This only binds Persona's start identity to the native ACP ID.
export function identities(home, log) {
  const dir = join(home, 'identities')
  const records = new Map()
  return {
    get: (raw) => records.get(raw),
    async load() {
      const files = await readdir(dir).catch((error) => {
        if (error.code === 'ENOENT') return []
        throw error
      })
      for (const file of files) {
        if (!file.endsWith('.json')) continue
        const raw = file.slice(0, -5)
        if (!nativeID.test(raw)) continue
        try {
          const value = JSON.parse(await readFile(join(dir, file), 'utf8'))
          if (value?.version === 1 && typeof value.id === 'string' && personaID.test(value.id)) {
            // Older records are `{version: 1, id}`; the assistant flag was added later and is optional.
            records.set(raw, { id: value.id, assistant: value.assistant === true })
          } else {
            log('Ignored an invalid Kiro session identity record')
          }
        } catch {
          log('Could not read a Kiro session identity record')
        }
      }
    },
    async save(raw, id, { assistant = false } = {}) {
      await mkdir(dir, { recursive: true, mode: 0o700 })
      const destination = join(dir, raw + '.json')
      const temporary = destination + '.' + randomUUID() + '.tmp'
      try {
        // Keeping version 1 means an older companion still reads the record; the assistant
        // flag is additive and only written when it is true.
        await writeFile(temporary, JSON.stringify({ version: 1, id, ...(assistant ? { assistant: true } : {}) }), {
          mode: 0o600, flag: 'wx',
        })
        await rename(temporary, destination)
      } finally {
        await rm(temporary, { force: true })
      }
      records.set(raw, { id, assistant: assistant === true })
    },
  }
}
