import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { EventEmitter } from 'node:events'
import { envValue, stateDir, prepareStateDir, isAssistantDir } from '../lib/identity.js'
import { CONTEXT_NAMES, LEGACY_LISTEN_PATH, defaultListenPathMatches, runtimeStorePath, wirePackageName, SNAPSHOT_RE, findContextBlocks, hasContextKind, stripSnapshotBlocks, stripViewErrors } from '../lib/compat.js'
import { PACKAGES, packageHash, readShipped, verifyPackage, selfPackage } from '../lib/package.js'
import { upgrade } from '../lib/listen.js'
import { alwaysAllowed, lastHost } from '../../pi/lib/map.js'
import { LEGACY_RELOAD, piConfigPath, piHostKind, sharedPiGlobals } from '../../pi/lib/compat.js'
import { mcpServers, daemonBinary } from '../../antigravity/lib/compat.js'
import { cleanUserText } from '../../antigravity/lib/map.js'

function temp(t) {
  const p = mkdtempSync(join(tmpdir(), 'persona-compat-'))
  t.after(() => rmSync(p, { recursive: true, force: true }))
  return p
}

test('compat environment and existing root do not create an empty store', (t) => {
  assert.equal(envValue('PERSONA_HOME', { JARVIS_HOME: 'old' }), 'old')
  assert.equal(envValue('PERSONA_HOME', { PERSONA_HOME: 'new', JARVIS_HOME: 'old' }), 'new')
  assert.equal(envValue('PERSONA_HOME', { PERSONA_HOME: '', JARVIS_HOME: 'old' }), '')
  const home = temp(t), legacy = join(home, '.jarvis')
  mkdirSync(legacy)
  assert.equal(stateDir(home, {}), legacy)
  assert.equal(prepareStateDir(home, {}), legacy)
  assert.equal(isAssistantDir(join(legacy, 'assistant'), home, {}), true)
  const store = join(legacy, 'runtime-packages', 'jarvis-pi-runtime')
  mkdirSync(store, { recursive: true })
  assert.equal(runtimeStorePath(legacy, 'persona-pi-runtime'), store)
  mkdirSync(join(home, '.persona'))
  assert.throws(() => stateDir(home, {}), /independent state directories/)
  assert.equal(stateDir(home, { PERSONA_HOME: legacy }), legacy)
})

test('assistant and health workspaces recognize manager IDs only under a state root', () => {
  const home = '/example'
  const env = { PERSONA_HOME: '~/profile' }
  for (const name of ['assistant', 'health', 'assistant-m-01aef', 'health-m-f0']) {
    for (const root of ['.persona', '.jarvis', 'profile']) {
      assert.equal(isAssistantDir(join(home, root, name), home, env), true)
    }
    assert.equal(isAssistantDir(join(home, 'project', name), home, env), false)
  }
  for (const name of ['assistant-bin', 'assistant-hooks', 'assistant-m-', 'health-m-AF', 'assistant-m-0g', 'health-m-a\n']) {
    assert.equal(isAssistantDir(join(home, '.persona', name), home, env), false)
  }
})

test('compat websocket selects only a protocol actually offered and still checks token', () => {
  for (const protocol of ['persona-runtime.v1', 'jarvis-runtime.v1']) {
    const req = { method: 'GET', headers: { authorization: 'Bearer secret', upgrade: 'websocket', 'sec-websocket-key': 'test', 'sec-websocket-version': '13', 'sec-websocket-protocol': protocol } }
    const socket = new EventEmitter()
    let output = ''
    socket.write = (s) => { output += s }
    socket.end = (s) => { output += s }
    socket.destroy = () => {}
    assert.ok(upgrade(req, socket, Buffer.alloc(0), { token: 'secret' }))
    assert.ok(output.includes(`Sec-WebSocket-Protocol: ${protocol}\r\n`))
    output = ''
    assert.equal(upgrade(req, socket, Buffer.alloc(0), { token: 'wrong' }), null)
    assert.ok(output.startsWith('HTTP/1.1 401'))
  }
  assert.equal(defaultListenPathMatches(LEGACY_LISTEN_PATH, '/persona/runtime', '/persona/runtime'), true)
  assert.equal(defaultListenPathMatches(LEGACY_LISTEN_PATH, '/custom', '/persona/runtime'), false)
})

test('compat package names use identical files and hashes and keep exact name verification', () => {
  const root = join(dirname(fileURLToPath(import.meta.url)), '../..')
  for (const canonical of ['persona-dsh-runtime', 'persona-pi-runtime', 'persona-paseo-runtime']) {
    const legacy = wirePackageName(canonical)
    assert.equal(legacy, canonical.replace('persona-', 'jarvis-'))
    assert.deepEqual(PACKAGES[legacy], PACKAGES[canonical])
    assert.equal(packageHash(readShipped(root, PACKAGES[legacy])), packageHash(readShipped(root, PACKAGES[canonical])))
  }
  assert.equal(selfPackage(new URL('../../pi/index.js', import.meta.url).href, 'persona-pi-runtime').name, 'jarvis-pi-runtime')
  assert.equal(wirePackageName('persona-antigravity-runtime'), 'persona-antigravity-runtime')
  assert.equal(selfPackage(new URL('../../antigravity/companion.mjs', import.meta.url).href, 'persona-antigravity-runtime').name, 'persona-antigravity-runtime')
  const files = [{path:'pi/index.js', data:Buffer.from('safe')}]
  const pkg = {name:'jarvis-pi-runtime', hash:packageHash(files), files:files.map((f)=>({path:f.path,data:f.data.toString('base64')}))}
  assert.ok(verifyPackage(pkg, 'jarvis-pi-runtime'))
  assert.throws(() => verifyPackage(pkg, 'persona-dsh-runtime'), /not persona-dsh-runtime/)
  assert.throws(() => verifyPackage({...pkg, hash:'bad'}, 'jarvis-pi-runtime'), /hash/)
})

test('compat pi markers, config and explicitly empty host selector', (t) => {
  assert.equal(alwaysAllowed([{type:'custom',customType:'jarvis-allow',data:{tool:'bash'}}], 'bash'), true)
  assert.equal(lastHost([{type:'custom',customType:'persona-host',data:{host:'terminal'}},{type:'custom',customType:'jarvis-host',data:{host:'pi-web'}}]), 'pi-web')
  assert.equal(piHostKind({JARVIS_PI_HOST:'web'}), 'web')
  assert.equal(piHostKind({PERSONA_PI_HOST:'',JARVIS_PI_HOST:'web'}), '')
  assert.equal(LEGACY_RELOAD, 'jarvis-reload')
  const dir = temp(t)
  writeFileSync(join(dir, 'jarvis.json'), '{}')
  assert.equal(piConfigPath(dir), join(dir, 'jarvis.json'))
  writeFileSync(join(dir, 'persona.json'), '{}')
  assert.equal(piConfigPath(dir), join(dir, 'persona.json'))
})

test('compat pi globals share takeover slots in either direction and preserve false', (t) => {
  const keys = ['__personaPi','__jarvisPi','__personaPiHost','__jarvisPiHost','__personaPiAskUser','__jarvisPiAskUser']
  const saved = keys.map((k)=>[k,Object.getOwnPropertyDescriptor(globalThis,k)])
  t.after(()=>{ for (const [k,desc] of saved) { delete globalThis[k]; if(desc) Object.defineProperty(globalThis,k,desc) } })
  for(const key of keys) delete globalThis[key]
  globalThis.__jarvisPi = { hash:'old' }
  globalThis.__jarvisPiAskUser = false
  sharedPiGlobals()
  assert.equal(globalThis.__personaPi, globalThis.__jarvisPi)
  assert.equal(globalThis.__personaPiAskUser, false)
  globalThis.__personaPi = {hash:'new'}
  assert.equal(globalThis.__jarvisPi.hash,'new')
  globalThis.__jarvisPi = {hash:'rollback'}
  assert.equal(globalThis.__personaPi.hash,'rollback')
  globalThis.__jarvisPiAskUser = true
  assert.equal(globalThis.__personaPiAskUser,true)
})

test('compat context only strips bare live snapshots and MCP aliases keep session scope', (t) => {
  for (const scheme of ['persona', 'jarvis']) {
    const snapshot = `<${scheme}-context>private snapshot</${scheme}-context>`
    assert.equal((snapshot+' hello').replace(SNAPSHOT_RE,''), 'hello')
    assert.equal(cleanUserText(snapshot+' hello'), 'hello')
    const quoted = `<${scheme}-context source="user">keep</${scheme}-context>`
    assert.equal(quoted.replace(SNAPSHOT_RE,''), quoted)
    const quotedWithInner = `<${scheme}-context kind="quote" title="Persona">\n正文含 <${scheme}-context> 标签\n</${scheme}-context>\n\n修`
    assert.equal(stripSnapshotBlocks(snapshot + '\n\n' + quotedWithInner), quotedWithInner)
    // the view feedback after the snapshot is the model's too (#4335)
    assert.equal((snapshot+'<persona-view-errors>\nThe view v1 failed its check.\n</persona-view-errors>\nhello').replace(SNAPSHOT_RE,''), 'hello')
  }
  assert.equal(stripSnapshotBlocks('Explain\n<persona-view-errors>open\nKeep this user prose <persona-view-errors>second</persona-view-errors>'), 'Explain\n<persona-view-errors>open\nKeep this user prose ')
  assert.equal(stripSnapshotBlocks('Explain\n<persona-view-errors>open\nKeep this user prose <PERSONA-VIEW-ERRORS>second</persona-view-errors>'), 'Explain\n<persona-view-errors>open\nKeep this user prose ')
  assert.equal(('Explain\n<persona-view-errors>open\nKeep this user prose <PERSONA-VIEW-ERRORS>second</persona-view-errors>').replace(SNAPSHOT_RE, ''), 'Explain\n<persona-view-errors>open\nKeep this user prose <PERSONA-VIEW-ERRORS>second</persona-view-errors>')
  assert.equal(stripViewErrors('Explain\n<persona-view-errors>open\nKeep <PERSONA-VIEW-ERRORS bad</persona-view-errors>'), 'Explain\n<persona-view-errors>open\nKeep <PERSONA-VIEW-ERRORS bad</persona-view-errors>')
  assert.equal(stripSnapshotBlocks('<persona-view-errors>bad</persona-view-errors   >\nhello'), 'hello')
  // Quote-aware view-errors scanning (P1-3): quoted ">" and "/>" inside attributes never misclassify tags.
  assert.equal(stripViewErrors("A<PERSONA-VIEW-ERRORS title='a>b'/>KEEP</persona-view-errors>B"), "A<PERSONA-VIEW-ERRORS title='a>b'/>KEEP</persona-view-errors>B")
  assert.equal(stripViewErrors("A<persona-view-errors note='a/>b'>INTERNAL</persona-view-errors>B"), 'AB')
  assert.equal(stripViewErrors("A<persona-view-errors data-msg=can't>it's broken</persona-view-errors>B"), 'AB')
  assert.equal(stripSnapshotBlocks("A<PERSONA-VIEW-ERRORS title='a>b'/>KEEP</persona-view-errors>B"), "A<PERSONA-VIEW-ERRORS title='a>b'/>KEEP</persona-view-errors>B")
  assert.equal(stripSnapshotBlocks("A<persona-view-errors note='a/>b'>INTERNAL</persona-view-errors>B"), 'AB')
  for (const n of [400, 800, 1600, 3200]) {
    const nested = 'Explain\n' + '<persona-view-errors>'.repeat(n) + 'a' + '</persona-view-errors>'.repeat(n)
    const t0 = performance.now()
    assert.equal(stripViewErrors(nested), 'Explain\n')
    assert.ok(performance.now() - t0 < 200, `stripViewErrors nested n=${n} must stay linear`)
    const unclosedQuoted = "<persona-view-errors a='".repeat(n) + "'"
    const t1 = performance.now()
    assert.equal(stripViewErrors(unclosedQuoted), unclosedQuoted)
    assert.ok(performance.now() - t1 < 200, `stripViewErrors unclosed quoted n=${n} must stay linear`)
    const quotedNested = 'Explain\n' + "<persona-view-errors a='b>c'>".repeat(n) + 'a' + '</persona-view-errors>'.repeat(n)
    const t2 = performance.now()
    assert.equal(stripViewErrors(quotedNested), 'Explain\n')
    assert.ok(performance.now() - t2 < 200, `stripViewErrors quoted nested n=${n} must stay linear`)
  }
  const strictBlocks = findContextBlocks("Explain\n<persona-context kind='compaction-recovery'>open\nKeep <persona-context kind=\"quote\">q</persona-context>", true)
  assert.equal(strictBlocks.length, 1)
  assert.equal(strictBlocks[0].attrs, ' kind="quote"')
  // Quote-aware context tag scanning, ASCII-only kind folding, and strict nested mismatch tainting (P1-2).
  const quotedGt = `Explain\n<persona-context kind="quote" title='x kind="compaction-recovery" > y'>keep</persona-context>`
  const quotedGtBlocks = findContextBlocks(quotedGt, true)
  assert.equal(quotedGtBlocks.length, 1)
  assert.equal(quotedGtBlocks[0].attrs, ` kind="quote" title='x kind="compaction-recovery" > y'`)
  assert.equal(hasContextKind(quotedGtBlocks[0].attrs, ['compaction-recovery'], true), false)
  assert.equal(hasContextKind(` \u212Aind="compaction-recovery"`, ['compaction-recovery'], true), false)
  assert.equal(hasContextKind(` kind="compaction-recovery"`, ['compaction-recovery'], true), true)
  const [canonicalCtx, legacyCtx] = CONTEXT_NAMES
  assert.deepEqual(findContextBlocks(`<${canonicalCtx} kind="compaction-recovery"><${canonicalCtx}>inner</${legacyCtx}></${canonicalCtx}>`, true), [])
  assert.deepEqual(findContextBlocks(`<${canonicalCtx} kind="compaction-recovery"><${legacyCtx}>inner</${canonicalCtx}></${canonicalCtx}>`, true), [])
  assert.deepEqual(findContextBlocks(`<${canonicalCtx} kind="compaction-recovery"><${canonicalCtx} kind="compaction-recovery">ok</${canonicalCtx}><${canonicalCtx}>bad</${legacyCtx}></${canonicalCtx}>`, true), [])
  for (const n of [400, 800, 1600]) {
    const unclosedCtx = "<persona-context a='".repeat(n) + "'"
    const tc = performance.now()
    assert.deepEqual(findContextBlocks(unclosedCtx, true), [])
    assert.ok(performance.now() - tc < 200, `findContextBlocks unclosed quoted n=${n} must stay linear`)
  }
  const servers = mcpServers('/bin/personad','session',true)
  assert.deepEqual(servers.map((s)=>s.name),['persona']) // agy: one server, its tool budget counts each (#7333)
  for(const server of servers) assert.deepEqual(server.env,[{name:'PERSONA_SESSION_ID',value:'session'},{name:'JARVIS_SESSION_ID',value:'session'},{name:'PERSONA_ASSISTANT',value:'1'},{name:'JARVIS_ASSISTANT',value:'1'}])
  const home = temp(t)
  const bin = join(home,'.jarvis','bin','jarvisd')
  mkdirSync(dirname(bin),{recursive:true}); writeFileSync(bin,'binary')
  assert.equal(daemonBinary(home,{platform:'linux'}),bin)
  const stateHome = join(home, 'fixture-state')
  assert.equal(daemonBinary(home, { personadBin: join(home, 'no-personad'), jarvisdBin: join(home, 'no-personad'), stateHome, platform: 'linux' }), join(stateHome, 'bin', 'personad'))
  // Windows: personad.exe, which the bare name never found, so the assistant had no Persona tools.
  const winHome = temp(t)
  const exe = join(winHome,'.persona','bin','personad.exe')
  mkdirSync(dirname(exe),{recursive:true}); writeFileSync(exe,'binary')
  assert.equal(daemonBinary(winHome,{platform:'win32'}),exe)
  assert.equal(daemonBinary(winHome,{stateHome,platform:'win32'}),join(stateHome,'bin','personad.exe'))
})
