import { createHash, randomBytes } from 'node:crypto'
import {
  accessSync,
  closeSync,
  constants,
  existsSync,
  fstatSync,
  lstatSync,
  mkdirSync,
  openSync,
  readFileSync,
  readSync,
  renameSync,
  rmSync,
  statSync,
  writeFileSync,
} from 'node:fs'
import { delimiter, dirname, join, resolve } from 'node:path'

const GUARD_PLUGIN = 'persona-media-guard'
const PASS = { decision: 'ask' }
const PNG = '\x89PNG\r\n\x1a\n'
const MAX_READ_BYTES = 64 << 20
const MEDIA_BUDGET_DEFAULTS = { maxImages: 8, maxBytes: 6 << 20 }
const CONV_ID_RE = /^[a-z0-9_-]{8,80}$/i
const BRAIN_UUID_RE = /[/\\]brain[/\\]([\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12})[/\\]/i
const LOCK_STALE_MS = 5_000
const LOCK_WAIT_MS = 150
const SLEEP_BUF = new Int32Array(new SharedArrayBuffer(4))

export function stableNodePath(node, path = process.env.PATH || '', executable = (candidate) => {
  try { accessSync(candidate, constants.X_OK); return statSync(candidate).isFile() } catch { return false }
}) {
  if (!node.includes('/Cellar/')) return node
  // Keep the symlink path: resolving it would pin the hook to a Homebrew version again.
  const candidates = ['/opt/homebrew/bin/node', '/usr/local/bin/node',
    ...path.split(delimiter).filter(Boolean).map((dir) => resolve(dir, 'node'))]
  const stable = candidates.find((candidate) => !candidate.includes('/Cellar/') && executable(candidate))
  if (!stable) throw new Error('no stable Node.js binary found outside Homebrew Cellar')
  return stable
}

const bad = (mime, scan) => ({ ok: false, mime, reason: 'truncated', ...(scan ? { scan } : {}) })
const hasCopy = (p, n) => { try { const s = lstatSync(p); return s.isFile() && s.size === n } catch { return false } }
const at = (b, i, s) => b.subarray(i, i + s.length).toString('latin1') === s
const isImage = (b) => (b[0] === 255 && b[1] === 216 && b[2] === 255) || at(b, 0, PNG) || at(b, 0, 'GIF87a') || at(b, 0, 'GIF89a') || (at(b, 0, 'RIFF') && at(b, 8, 'WEBP'))
const QT_ATOMS = ['moov', 'mdat', 'wide', 'free', 'skip', 'pnot']
const isInlineMedia = (b, path) =>
  (b.length >= 8 && at(b, 4, 'ftyp')) ||
  (b.length >= 8 && /\.(?:mov|qt)$/i.test(path) && QT_ATOMS.some((t) => at(b, 4, t))) ||
  (b.length >= 4 && b[0] === 0x1a && b[1] === 0x45 && b[2] === 0xdf && b[3] === 0xa3) ||
  (b.length >= 12 && at(b, 0, 'RIFF') && (at(b, 8, 'AVI ') || at(b, 8, 'WAVE'))) ||
  (b.length >= 4 && at(b, 0, 'FLV\x01')) ||
  (b.length >= 8 && b[0] === 0x30 && b[1] === 0x26 && b[2] === 0xb2 && b[3] === 0x75 && b[4] === 0x8e && b[5] === 0x66 && b[6] === 0xcf && b[7] === 0x11) ||
  (b.length >= 4 && at(b, 0, 'OggS')) ||
  (b.length >= 4 && at(b, 0, 'fLaC')) ||
  (b.length >= 12 && at(b, 0, 'FORM') && (at(b, 8, 'AIFF') || at(b, 8, 'AIFC'))) ||
  (b.length >= 4 && ((at(b, 0, 'ID3') && b[3] >= 2 && b[3] <= 4) || (b[0] === 0xff && (b[1] & 0xe0) === 0xe0 && /\.(?:mp3|aac)$/i.test(path)))) ||
  (b.length >= 4 && b[0] === 0 && b[1] === 0 && b[2] === 1 && (b[3] === 0xba || b[3] === 0xb3)) ||
  (b.length >= 5 && at(b, 0, '%PDF-')) ||
  (b.length >= 4 && (at(b, 0, 'II*\x00') || at(b, 0, 'MM\x00*'))) ||
  (b.length >= 10 && at(b, 0, 'BM') && b[6] === 0 && b[7] === 0 && b[8] === 0 && b[9] === 0 && /\.bmp$/i.test(path))

function readRange(fd, buf, off, end, read) {
  while (off < end) {
    const n = read(fd, buf, off, end - off, off)
    if (n <= 0) break
    off += n
  }
  return off
}

function inspectImage(buf) {
  if (buf[0] === 255 && buf[1] === 216 && buf[2] === 255) {
    for (let i = 2; i + 4 <= buf.length;) {
      const m = buf[i + 1]
      if (buf[i] !== 255) return { ok: false, mime: 'image/jpeg', reason: 'corrupt' }
      if (m === 255 || m === 1 || (m >= 208 && m <= 215)) { i += m === 255 ? 1 : 2; continue }
      if (m === 217) break
      const end = i + 2 + buf.readUInt16BE(i + 2)
      if (end > buf.length) return bad('image/jpeg')
      if (m === 218) return buf.indexOf(Buffer.from([255, 217]), end) < 0 ? bad('image/jpeg', end < buf.length) : { ok: true, mime: 'image/jpeg' }
      i = end
    }
    return buf.length >= 4 && buf.readUInt16BE(buf.length - 2) === 65497 ? { ok: true, mime: 'image/jpeg' } : bad('image/jpeg')
  }
  if (at(buf, 0, PNG)) {
    for (let i = 8; i + 12 <= buf.length;) {
      const type = buf.subarray(i + 4, i + 8).toString('latin1')
      i += 12 + buf.readUInt32BE(i)
      if (i <= buf.length && type === 'IEND') return { ok: true, mime: 'image/png' }
    }
    return bad('image/png')
  }
  if (at(buf, 0, 'GIF87a') || at(buf, 0, 'GIF89a')) {
    let end = buf.length
    while (end > 0 && buf[end - 1] === 0) end--
    return buf[end - 1] === 59 ? { ok: true, mime: 'image/gif' } : bad('image/gif')
  }
  return at(buf, 0, 'RIFF') && at(buf, 8, 'WEBP')
    ? (8 + buf.readUInt32LE(4) <= buf.length ? { ok: true, mime: 'image/webp' } : bad('image/webp'))
    : { ok: true }
}

function readMediaFile(path, read, maxBytes) {
  const fd = openSync(path, 'r')
  try {
    const st = fstatSync(fd)
    const { size } = st
    if (!st.isFile() || !size) return
    const headLen = Math.min(size, 12)
    const head = Buffer.alloc(headLen)
    const headOff = readRange(fd, head, 0, headLen, read)
    const h = head.subarray(0, headOff)
    const image = isImage(h)
    if (!image && !isInlineMedia(h, path)) return
    if (!image || size > Math.min(MAX_READ_BYTES, maxBytes)) return { image, size }
    if (headOff < headLen || size === headLen) return { image, size, buf: h }
    const buf = Buffer.alloc(size)
    head.copy(buf)
    return { image, size, buf: buf.subarray(0, readRange(fd, buf, headOff, size, read)) }
  } finally {
    closeSync(fd)
  }
}

function posInt(value, fallback) {
  const n = Number(value)
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : fallback
}

function conversationKey(payload, env) {
  const transcript = payload?.transcriptPath || payload?.transcript_path
  for (const id of [payload?.conversationId, payload?.conversation_id, payload?.cascadeId, payload?.sessionId,
    payload?.session_id, typeof transcript === 'string' && BRAIN_UUID_RE.exec(transcript)?.[1], env?.ANTIGRAVITY_CONVERSATION_ID]) {
    if (typeof id === 'string' && CONV_ID_RE.test(id.trim())) return id.trim().toLowerCase()
  }
}

function withBudgetLock(state, key, fn) {
  const file = join(state, `${key}.budget`)
  const lockPath = file + '.lock'
  const deadline = Date.now() + LOCK_WAIT_MS
  for (;;) {
    try {
      closeSync(openSync(lockPath, 'wx', 0o600))
      break
    } catch (err) {
      if (err?.code !== 'EEXIST' || Date.now() >= deadline) throw err
      const lock = statSync(lockPath, { throwIfNoEntry: false })
      if (!lock) continue
      if (Date.now() - lock.mtimeMs > LOCK_STALE_MS) { rmSync(lockPath, { force: true }); continue }
      Atomics.wait(SLEEP_BUF, 0, 0, 5)
    }
  }
  try {
    return fn(file)
  } finally {
    rmSync(lockPath, { force: true })
  }
}

function atomic(file, data) {
  const tmp = `${file}.${process.pid}.${randomBytes(4).toString('hex')}.tmp`
  try {
    writeFileSync(tmp, data, { mode: 0o600 })
    renameSync(tmp, file)
  } finally {
    rmSync(tmp, { force: true })
  }
}

function checkMediaBudget(path, { image, size }, state, key, { maxImages, maxBytes }) {
  const deny = (count, bytes) => ({
    decision: 'deny',
    reason: `${path} (${size} bytes) exceeds the ${image ? 'image' : 'inline media'} payload budget (${count}/${maxImages} ${image ? 'images' : 'files'}, ${bytes}/${maxBytes} bytes). Use a contact sheet or a subagent.`,
  })
  if (size > maxBytes) return deny(0, 0)
  if (!key || !state) return PASS
  try {
    mkdirSync(state, { recursive: true, mode: 0o700 })
    return withBudgetLock(state, key, file => {
      const used = statSync(file, { throwIfNoEntry: false }) ? readFileSync(file, 'utf8').trim() : '0 0'
      if (!/^\d+ \d+$/.test(used)) throw new Error()
      const [count, bytes] = used.split(' ').map(Number)
      if (count >= maxImages || bytes + size > maxBytes) return deny(count, bytes)
      atomic(file, `${count + 1} ${bytes + size}\n`)
      return PASS
    })
  } catch {
    return { decision: 'deny', reason: 'Media budget unavailable. Try again later.' }
  }
}

function clearMediaBudget(state, conversationId) {
  try {
    const key = conversationKey({ conversationId })
    if (state && key) withBudgetLock(state, key, file => rmSync(file, { force: true }))
  } catch {}
}

function decide(payload, state, read = readSync, opts) {
  try {
    const args = payload?.toolCall?.args || {}
    const path = ['Path', 'AbsolutePath', 'path', 'file_path'].map((k) => args[k]).find((v) => typeof v === 'string' && v)
    const env = opts?.env ?? process.env
    const limits = {
      maxImages: posInt(opts?.maxImages ?? env?.PERSONA_AGY_MEDIA_MAX_IMAGES, MEDIA_BUDGET_DEFAULTS.maxImages),
      maxBytes: posInt(opts?.maxBytes ?? env?.PERSONA_AGY_MEDIA_MAX_BYTES, MEDIA_BUDGET_DEFAULTS.maxBytes),
    }
    const media = path && readMediaFile(path, read, limits.maxBytes)
    if (!media) return PASS
    const { buf } = media
    const found = buf && inspectImage(buf)
    if (!found || found.ok) return checkMediaBudget(path, media, state, conversationKey(payload, env), limits)
    let reason = `${path} is a ${found.mime} picture that is ${found.reason === 'truncated' ? 'cut short (truncated)' : 'damaged'}. File kept unchanged. Tell the user and skip it.`
    if (found.scan && typeof state === 'string' && state) {
      try {
        const copy = join(state, `${createHash('sha256').update(buf).digest('hex').slice(0, 32)}.partial.jpg`)
        const want = buf.length + 2
        if (!hasCopy(copy, want)) {
          mkdirSync(state, { recursive: true, mode: 0o700 })
          atomic(copy, Buffer.concat([buf, Buffer.from([255, 217])]))
        }
        if (hasCopy(copy, want)) reason += ` Partial image readable as a separate copy: ${copy}`
      } catch {}
    }
    return { decision: 'deny', reason }
  } catch {
    return PASS
  }
}

function installMediaGuard({ agyDir, script, node = process.execPath, platform = process.platform, log = () => {} }) {
  try {
    node = stableNodePath(node)
    const dir = join(dirname(agyDir), 'config', 'plugins', GUARD_PLUGIN)
    const state = join(agyDir, GUARD_PLUGIN)
    const installed = join(dir, 'media-guard.mjs')
    const dependency = join(dir, 'lib', 'media-guard.js')
    const q = (s) => `'${String(s).replace(/'/g, "'\\''")}'`
    const w = (s) => `"${s}"`
    const run = `if [ -r ${q(installed)} ] && [ -r ${q(dependency)} ] && [ -x ${q(node)} ]; then exec ${q(node)} ${q(installed)} --state ${q(state)}; else cat >/dev/null 2>&1; printf '%s\\n' '{"decision":"ask"}'; fi`
    const ask = 'echo {"decision":"ask"}'
    const command = platform === 'win32'
      ? `if exist ${w(node)} (if exist ${w(installed)} (if exist ${w(dependency)} (${w(node)} ${w(installed)} --state ${w(state)}) else (${ask})) else (${ask})) else (${ask})`
      : `/bin/sh -c ${q(run)}`
    const hooks = { PreToolUse: [{ matcher: 'read_file|view_file', hooks: [{ type: 'command', command, timeout: 10 }] }] }
    mkdirSync(dir, { recursive: true, mode: 0o700 })
    mkdirSync(join(dir, 'lib'), { recursive: true, mode: 0o700 })
    const source = readFileSync(script)
    const library = readFileSync(join(dirname(script), 'lib', 'media-guard.js'))
    if (!existsSync(installed) || !readFileSync(installed).equals(source)) atomic(installed, source)
    if (!existsSync(dependency) || !readFileSync(dependency).equals(library)) atomic(dependency, library)
    for (const [name, value] of [['package.json', { type: 'module' }], ['plugin.json', { name: GUARD_PLUGIN }], ['hooks.json', { [GUARD_PLUGIN]: hooks }]]) {
      const file = join(dir, name)
      const text = JSON.stringify(value, null, 2) + '\n'
      if (!existsSync(file) || readFileSync(file, 'utf8') !== text) atomic(file, text)
    }
    return dir
  } catch (err) {
    log(`media guard: ${err.message}`)
    return ''
  }
}

export { clearMediaBudget, decide, GUARD_PLUGIN, inspectImage, installMediaGuard, MEDIA_BUDGET_DEFAULTS }
