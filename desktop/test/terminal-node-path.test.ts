import assert from "node:assert/strict";
import { once } from "node:events";
import type { PathLike, StatOptions } from "node:fs";
import fs from "node:fs/promises";
import { createServer, Socket } from "node:net";
import { join } from "node:path";
import test from "node:test";
import type { TestContext } from "node:test";
import { connectPersonaNode } from "../src/terminal-node-path.js";

const posix = { skip: process.platform === "win32", timeout: 5_000 };

async function fixture(t: TestContext) {
  // Use a short physical path, as macOS Unix sockets have a 104-byte address limit.
  const home = await fs.mkdtemp(join(await fs.realpath("/tmp"), "pdt-"));
  const directory = join(home, ".persona");
  const path = join(directory, "node.sock");
  const sockets = new Set<Socket>();
  const server = createServer(socket => {
    sockets.add(socket);
    socket.once("close", () => sockets.delete(socket));
    socket.resume();
  });
  t.after(async () => {
    for (const socket of sockets) socket.destroy();
    if (server.listening) {
      const closed = once(server, "close");
      server.close();
      await closed;
    }
    await fs.rm(home, { recursive: true, force: true });
  });
  await fs.mkdir(directory, { mode: 0o700 });

  return {
    home,
    directory,
    path,
    server,
    connect: (signal = new AbortController().signal) => connectPersonaNode(signal, { platform: "darwin", home }),
    async listen(mode = 0o600) {
      const ready = once(server, "listening");
      server.listen(path);
      await ready;
      await fs.chmod(path, mode);
    },
  };
}

test("terminal node path is macOS-only", async () => {
  await assert.rejects(connectPersonaNode(new AbortController().signal, { platform: "linux" }), {
    reason: "unsupported_platform",
  });
});

test("terminal node path accepts an owned private Unix socket", posix, async t => {
  const f = await fixture(t);
  await f.listen();
  await fs.chmod(f.directory, 0o755);
  const peer = once(f.server, "connection");
  const client = await f.connect();
  try {
    const [socket] = await peer;
    assert.ok(socket instanceof Socket);
    const received = once(socket, "data");
    client.write("test");
    assert.deepEqual(await received, [Buffer.from("test")]);
  } finally {
    client.destroy();
  }
});

test("terminal node path refuses missing paths and files with the wrong type", posix, async t => {
  const f = await fixture(t);
  await assert.rejects(f.connect(), { reason: "socket_unavailable" });
  await fs.writeFile(f.path, "", { mode: 0o600 });
  await assert.rejects(f.connect(), { reason: "unsafe_socket" });
});

test("terminal node path refuses bad socket modes and writable directories", posix, async t => {
  const f = await fixture(t);
  await f.listen(0o660);
  await assert.rejects(f.connect(), { reason: "unsafe_socket" });
  await fs.chmod(f.path, 0o600);
  await fs.chmod(f.directory, 0o770);
  await assert.rejects(f.connect(), { reason: "unsafe_socket" });
  await fs.chmod(f.directory, 0o700);
  await fs.chmod(f.home, 0o707);
  await assert.rejects(f.connect(), { reason: "unsafe_socket" });
});

test("terminal node path refuses symlinked socket files and directory components", posix, async t => {
  const f = await fixture(t);
  await f.listen();
  await fs.rename(f.path, join(f.directory, "other.sock"));
  await fs.symlink("other.sock", f.path);
  await assert.rejects(f.connect(), { reason: "unsafe_socket" });
  await fs.rename(f.directory, join(f.home, "service"));
  await fs.symlink("service", f.directory);
  await assert.rejects(f.connect(), { reason: "unsafe_socket" });
});

test("terminal node path refuses a socket belonging to another UID", posix, async t => {
  const f = await fixture(t);
  await f.listen();
  const lstat = fs.lstat;
  t.mock.method(fs, "lstat", async (path: PathLike, options?: StatOptions) => {
    const entry = await lstat(path, options);
    if (path === f.path && typeof entry.uid === "bigint") entry.uid += 1n;
    return entry;
  });
  await assert.rejects(f.connect(), { reason: "unsafe_socket" });
});

test("terminal node path discards a connection if the path changes during connect", posix, async t => {
  const f = await fixture(t);
  await f.listen();
  const peer = once(f.server, "connection");
  const lstat = fs.lstat;
  let socketChecks = 0;
  t.mock.method(fs, "lstat", async (path: PathLike, options?: StatOptions) => {
    const entry = await lstat(path, options);
    if (path === f.path && ++socketChecks === 2 && typeof entry.ino === "bigint") entry.ino += 1n;
    return entry;
  });
  await assert.rejects(f.connect(), { reason: "unsafe_socket" });
  const [socket] = await peer;
  assert.ok(socket instanceof Socket);
  if (!socket.destroyed) await once(socket, "close");
  assert.equal(socket.bytesRead, 0);
});

test("terminal node path closes a pending connection when cancelled", posix, async t => {
  const f = await fixture(t);
  await f.listen();
  const controller = new AbortController();
  const peer = once(f.server, "connection");
  const lstat = fs.lstat;
  let socketChecks = 0;
  t.mock.method(fs, "lstat", async (path: PathLike, options?: StatOptions) => {
    if (path === f.path && ++socketChecks === 2) controller.abort();
    return lstat(path, options);
  });
  await assert.rejects(f.connect(controller.signal), { name: "AbortError" });
  const [socket] = await peer;
  assert.ok(socket instanceof Socket);
  if (!socket.destroyed) await once(socket, "close");
  assert.equal(socket.bytesRead, 0);
});
