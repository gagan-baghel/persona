// A fake `personad mcp` for the MCP proxy tests: lists two tools and answers a tools/call with the name and arguments
// it received. Usage: node fake-mcp-server.mjs
import { createInterface } from 'node:readline'
import { readFileSync } from 'node:fs'

const catalog = process.argv[2] ? JSON.parse(readFileSync(process.argv[2], 'utf8')) : [
  { name: 'todo_create', description: 'Add a to-do', inputSchema: { type: 'object', properties: { title: { type: 'string' } } } },
  { name: 'agents_list', description: 'List the Agents', inputSchema: { type: 'object', properties: {} } },
]
const toolList = Array.isArray(catalog) ? { tools: catalog } : catalog
const { tools } = toolList
// A loaded box can still be inside tools/list when the companion's first confirmation window expires.
const listDelayMs = Number(toolList.listDelayMs || 0)
const send = (msg) => process.stdout.write(JSON.stringify(msg) + '\n')
let pendingList
createInterface({ input: process.stdin }).on('line', (line) => {
  const msg = JSON.parse(line)
  if (msg.method === 'tools/list') {
    const response = msg.params?.fail
      ? { error: { code: -32603, message: 'fixture list failure' } }
      : { result: msg.params?.fixtureList ?? toolList }
    const reply = { jsonrpc: '2.0', id: msg.id, ...response }
    if (msg.params?.hold) pendingList = reply
    else if (listDelayMs > 0) setTimeout(() => send(reply), listDelayMs)
    else send(reply)
  }
  else if (msg.method === 'test/echo') send({ jsonrpc: '2.0', id: msg.id, result: msg.params })
  else if (msg.method === 'tools/call') {
    const { name, arguments: args } = msg.params
    if (!tools.some((t) => t.name === name)) send({ jsonrpc: '2.0', id: msg.id, error: { code: -32602, message: `unknown tool ${name}` } })
    else if (name === 'tool_catalog') send({ jsonrpc: '2.0', id: msg.id, result: { tools } })
    else if (name === 'agent_send' && Array.isArray(args)) {
      send({ jsonrpc: '2.0', id: msg.id, error: { code: -32602, message: 'arguments must be a JSON object' } })
    } else if (name === 'agent_send' && !args.text) {
      send({ jsonrpc: '2.0', id: msg.id, result: { isError: true, content: [{ type: 'text', text: 'text is empty' }] } })
    } else if (typeof args?.raw_text === 'string') {
      send({ jsonrpc: '2.0', id: msg.id, result: { content: [{ type: 'text', text: args.raw_text }] } })
    } else send({ jsonrpc: '2.0', id: msg.id, result: { content: [{ type: 'text', text: JSON.stringify({ name, args }) }] } })
    if (pendingList) {
      send(pendingList)
      pendingList = undefined
    }
  } else if (msg.id !== undefined) send({ jsonrpc: '2.0', id: msg.id, result: {} })
})
