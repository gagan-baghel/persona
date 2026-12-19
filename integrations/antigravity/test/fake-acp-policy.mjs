// A fake `agy acp` for supervision-policy.test.js.
//
// Flags:
//   --record <path>            append one JSON line per inbound request/notification
//   --no-additional-dirs       omit agentCapabilities.sessionCapabilities.additionalDirectories
//   --fail-resume              reject session/resume requests with an ACP error
//   --ignore-term              stay up after SIGTERM and stdin close
//
// Prompt behavior:
//   text containing 'hold'     keeps session/prompt open until session/cancel arrives
//   anything else              immediately emits a short agent message and ends with end_turn
import { appendFileSync, existsSync } from 'node:fs'
import { randomUUID } from 'node:crypto'
import { createInterface } from 'node:readline'

if (process.argv.includes('models')) {
  console.log('test-model\tTest Model')
  process.exit(0)
}

const recordFile = process.argv[process.argv.indexOf('--record') + 1]
const noAdditionalDirs = process.argv.includes('--no-additional-dirs')
const failResume = process.argv.includes('--fail-resume')
const ignoreTerm = process.argv.includes('--ignore-term')
const flagValue = (name) => {
  const index = process.argv.indexOf(name)
  return index >= 0 ? process.argv[index + 1] : undefined
}
const resumeDefaultModel = flagValue('--resume-default-model')
const rejectModel = flagValue('--reject-model')
const initGate = flagValue('--init-gate')
const newSessionGate = flagValue('--new-session-gate')
const resumeGate = flagValue('--resume-gate')
const setModelGate = flagValue('--set-model-gate')
const setModeGate2 = flagValue('--set-mode-gate-2')
const termGate = flagValue('--term-gate')
const exitOnCancel = process.argv.includes('--exit-on-cancel')
let setModeSeen = 0
const waitGate = (file, onHold, done) => {
  if (!file || existsSync(file)) return done()
  onHold?.()
  const t = setInterval(() => {
    if (existsSync(file)) {
      clearInterval(t)
      done()
    }
  }, 10)
}
const record = (o) => appendFileSync(recordFile, `${JSON.stringify({ worker: process.pid, ...o })}\n`)
const send = (o) => process.stdout.write(`${JSON.stringify(o)}\n`)

const turns = new Map() // sessionId -> { id }
let nextPermission = 1

function askPermission(sessionId) {
  const id = `permission-${nextPermission++}`
  send({ jsonrpc: '2.0', id, method: 'session/request_permission', params: {
    sessionId, toolCall: { toolCallId: id, title: 'run_command', rawInput: { CommandLine: 'pwd' } },
    options: [{ kind: 'allow_once', optionId: 'yes' }, { kind: 'reject_once', optionId: 'no' }],
  } })
}

function onRequest(msg) {
  const { id, method, params } = msg
  const answer = (result) => send({ jsonrpc: '2.0', id, result })
  switch (method) {
    case 'initialize':
      return waitGate(
        initGate,
        () => record({ initHolding: process.pid }),
        () => answer({
          protocolVersion: 1,
          agentInfo: { name: 'fake-agy', version: '1.5.12' },
          agentCapabilities: noAdditionalDirs
            ? { sessionCapabilities: {} }
            : { sessionCapabilities: { additionalDirectories: {} } },
        }),
      )
    case 'session/new': {
      const sessionId = randomUUID()
      return waitGate(
        newSessionGate,
        () => record({ newSessionHolding: sessionId }),
        () => answer({
          sessionId,
          models: { currentModelId: 'test-model', availableModels: [{ modelId: 'test-model', name: 'Test Model' }] },
        }),
      )
    }
    case 'session/resume':
      return waitGate(
        resumeGate,
        () => record({ resumeHolding: params?.sessionId }),
        () => {
          if (failResume) {
            return send({ jsonrpc: '2.0', id, error: { code: -32000, message: 'session/resume refused additionalDirectories' } })
          }
          if (resumeDefaultModel) {
            return answer({
              models: {
                currentModelId: resumeDefaultModel,
                availableModels: [{ modelId: resumeDefaultModel, name: resumeDefaultModel }],
              },
            })
          }
          return answer({})
        },
      )
    case 'session/set_model':
      return waitGate(
        setModelGate,
        () => record({ setModelHolding: params?.sessionId }),
        () => {
          if (rejectModel && params?.modelId === rejectModel) {
            return send({ jsonrpc: '2.0', id, error: { code: -32602, message: `Unknown model ${params.modelId}` } })
          }
          return answer({})
        },
      )
    case 'session/set_mode':
      setModeSeen++
      if (setModeGate2 && setModeSeen === 1) {
        // Send the drift before the response so it is observed while the first set_mode call is still
        // completing. Its completion must not erase the update; runTurn then re-applies mode at the 2nd-call gate.
        send({ jsonrpc: '2.0', method: 'session/update', params: { sessionId: params?.sessionId, update: { sessionUpdate: 'current_mode_update', currentModeId: 'default' } } })
        answer({})
        return
      }
      if (setModeGate2 && setModeSeen === 2) {
        return waitGate(
          setModeGate2,
          () => record({ setModeHolding: params?.sessionId }),
          () => answer({}),
        )
      }
      return answer({})
    case 'session/close':
      return answer({})
    case 'session/set_config_option':
      answer({})
      if (params.value === 'wake-idle') {
        send({
          jsonrpc: '2.0',
          method: 'session/update',
          params: {
            sessionId: params.sessionId,
            update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'autonomous step' } },
          },
        })
      }
      if (params.value === 'ask-idle') askPermission(params.sessionId)
      return
    case 'session/prompt': {
      const sessionId = params.sessionId
      const text = params.prompt?.find((b) => b.type === 'text')?.text || ''
      if (text === 'signed-out') return send({ jsonrpc: '2.0', id, error: { code: -32603, message: 'Please sign in' } })
      if (text === 'quota') return send({ jsonrpc: '2.0', id, error: { code: -32603, message: 'RESOURCE_EXHAUSTED (code 429): Individual quota reached.' } })
      if (text.includes('hold') || text === 'ask') {
        turns.set(sessionId, { id })
        if (text === 'ask') askPermission(sessionId)
        return
      }
      send({
        jsonrpc: '2.0',
        method: 'session/update',
        params: {
          sessionId,
          update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'ok' } },
        },
      })
      record({ ended: sessionId })
      return answer({ stopReason: 'end_turn' })
    }
    default:
      return send({ jsonrpc: '2.0', id, error: { code: -32601, message: `Method not found: ${method}` } })
  }
}

function onNotification(msg) {
  if (msg.method !== 'session/cancel') return
  const sessionId = msg.params?.sessionId
  if (exitOnCancel) process.exit(0)
  const turn = turns.get(sessionId)
  if (!turn) return
  turns.delete(sessionId)
  record({ ended: sessionId })
  send({ jsonrpc: '2.0', id: turn.id, result: { stopReason: 'cancelled' } })
}

if (ignoreTerm) {
  process.on('SIGTERM', () => record({ term: process.pid }))
  setInterval(() => {}, 60_000)
} else if (termGate) {
  const keepAlive = setInterval(() => {}, 60_000)
  process.on('SIGTERM', () => {
    record({ term: process.pid })
    waitGate(termGate, null, () => {
      clearInterval(keepAlive)
      process.exit(0)
    })
  })
}
record({
  started: process.pid,
  cwd: process.cwd(),
  nativeLog: flagValue('--log-file'),
  fakeExtensionCredential: process.env.EXAMPLE_EXTENSION_CREDENTIAL ?? null,
  fakeExtensionAccount: process.env.EXAMPLE_EXTENSION_ACCOUNT ?? null,
  path: process.env.PATH ?? '',
})
const rl = createInterface({ input: process.stdin, crlfDelay: Infinity })
rl.on('line', (line) => {
  if (!line.trim()) return
  const msg = JSON.parse(line)
  record(msg)
  if (msg.method && msg.id !== undefined) onRequest(msg)
  else if (msg.method) onNotification(msg)
})
rl.on('close', () => { if (!ignoreTerm && !termGate) process.exit(0) })
