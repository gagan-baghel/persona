import assert from 'node:assert/strict'
import fs, { mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { isTransientMediaErrorCode, localMediaPath, readMediaImage, readMediaImageResult } from '../lib/media.js'

test('POSIX media paths allow ordinary colons without accepting non-file URI schemes', () => {
  assert.equal(localMediaPath('/captures/09:30.png', false), '/captures/09:30.png')
  assert.equal(localMediaPath('file:///captures/09%3a30.png', false), '/captures/09:30.png')
  assert.equal(localMediaPath('captures/09:30.png', false), 'captures/09:30.png')
  for (const uri of ['https://example.test/image.png', 'data:image/png;base64,AA==', 'file:captures/image.png']) {
    assert.equal(localMediaPath(uri, false), '', uri)
  }
})

test('Windows media paths allow local volumes and reject UNC, devices, and drive-relative paths', () => {
  for (const uri of [String.raw`C:\captures\screen one.png`, 'C:/captures/screen one.png',
    'file:///C:/captures/screen%20one.png', 'file://localhost/C:/captures/screen%20one.png']) {
    assert.equal(localMediaPath(uri, true), String.raw`C:\captures\screen one.png`, uri)
  }
  assert.equal(localMediaPath('captures/screen.png', true), String.raw`captures\screen.png`)
  for (const uri of [String.raw`\\host\share\screen.png`, String.raw`\\?\C:\screen.png`, String.raw`\\.\PhysicalDrive0`,
    'file://host/share/screen.png', 'file:////host/share/screen.png', '/screen.png', 'C:screen.png',
    'C:/screen.png:stream', 'C:/captures/NUL.png', 'captures/COM1', String.raw`..\outside.png`,
    'file:///C:/captures%5cscreen.png']) {
    assert.equal(localMediaPath(uri, true), '', uri)
  }
})

test('readMediaImageResult distinguishes transient OS errors from permanent failures while keeping readMediaImage compatible', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'agy-media-res-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  const png = Buffer.from('89504e470d0a1a0a0000000d49484452', 'hex')
  const imgPath = join(dir, 'sample.png')
  writeFileSync(imgPath, png)
  const ref = { mime_type: 'image/png', uri: 'sample.png' }

  const ok = await readMediaImageResult(ref, dir)
  assert.equal(ok.kind, 'ok')
  assert.deepEqual(await readMediaImage(ref, dir), ok.image)

  const missing = await readMediaImageResult({ mime_type: 'image/png', uri: 'missing.png' }, dir)
  assert.deepEqual(missing, { kind: 'permanent' })
  assert.equal(await readMediaImage({ mime_type: 'image/png', uri: 'missing.png' }, dir), undefined)

  const badPath = join(dir, 'corrupt.png')
  writeFileSync(badPath, Buffer.from('not-a-png'))
  assert.deepEqual(await readMediaImageResult({ mime_type: 'image/png', uri: 'corrupt.png' }, dir), { kind: 'permanent' })

  const origOpen = fs.promises.open
  for (const code of ['EMFILE', 'ENFILE', 'EAGAIN', 'EBUSY', 'EINTR', 'ETIMEDOUT']) {
    fs.promises.open = async () => {
      throw Object.assign(new Error(`injected ${code}`), { code })
    }
    try {
      assert.deepEqual(await readMediaImageResult(ref, dir), { kind: 'transient', code })
      assert.equal(await readMediaImage(ref, dir), undefined)
    } finally {
      fs.promises.open = origOpen
    }
  }
})

test('isTransientMediaErrorCode treats EPERM and EACCES as transient only on Windows', () => {
  for (const code of ['EPERM', 'EACCES']) {
    assert.equal(isTransientMediaErrorCode(code, true), true, `${code} on Windows`)
    assert.equal(isTransientMediaErrorCode(code, false), false, `${code} on POSIX`)
  }
  for (const code of ['EMFILE', 'ENFILE', 'EAGAIN', 'EWOULDBLOCK', 'EBUSY', 'EINTR', 'ETIMEDOUT']) {
    assert.equal(isTransientMediaErrorCode(code, true), true, `${code} on Windows`)
    assert.equal(isTransientMediaErrorCode(code, false), true, `${code} on POSIX`)
  }
  for (const code of ['ENOENT', 'EISDIR', 'ENOTDIR']) {
    assert.equal(isTransientMediaErrorCode(code, true), false, `${code} on Windows`)
    assert.equal(isTransientMediaErrorCode(code, false), false, `${code} on POSIX`)
  }
})
