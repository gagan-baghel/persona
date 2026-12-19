import { randomUUID } from 'node:crypto'
import { appendFileSync, existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { join } from 'node:path'
import { createInterface } from 'node:readline'
import { setTimeout as delay } from 'node:timers/promises'

const [, , events, command] = process.argv
const { HOME, PERSONA_AGY_PROFILE, ANTIGRAVITY_CLI_CONFIG_DIR: dir, AGY_CLI_FORCE_FILE_TOKEN_STORAGE: storage } = process.env
const profile = PERSONA_AGY_PROFILE || 'native'
const model = `${profile}-model`
const record = (kind, fields = {}) => appendFileSync(events, JSON.stringify({ kind, profile, pid: process.pid, ...fields }) + '\n')
record(command, { home: HOME, dir, storage, geminiDir: process.env.ANTIGRAVITY_GEMINI_DIR })
if (command === 'models') {
  console.log(`${model}\t${profile} Model`)
  process.exit(0)
}

const tokenFile = join(dir, 'antigravity-oauth-token')
const token = existsSync(tokenFile) ? JSON.parse(readFileSync(tokenFile)).refresh_token : 'native'
const server = createServer((req, res) => {
  if (req.method !== 'POST') return res.writeHead(404).end()
  const method = req.url.split('/').at(-1)
  record('quota', { method, token })
  res.end(JSON.stringify(method === 'RetrieveUserQuotaSummary'
    ? { response: { buckets: [{ bucketId: '5h', window: '18000s', remainingFraction: 0.75 }] } }
    : { userStatus: { email: `${profile}@example.com` } }))
})
await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
writeFileSync(process.argv[process.argv.indexOf('--log-file') + 1], `Language server listening on random port at ${server.address().port} for HTTP\n`)

const send = message => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...message }) + '\n')
const authRequired = () => ({ code: -32000, message: 'Authentication required' })
const models = { currentModelId: model, availableModels: [{ modelId: model, name: `${profile} Model` }] }
let authenticated = false
createInterface({ input: process.stdin }).on('line', async line => {
  const { method, id, params } = JSON.parse(line)
  if (id === undefined) return
  const sessionId = params?.sessionId
  switch (method) {
    case 'initialize':
      return send({ id, result: { protocolVersion: 1, authMethods: [{ id: 'oauth-personal' }] } })
    case 'authenticate':
      record('authenticate', { method: params.methodId })
      authenticated = !existsSync(join(dir, 'auth-fails'))
      return authenticated ? send({ id, result: {} }) : send({ id, error: authRequired() })
    case 'session/new': {
      if (existsSync(join(dir, 'auth-required')) && !authenticated) return send({ id, error: authRequired() })
      const newId = randomUUID()
      mkdirSync(join(dir, 'brain', newId), { recursive: true })
      record('new', { sessionId: newId })
      return send({ id, result: { sessionId: newId, models } })
    }
    case 'session/prompt': {
      const text = params.prompt.map(block => block.text).join(' ')
      record('prompt', { sessionId, text, token })
      const gate = /hold:(\S+)/.exec(text)?.[1]
      while (gate && !existsSync(gate)) await delay(10)
      const logs = join(dir, 'brain', sessionId, '.system_generated', 'logs')
      mkdirSync(logs, { recursive: true })
      const reply = `${profile}:${text}`
      send({ method: 'session/update', params: { sessionId, update: {
        sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: reply },
      } } })
      const rows = [
        { step_index: 0, source: 'USER_EXPLICIT', type: 'USER_INPUT', status: 'DONE', content: text },
        { step_index: 1, source: 'MODEL', type: 'PLANNER_RESPONSE', status: 'DONE', content: reply },
      ]
      writeFileSync(join(logs, 'transcript_full.jsonl'), rows.map(row => JSON.stringify(row)).join('\n') + '\n')
      record('reply', { sessionId, text, token })
      return send({ id, result: { stopReason: 'end_turn' } })
    }
    default:
      return send({ id, result: {} })
  }
})
process.stdin.on('end', () => server.close(() => process.exit(0)))
