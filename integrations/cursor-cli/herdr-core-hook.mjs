import { isAbsolute } from 'node:path'
import { cursorCoreBinding, cursorCoreClient, cursorCoreForeground, cursorCoreLabel } from './herdr-core-terminal.mjs'
import { cursorSessionId } from './store.mjs'

async function register() {
  const terminal = process.env.HC_TERMINAL_ID
  const socket = process.env.PERSONA_CURSOR_HERDR_CORE_SOCKET || process.env.HC_SOCKET
  if (!terminal || !socket || !isAbsolute(socket)) return

  let body = ''
  for await (const chunk of process.stdin) {
    body += chunk
    if (body.length > 1024 * 1024) return
  }
  const { hook_event_name: event, conversation_id: conversation, session_id: session } = JSON.parse(body)
  const nativeId = conversation ?? session
  if (!cursorSessionId(nativeId) || (conversation && session && conversation !== session) ||
      !['sessionStart', 'beforeSubmitPrompt', 'sessionEnd'].includes(event)) return

  const call = cursorCoreClient(socket)
  const target = await call('terminal.get', { terminal })
  if (target?.address !== terminal || !cursorCoreForeground(target)) return
  const binding = cursorCoreBinding(target, nativeId)
  const current = target.labels?.[cursorCoreLabel]
  if (event === 'sessionEnd' ? current !== binding : current === binding) return
  await call('terminal.label', { terminal, labels: { [cursorCoreLabel]: event === 'sessionEnd' ? '' : binding } })
}

try {
  await register()
} catch {
  // An unavailable Core must not interrupt Cursor's normal operation.
  console.error('Persona could not register this Cursor session with Herdr Core')
}
console.log('{}')
