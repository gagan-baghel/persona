import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import { chmod, mkdir, mkdtemp, realpath, rename, rm, symlink, writeFile } from "node:fs/promises";
import { createServer as createHttpServer } from "node:http";
import { createServer as createSocketServer } from "node:net";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const executable = fileURLToPath(import.meta.url);
const dist = fileURLToPath(new URL("../dist/", import.meta.url));
const testDirectory = process.env.PERSONA_TERMINAL_ELECTRON_TEST_DIR;
const target = { machineId: "test-machine", sessionId: "test-session" };
const proofBytes = Buffer.alloc(32, 37);
const proof = proofBytes.toString("base64url");
const commitment = createHash("sha256").update(proofBytes).digest("base64url");
const differentCommitment = Buffer.alloc(32, 23).toString("base64url");
const frame = { epoch: "epoch", seq: 1, full: true, cols: 80, rows: 24, data: "aGk=" };

async function runParent() {
  if (process.platform !== "darwin") {
    console.log("Terminal local Electron test requires macOS.");
    return;
  }
  const { default: electron } = await import("electron");
  // Use the physical spelling and keep the Unix socket path below the macOS limit.
  const directory = await mkdtemp(join(await realpath("/tmp"), "persona-terminal-e2e-"));
  try {
    const child = spawn(electron, [`--user-data-dir=${join(directory, "profile")}`, executable], {
      env: { ...process.env, PERSONA_TERMINAL_ELECTRON_TEST_DIR: directory },
      stdio: "inherit",
    });
    const timer = setTimeout(() => child.kill("SIGKILL"), 40_000);
    try {
      const [code, signal] = await once(child, "exit");
      assert.equal(code, 0, `Electron test exited with ${signal ?? code}`);
    } finally {
      clearTimeout(timer);
    }
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
}

async function listenHttp() {
  const server = createHttpServer((request, response) => {
    response.writeHead(200, { "content-type": "text/html; charset=utf-8" });
    response.end(`<!doctype html><title>Terminal test</title>${request.url === "/hub/" ? '<iframe src="/hub/frame"></iframe>' : ""}`);
  });
  const listening = once(server, "listening");
  server.listen(0, "127.0.0.1");
  await listening;
  return { server, origin: `http://127.0.0.1:${server.address().port}` };
}

/** The fixture speaks the Step 1 node.sock protocol, without a Hub or a resident Node. */
async function listenNode(path) {
  const requests = [];
  const reservations = [];
  const peers = new Set();
  const fixture = { standby: false, deferPending: false };
  const server = createSocketServer(peer => {
    peers.add(peer);
    const closed = new Promise(resolve => peer.once("close", () => { peers.delete(peer); resolve(); }));
    // A test that retires a document can reset the peer before the fixture answers it.
    peer.on("error", () => {});
    const send = value => peer.write(`${JSON.stringify(value)}\n`);
    let input = "";
    let received = false;
    peer.setEncoding("utf8");
    peer.on("data", chunk => {
      assert.equal(received, false, "one request line per socket");
      input += chunk;
      if (!input.endsWith("\n")) return;
      const request = JSON.parse(input);
      received = true;
      requests.push(request);
      if (request.kind === "ping") {
        peer.end(`${JSON.stringify(fixture.standby ? { ok: true, standby: true } : { ok: true, machine_id: target.machineId })}\n`);
        return;
      }
      assert.deepEqual(request, { kind: "terminal.output.open", input: { nonce: request.input.nonce } });
      assert.match(request.input.nonce, /^[\w-]{43}$/);
      const reservation = { nonce: request.input.nonce, closed, send };
      reservations.push(reservation);
      if (!fixture.deferPending) send({ pending: true });
      server.emit("reservation", reservation);
    });
  });
  const listening = once(server, "listening");
  server.listen(path);
  await listening;
  await chmod(path, 0o600);
  return Object.assign(fixture, { server, requests, reservations, dispose() {
    for (const peer of peers) peer.destroy();
    server.close();
  } });
}

function call(frameOrContents, method, ...args) {
  return frameOrContents.executeJavaScript(`window.personaDesktop.terminalLocal.${method}(...${JSON.stringify(args)})`);
}

async function check(name, run) {
  await run();
  console.log(`PASS ${name}`);
}

async function runElectron(app, BrowserWindow, ipcMain) {
  const { installTerminalLocalIPC } = await import("../dist/terminal-local-ipc.js");
  const { connectPersonaNode } = await import("../dist/terminal-node-path.js");
  const { parseHubAddress } = await import("../dist/urls.js");
  app.on("window-all-closed", () => {});
  // The normal preload also asks for the optional HTML sandbox capability at startup.
  ipcMain.on("desktop:html-sandbox-status", event => { event.returnValue = undefined; });
  await app.whenReady();
  const home = join(testDirectory, "home");
  const runtime = join(home, ".persona");
  const socketPath = join(runtime, "node.sock");
  await mkdir(home, { mode: 0o700 });
  await mkdir(runtime, { mode: 0o700 });
  const subframePreload = join(testDirectory, "subframe-test.cjs");
  await writeFile(subframePreload, `
    const { contextBridge, ipcRenderer } = require("electron");
    if (!process.isMainFrame) {
      contextBridge.exposeInMainWorld("trySubframePrepare", target => ipcRenderer.invoke("desktop:terminal-local-prepare", target));
    }
  `);

  const hub = await listenHttp();
  const external = await listenHttp();
  const hubURL = `${hub.origin}/hub/`;
  const disposers = new Map();
  let node;

  function createWindow(nodeIntegrationInSubFrames = false) {
    const win = new BrowserWindow({ show: false, webPreferences: {
      preload: join(dist, "preload.cjs"),
      contextIsolation: true,
      sandbox: true,
      nodeIntegration: false,
      nodeIntegrationInSubFrames,
      partition: `terminal-test-${disposers.size}`,
    } });
    if (nodeIntegrationInSubFrames) win.webContents.session.registerPreloadScript({ type: "frame", filePath: subframePreload });
    const dispose = installTerminalLocalIPC(win, parseHubAddress(hubURL), signal => connectPersonaNode(signal, { home }));
    disposers.set(win, dispose);
    return win;
  }

  async function prepare(contents) {
    const response = await call(contents, "prepare", target);
    assert.equal(response.ok, true, JSON.stringify(response));
    assert.deepEqual(Object.keys(response).sort(), ["handle", "machineId", "nonce", "ok"]);
    const reservation = node.reservations.at(-1);
    assert.equal(response.machineId, target.machineId);
    assert.equal(response.nonce, reservation.nonce);
    return { handle: response.handle, ...reservation };
  }

  function admit(reservation, machineId = target.machineId) {
    reservation.send({ proof, machine_id: machineId, lease_ms: 15_000 });
  }

  try {
    // The test-only preload lets a live iframe exercise the main-process guard independently of the production preload.
    const win = createWindow(true);
    const contents = win.webContents;
    await win.loadURL(hubURL);

    await check("sandboxed preload exposes exactly the four fixed operations", async () => {
      const surface = await contents.executeJavaScript(`({
        methods: Object.keys(window.personaDesktop.terminalLocal).sort(),
        node: typeof window.require,
        electron: typeof window.ipcRenderer,
      })`);
      assert.deepEqual(surface, { methods: ["close", "confirm", "prepare", "read"], node: "undefined", electron: "undefined" });
    });

    await check("missing, non-private and symlinked Node sockets are refused", async () => {
      assert.deepEqual(await call(contents, "prepare", target), { ok: false, reason: "unavailable" });
      node = await listenNode(socketPath);
      await chmod(socketPath, 0o660);
      assert.deepEqual(await call(contents, "prepare", target), { ok: false, reason: "denied" });
      await chmod(socketPath, 0o600);
      const realSocket = join(runtime, "real.sock");
      await rename(socketPath, realSocket);
      await symlink(realSocket, socketPath);
      assert.deepEqual(await call(contents, "prepare", target), { ok: false, reason: "denied" });
      await rm(socketPath);
      await rename(realSocket, socketPath);
      assert.equal(node.requests.length, 0);
    });

    await check("same-origin subframe and pages outside the Hub origin or prefix are refused", async () => {
      const [child] = contents.mainFrame.frames;
      assert.equal(child.url, `${hubURL}frame`);
      assert.equal(await child.executeJavaScript("typeof window.personaDesktop.terminalLocal"), "undefined");
      assert.deepEqual(await child.executeJavaScript(`window.trySubframePrepare(${JSON.stringify(target)})`), { ok: false, reason: "denied" });
      for (const url of [`${hub.origin}/hub-other/`, `${hubURL}%2foutside`, `${external.origin}/hub/`]) {
        await win.loadURL(url);
        assert.deepEqual(await call(contents, "prepare", target), { ok: false, reason: "denied" });
      }
      assert.equal(node.requests.length, 0);
      await win.loadURL(hubURL);
    });

    await check("standby Node does not get an output reservation", async () => {
      node.standby = true;
      assert.deepEqual(await call(contents, "prepare", target), { ok: false, reason: "unavailable" });
      assert.deepEqual(node.requests, [{ kind: "ping" }]);
      node.standby = false;
    });

    await check("a different target machine is rejected after ping without opening local output", async () => {
      const requestCount = node.requests.length;
      assert.deepEqual(await call(contents, "prepare", { ...target, machineId: "different-machine" }), { ok: false, reason: "not_local" });
      assert.deepEqual(node.requests.slice(requestCount), [{ kind: "ping" }]);
      assert.equal(node.reservations.length, 0);
    });

    await check("machine and commitment mismatches close the actual Node socket", async () => {
      const wrongMachine = await prepare(contents);
      admit(wrongMachine, "different-machine");
      assert.deepEqual(await call(contents, "confirm", wrongMachine.handle, commitment), { ok: false, reason: "mismatch" });
      await wrongMachine.closed;
      const wrongCommitment = await prepare(contents);
      admit(wrongCommitment);
      assert.deepEqual(await call(contents, "confirm", wrongCommitment.handle, differentCommitment), { ok: false, reason: "mismatch" });
      await wrongCommitment.closed;
    });

    await check("a different Hub window cannot confirm, read or close the owner’s handle", async () => {
      const reservation = await prepare(contents);
      const other = createWindow();
      await other.loadURL(hubURL);
      assert.deepEqual(await call(other.webContents, "confirm", reservation.handle, commitment), { ok: false, reason: "invalid_handle" });
      assert.deepEqual(await call(other.webContents, "read", reservation.handle), { frames: [], closed: true, reason: "invalid_handle" });
      await call(other.webContents, "close", reservation.handle);
      other.destroy();
      admit(reservation);
      assert.deepEqual(await call(contents, "confirm", reservation.handle, commitment), { ok: true });
      await call(contents, "close", reservation.handle);
      await reservation.closed;
    });

    await check("the first read gets only the public frame, the duplicate is refused, and close is idempotent", async () => {
      const reservation = await prepare(contents);
      admit(reservation);
      assert.deepEqual(await call(contents, "confirm", reservation.handle, commitment), { ok: true });
      const duplicate = await contents.executeJavaScript(`(() => {
        const { read } = window.personaDesktop.terminalLocal;
        const handle = ${JSON.stringify(reservation.handle)};
        window.firstRead = read(handle);
        return read(handle);
      })()`);
      assert.deepEqual(duplicate, { frames: [], reason: "read_in_flight" });
      reservation.send({ session_id: target.sessionId, ...frame });
      assert.deepEqual(await contents.executeJavaScript("window.firstRead"), { frames: [frame] });
      assert.equal(await call(contents, "close", reservation.handle), undefined);
      await reservation.closed;
      assert.equal(await call(contents, "close", reservation.handle), undefined);
    });

    await check("a frame for another session ends output without delivering bytes", async () => {
      const reservation = await prepare(contents);
      admit(reservation);
      assert.deepEqual(await call(contents, "confirm", reservation.handle, commitment), { ok: true });
      reservation.send({ session_id: "different-session", ...frame });
      const reply = await call(contents, "read", reservation.handle);
      assert.deepEqual(reply.frames, []);
      assert.equal(reply.closed, true);
      await reservation.closed;
    });

    await check("same-origin reload retires the old document's pending prepare and read", async () => {
      const old = await prepare(contents);
      admit(old);
      assert.deepEqual(await call(contents, "confirm", old.handle, commitment), { ok: true });
      await contents.executeJavaScript(`void window.personaDesktop.terminalLocal.read(${JSON.stringify(old.handle)})`);
      node.deferPending = true;
      const reservationEvent = once(node.server, "reservation");
      await contents.executeJavaScript(`void window.personaDesktop.terminalLocal.prepare(${JSON.stringify(target)})`);
      const [pending] = await reservationEvent;
      const loaded = once(contents, "did-finish-load");
      contents.reload();
      await Promise.all([old.closed, pending.closed, loaded]);
      assert.deepEqual(await call(contents, "read", old.handle), { frames: [], closed: true, reason: "invalid_handle" });
      node.deferPending = false;
    });

    await check("renderer crash and window close each release local reservations", async () => {
      const crashed = await prepare(contents);
      const gone = once(contents, "render-process-gone");
      contents.forcefullyCrashRenderer();
      await Promise.all([crashed.closed, gone]);
      const closedWindow = createWindow();
      await closedWindow.loadURL(hubURL);
      const closing = await prepare(closedWindow.webContents);
      const closed = once(closedWindow, "closed");
      closedWindow.close();
      await Promise.all([closing.closed, closed]);
    });
  } finally {
    for (const [win, dispose] of disposers) {
      dispose();
      if (!win.isDestroyed()) win.destroy();
    }
    node?.dispose();
    hub.server.close();
    external.server.close();
  }
}

if (testDirectory) {
  const { app, BrowserWindow, ipcMain } = await import("electron");
  // Electron reaches app.whenReady() only after the entrypoint module finishes evaluating.
  runElectron(app, BrowserWindow, ipcMain).then(() => app.exit(0), error => {
    console.error(error);
    app.exit(1);
  });
} else {
  await runParent();
}
