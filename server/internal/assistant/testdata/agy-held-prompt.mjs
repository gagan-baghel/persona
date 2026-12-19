import { appendFileSync, existsSync, mkdirSync, writeFileSync } from 'node:fs'
import { basename, join } from 'node:path'
import { createInterface } from 'node:readline'

const dir = process.env.AGY_QUEUE_FIXTURE_DIR
const agyDir = join(dir, 'export')

if (process.argv[2] === 'runtime') {
  const { createAgyRuntime } = await import('../../../../integrations/antigravity/lib/runtime.js')
  const runtime = createAgyRuntime({
    launcher: 'fixture-agy', agyBin: join(dir, 'fixture-agy'), agyDir, socketPath: process.argv[3],
    quietSettleMs: 80, exportPollMs: 20, interruptSettleMs: 2_000,
  })
  runtime.start()
  process.on('SIGINT', async () => { await runtime.stop(); process.exit(0) })
} else if (process.argv.includes('models')) {
  console.log('fixture-model\tFixture Model')
} else if (process.argv.includes('acp')) {
  serve()
}

function serve() {
  const receiverID = '11111111-2222-4333-8444-555555555555'
  const senderID = '11111111-2222-4333-8444-666666666666'
  const send = msg => process.stdout.write(JSON.stringify({ jsonrpc: '2.0', ...msg }) + '\n')
  let id, generated, index = 0
  const step = (type, fields) => appendFileSync(join(generated, 'logs', 'transcript_full.jsonl'), JSON.stringify({
    type, step_index: index++, status: 'DONE', created_at: new Date().toISOString(), ...fields,
  }) + '\n')

  createInterface({ input: process.stdin }).on('line', line => {
    const request = JSON.parse(line)
    const reply = result => send({ id: request.id, result })
    if (request.method === 'initialize') return reply({
      protocolVersion: 1, agentInfo: { name: 'fixture-agy', version: '1.5.12' },
      agentCapabilities: { sessionCapabilities: { additionalDirectories: {} } },
    })
    if (request.method === 'session/cancel') return appendFileSync(join(dir, 'cancel'), 'cancel\n')
    if (request.method === 'session/new' || request.method === 'session/resume') {
      if (!id) {
        id = request.params.sessionId || (basename(request.params.cwd) === 'sender' ? senderID : receiverID)
        generated = join(agyDir, 'brain', id, '.system_generated')
        mkdirSync(join(generated, 'logs'), { recursive: true })
        mkdirSync(join(generated, 'tasks'), { recursive: true })
        appendFileSync(join(dir, 'workers-agy-' + id), process.pid + '\n')
      }
      return reply({
        sessionId: id,
        models: { currentModelId: 'fixture-model', availableModels: [{ modelId: 'fixture-model' }] },
        modes: { currentModeId: 'default' },
      })
    }
    if (request.method !== 'session/prompt') return reply({})
    const text = request.params.prompt.filter(block => block.type === 'text').map(block => block.text).join('\n')
    step('USER_INPUT', { source: 'USER_EXPLICIT', content: text })
    if (text.includes('Start background checks')) {
      for (const [task, daemon] of [['task-4140', false], ['task-2', true]]) {
        const log = join(generated, 'tasks', task + '.log')
        writeFileSync(log, '')
        step('PLANNER_RESPONSE', { tool_calls: [{ name: 'run_command', args: { CommandLine: 'run checks', IsDaemon: daemon } }] })
        step('GENERIC', {
          status: 'RUNNING',
          content: 'Tool is running as a background task with task id: ' + id + '/' + task + '\nTask logs are available at: ' + log,
        })
        if (daemon) setInterval(() => appendFileSync(log, 'still running\n'), 20).unref()
      }
      const pending = setInterval(() => {
        if (!existsSync(join(dir, 'release'))) return
        clearInterval(pending)
        step('PLANNER_RESPONSE', { content: 'The foreground checks finished.' })
      }, 10)
      // The first native request stays open after the final reply is exported.
      return
    }
    const content = 'Input accepted.'
    step('PLANNER_RESPONSE', { content })
    send({ method: 'session/update', params: {
      sessionId: id, update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: content } },
    } })
    reply({ stopReason: 'end_turn' })
  })
}
