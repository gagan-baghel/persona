import { spawn } from 'node:child_process'
import { EventEmitter } from 'node:events'
import { createInterface } from 'node:readline'

// Grok uses ACP over newline-delimited JSON. Requests from a former process must never be answered on its successor.
export class GrokAcp extends EventEmitter {
  constructor({ bin = 'grok', args = ['agent', '--no-leader', 'stdio'], env = process.env, log = () => {}, request, killGraceMs = 3000 } = {}) {
    super()
    Object.assign(this, { bin, args, env, log, request, killGraceMs })
    this.pending = new Map()
    this.retiring = new Map()
    this.nextId = 0
    this.generation = 0
  }

  async ready() {
    if (this.stopped) throw new Error('Grok runtime is stopped')
    if (this.starting) return this.starting
    const child = spawn(this.bin, this.args, { env: this.env, stdio: ['pipe', 'pipe', 'pipe'] })
    this.child = child
    this.generation++
    const lines = createInterface({ input: child.stdout, crlfDelay: Infinity })
    this.lines = lines
    lines.on('line', (line) => {
      let msg
      try { msg = JSON.parse(line) } catch { return }
      if (!msg || typeof msg !== 'object' || Array.isArray(msg) || child !== this.child) return
      if (msg.method) {
        if (msg.id === undefined) this.emit('notification', msg.method, msg.params)
        else void this.answer(child, msg)
      } else if (msg.id !== undefined) {
        const pending = this.pending.get(msg.id)
        if (!pending) return
        this.pending.delete(msg.id)
        clearTimeout(pending.timer)
        if (msg.error) pending.reject(Object.assign(new Error(msg.error.message || 'Grok ACP request failed'), { code: msg.error.code }))
        else pending.resolve(msg.result)
      }
    })
    // stderr can contain provider credentials or user content. Keep it drained; failures name the protocol operation.
    child.stderr.on('error', (error) => this.log(`Grok stderr error: ${error?.message ?? error}`))
    child.stderr.resume()
    child.stdout.on('error', (error) => { void this._retire(child, error) })
    lines.on('error', (error) => { void this._retire(child, error) })
    child.on('error', (error) => this.lost(child, error))
    child.stdin.on('error', (error) => { void this._retire(child, error) })
    child.on('exit', (code, signal) => this.lost(child, new Error(`Grok exited (${signal || code})`)))
    this.starting = this.raw('initialize', {
      protocolVersion: 1, clientCapabilities: {}, clientInfo: { name: 'persona', version: '0.1.0' },
    }, 30_000).then((value) => {
      if (this.stopped || this.child !== child) throw new Error('Grok runtime is stopped')
      this.initialized = value
      if (!value?.agentCapabilities?._meta?.['x.ai/hooks']?.blockingEvents?.includes('pre_tool_use')) {
        throw new Error('This Grok version does not support the tool hooks required by Persona')
      }
      return value
    }).catch((error) => { void this._retire(child, error); throw error })
    return this.starting
  }

  _retire(child, error) {
    this.lost(child, error)
    return this._terminate(child)
  }

  _terminate(child) {
    if (!child || !child.pid || child.exitCode !== null || child.signalCode) return Promise.resolve()
    const existing = this.retiring.get(child)
    if (existing) return existing
    let settled = false
    const donePromise = new Promise((resolve) => {
      let timer = null
      const finish = () => {
        if (settled) return
        settled = true
        if (timer) clearTimeout(timer)
        child.off('exit', finish)
        child.off('error', finish)
        this.retiring.delete(child)
        resolve()
      }
      child.once('exit', finish)
      child.once('error', finish)
      if (child.exitCode !== null || child.signalCode) { finish(); return }
      timer = setTimeout(() => {
        if (child.exitCode !== null || child.signalCode) { finish(); return }
        try { if (!child.kill('SIGKILL')) finish() } catch { finish() }
      }, this.killGraceMs)
      timer.unref?.()
      try { if (!child.kill('SIGTERM')) finish() } catch { finish() }
    })
    if (!settled) this.retiring.set(child, donePromise)
    return donePromise
  }

  lost(child, error) {
    if (this.child !== child) return
    this.child = null
    this.starting = null
    this.lines?.close()
    this.lines = null
    for (const pending of this.pending.values()) { clearTimeout(pending.timer); pending.reject(error) }
    this.pending.clear()
    this.emit('gone', error)
  }

  _stdinWritable(child) {
    const stdin = child?.stdin
    return Boolean(stdin && !stdin.destroyed && !stdin.writableEnded && stdin.writable)
  }

  async answer(child, msg) {
    let response
    try {
      if (!this.request) throw new Error(`Unsupported Grok request: ${msg.method}`)
      response = { result: await this.request(msg.method, msg.params) }
    } catch (error) {
      response = { error: { code: -32000, message: error.message } }
    }
    if (this.child !== child || !this._stdinWritable(child)) return
    let payload
    try {
      payload = `${JSON.stringify({ jsonrpc: '2.0', id: msg.id, ...response })}\n`
    } catch (error) {
      payload = `${JSON.stringify({ jsonrpc: '2.0', id: msg.id, error: { code: -32000, message: error?.message ?? 'Grok ACP response could not be serialized' } })}\n`
    }
    try {
      child.stdin.write(payload)
    } catch (error) {
      this.log(`Grok ACP answer write failed: ${error?.message ?? error}`)
      void this._retire(child, error)
    }
  }

  raw(method, params, timeout = 30_000) {
    const child = this.child
    if (!this._stdinWritable(child)) return Promise.reject(new Error('Grok is not connected'))
    const id = ++this.nextId
    let payload
    try {
      payload = `${JSON.stringify({ jsonrpc: '2.0', id, method, params })}\n`
    } catch (error) {
      return Promise.reject(error)
    }
    return new Promise((resolve, reject) => {
      const timer = timeout ? setTimeout(() => {
        this.pending.delete(id)
        reject(new Error(`Grok ${method} timed out`))
      }, timeout) : null
      timer?.unref?.()
      this.pending.set(id, { resolve, reject, timer })
      try {
        child.stdin.write(payload)
      } catch (error) {
        clearTimeout(timer)
        this.pending.delete(id)
        this.log(`Grok ACP ${method} write failed: ${error?.message ?? error}`)
        void this._retire(child, error)
        reject(error)
      }
    })
  }

  async call(method, params, timeout) { await this.ready(); return this.raw(method, params, timeout) }

  notify(method, params) {
    const child = this.child
    if (!this._stdinWritable(child)) return false
    let payload
    try {
      payload = `${JSON.stringify({ jsonrpc: '2.0', method, params })}\n`
    } catch (error) {
      this.log(`Grok ACP notify serialization failed: ${error?.message ?? error}`)
      return false
    }
    try {
      child.stdin.write(payload)
      return true
    } catch (error) {
      this.log(`Grok ACP notify write failed: ${error?.message ?? error}`)
      void this._retire(child, error)
      return false
    }
  }

  stop() {
    this.stopped = true
    return this.stopping ??= (async () => {
      const child = this.child
      if (child) void this._retire(child, new Error('Grok runtime stopped'))
      while (this.retiring.size > 0) {
        await Promise.all([...this.retiring.values()])
      }
    })()
  }
}
