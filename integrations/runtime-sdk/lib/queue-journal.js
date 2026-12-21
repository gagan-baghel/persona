// Opt in only when the driver owns a waiting input.
// The driver supplies private, atomic storage and the meaning of a dispatch and an echo.
// Writes are synchronous so no edit can interleave with the final check before native I/O.
const MAX_BYTES = 64 * 1024 * 1024 // An edit returns the whole queue in a single RPC frame.
const MAX_RECEIPTS = 512

export function createQueueJournal({ owner, read, write, validMarker, validEcho }) {
  const sessions = new Map()
  const unavailable = new Set()

  function validInput(input) {
    return typeof input?.text === 'string' && Array.isArray(input.images) &&
      input.images.every(image => typeof image?.data === 'string' && typeof image.mime === 'string') &&
      (input.clientMsgId === undefined || typeof input.clientMsgId === 'string') &&
      (input.onceId === undefined || typeof input.onceId === 'string') &&
      (input.resumeKey === undefined || typeof input.resumeKey === 'string') &&
      (input.dispatch === undefined || validMarker(input.dispatch))
  }

  function receiptKey(input) {
    if (!input.clientMsgId && !input.onceId) return
    return {
      ...(input.clientMsgId ? { clientMsgId: input.clientMsgId } : {}),
      ...(input.onceId ? { onceId: input.onceId } : {}),
    }
  }

  // Accept both the original v1 client receipts and snapshots written with mixed IDs.
  function validReceipt(r) {
    return (r?.clientMsgId === undefined || typeof r.clientMsgId === 'string') &&
      (r?.onceId === undefined || typeof r.onceId === 'string') &&
      (typeof r?.clientMsgId === 'string' || typeof r?.onceId === 'string') &&
      (r.echo === undefined || validEcho(r.echo))
  }

  function restore(id) {
    if (sessions.has(id)) return sessions.get(id).inputs
    try {
      const data = read(id, MAX_BYTES)
      if (data === undefined) return []
      const { receipts, onceReceipts = [] } = data
      if (data.version !== 1 || data.owner !== owner || data.id !== id ||
          !Array.isArray(data.inputs) || !data.inputs.every(validInput) ||
          !Array.isArray(receipts) || !Array.isArray(onceReceipts) ||
          receipts.length + onceReceipts.length > MAX_RECEIPTS ||
          !receipts.every(validReceipt)) throw new Error('Invalid queue')
      // Preserve insertion order across restarts so both kinds share one FIFO limit.
      const history = receipts.slice()
      let last = -1
      for (const { position, ...receipt } of onceReceipts) {
        if (!Number.isInteger(position) || position <= last || position > history.length ||
            receipt.clientMsgId !== undefined || !validReceipt(receipt)) throw new Error('Invalid queue')
        history.splice(position, 0, receipt)
        last = position
      }
      unavailable.delete(id)
      sessions.set(id, { inputs: data.inputs, receipts: history })
      return data.inputs
    } catch (error) {
      if (error?.code !== 'ENOENT') unavailable.add(id)
      return []
    }
  }

  function save(id, inputs, receipts = sessions.get(id)?.receipts ?? []) {
    if (unavailable.has(id) || !inputs.every(validInput)) throw new Error('Invalid queue')
    const state = { inputs, receipts: receipts.slice(-MAX_RECEIPTS) }
    // Never serialize the whole RPC, environment or authorization.
    const safe = inputs.map(({ text, images, clientMsgId, onceId, resumeKey, dispatch }) => ({
      text, images: images.map(({ mime, data }) => ({ mime, data })), clientMsgId, onceId, resumeKey, dispatch,
    }))
    // Older v1 readers reject the entire queue if any receipt lacks a string clientMsgId.
    const disk = { version: 1, owner, id, inputs: safe, receipts: [] }
    for (const [position, receipt] of state.receipts.entries()) {
      if (receipt.clientMsgId !== undefined) disk.receipts.push(receipt)
      else (disk.onceReceipts ??= []).push({ ...receipt, position })
    }
    const json = JSON.stringify(disk)
    const reserve = inputs.reduce((n, input) => n + (input.dispatch ? 0 : 128), 0)
    if (Buffer.byteLength(json) + reserve > MAX_BYTES) throw new Error('Queue too large')
    write(id, json)
    sessions.set(id, state)
  }

  function replace(id, before, after) {
    // Keep the payload for inputs that left the visible queue during setup or dispatch.
    const visible = new Set(before), kept = new Set(after)
    const held = restore(id).filter(input => !visible.has(input))
    const receipts = sessions.get(id)?.receipts.slice() ?? []
    for (const input of before) {
      const key = receiptKey(input)
      if (key && !kept.has(input)) receipts.push(key)
    }
    save(id, [...held, ...after], receipts)
  }

  function dispatch(id, input, marker) {
    if (input.dispatch) return
    const state = sessions.get(id)
    if (!state?.inputs.includes(input)) throw new Error('The input was withdrawn')
    input.dispatch = marker
    try {
      save(id, state.inputs)
    } catch (error) {
      delete input.dispatch
      throw error
    }
  }

  function confirm(id, matches) {
    const state = sessions.get(id)
    if (!state || !matches.size) return
    const receipts = state.receipts.slice()
    const pending = state.inputs.filter(input => {
      const echo = matches.get(input)
      if (!input.dispatch || !echo || !validEcho(echo)) return true
      const key = receiptKey(input)
      if (key) receipts.push({ ...key, echo })
      return false
    })
    if (pending.length === state.inputs.length) return
    save(id, pending, receipts)
    return pending
  }

  function amend(id, updates) {
    const state = sessions.get(id)
    if (!state || !updates.size) return
    let changed = false
    const receipts = state.receipts.map(receipt => {
      const echo = receipt.clientMsgId ? updates.get(receipt.clientMsgId) : undefined
      if (!receipt.echo || !echo || receipt.echo.ordinal !== echo.ordinal || !validEcho(echo)) return receipt
      changed = true
      return { ...receipt, echo }
    })
    if (!changed) return
    save(id, state.inputs, receipts)
    return state.inputs
  }

  return {
    restore, replace, dispatch, confirm, amend,
    state: id => sessions.get(id),
    unavailable: id => unavailable.has(id),
    clear(id) {
      const inputs = restore(id)
      if (unavailable.has(id)) throw new Error('Invalid queue')
      if (inputs.length) replace(id, inputs, [])
    },
    lookup(id, clientMsgId, onceId) {
      if (!clientMsgId && !onceId) return
      const state = sessions.get(id)
      const match = item => (clientMsgId && item.clientMsgId === clientMsgId) || (onceId && item.onceId === onceId)
      const receipt = state?.receipts.find(match)
      if (receipt) return receipt.echo ? 'confirmed' : 'withdrawn'
      const input = state?.inputs.find(match)
      if (input) return input.dispatch ? 'uncertain' : 'waiting'
    },
  }
}
