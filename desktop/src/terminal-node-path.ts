import { once } from "node:events";
import fs from "node:fs/promises";
import type { BigIntStats } from "node:fs";
import { Socket } from "node:net";
import { userInfo } from "node:os";
import { isAbsolute, join, parse, resolve, sep } from "node:path";

export class TerminalNodePathError extends Error {
  constructor(readonly reason: "unsupported_platform" | "socket_unavailable" | "unsafe_socket") {
    super(reason);
  }
}

async function inspectSocket(home: string, path: string, uid: bigint, signal: AbortSignal): Promise<BigIntStats[]> {
  const root = parse(home).root;
  const directories = [root];
  let directory = root;
  for (const component of home.slice(root.length).split(sep).filter(Boolean)) {
    directory = join(directory, component);
    directories.push(directory);
  }
  const service = join(home, ".persona");
  directories.push(service);

  const entries: BigIntStats[] = [];
  for (const dir of directories) {
    signal.throwIfAborted();
    const entry = await fs.lstat(dir, { bigint: true });
    const serviceDirectory = dir === home || dir === service;
    const trustedOwner = entry.uid === uid || (!serviceDirectory && entry.uid === 0n);
    // The sticky bit protects existing trusted entries in a system directory such as /private/tmp.
    const stickyAncestor = !serviceDirectory && entry.uid === 0n && (entry.mode & 0o1000n) !== 0n;
    if (!entry.isDirectory() || !trustedOwner || ((entry.mode & 0o022n) !== 0n && !stickyAncestor)) {
      throw new TerminalNodePathError("unsafe_socket");
    }
    entries.push(entry);
  }

  signal.throwIfAborted();
  const entry = await fs.lstat(path, { bigint: true });
  if (!entry.isSocket() || entry.uid !== uid || (entry.mode & 0o7777n) !== 0o600n) {
    throw new TerminalNodePathError("unsafe_socket");
  }
  entries.push(entry);
  return entries;
}

/** Resolves the installed service from the OS account, independently of the shell or renderer environment. */
export async function connectPersonaNode(
  signal: AbortSignal,
  options?: { readonly home?: string; readonly platform?: NodeJS.Platform; readonly uid?: number },
): Promise<Socket> {
  signal.throwIfAborted();
  const uid = options?.uid ?? process.geteuid?.();
  if ((options?.platform ?? process.platform) !== "darwin" || uid === undefined) {
    throw new TerminalNodePathError("unsupported_platform");
  }

  let socket: Socket | undefined;
  const abort = () => socket?.destroy();
  // Retain an error listener until path revalidation finishes. A peer can close during that await.
  const ignoreSocketError = () => {};
  try {
    const home = options?.home ?? userInfo().homedir;
    if (!isAbsolute(home) || resolve(home) !== home) throw new TerminalNodePathError("unsafe_socket");
    const path = join(home, ".persona", "node.sock");
    const owner = BigInt(uid);
    const before = await inspectSocket(home, path, owner, signal);
    signal.throwIfAborted();

    socket = new Socket();
    socket.on("error", ignoreSocketError);
    signal.addEventListener("abort", abort, { once: true });
    socket.connect(path);
    await once(socket, "connect", { signal });

    // The trusted directories exclude pathname replacement by other users. Detect service restarts
    // across connect as well, before writing any request to the selected socket.
    const after = await inspectSocket(home, path, owner, signal);
    if (after.some((entry, index) => entry.dev !== before[index]?.dev || entry.ino !== before[index]?.ino)) {
      throw new TerminalNodePathError("unsafe_socket");
    }
    signal.throwIfAborted();
    if (socket.destroyed) throw new TerminalNodePathError("socket_unavailable");
    socket.removeListener("error", ignoreSocketError);
    return socket;
  } catch (error) {
    socket?.destroy();
    signal.throwIfAborted();
    if (error instanceof TerminalNodePathError) throw error;
    throw new TerminalNodePathError("socket_unavailable");
  } finally {
    signal.removeEventListener("abort", abort);
  }
}
