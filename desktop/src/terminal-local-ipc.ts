import { randomBytes } from "node:crypto";
import type { BrowserWindow, IpcMainInvokeEvent, WebContentsDidStartNavigationEventParams, WebFrameMain } from "electron";
import type { DesktopTerminalLocal } from "../../spec/desktop-bridge.js";
import { connectPersonaNode } from "./terminal-node-path.js";
import { TERMINAL_LOCAL_VIEWERS, TerminalLocalConnection, terminalConfirmFailure, terminalLocalTarget } from "./terminal-local.js";
import type { TerminalLocalEnd, TerminalNodeConnect } from "./terminal-local.js";
import { inHub } from "./urls.js";
import type { HubAddress } from "./urls.js";

const PREPARE = "desktop:terminal-local-prepare";
const CONFIRM = "desktop:terminal-local-confirm";
const READ = "desktop:terminal-local-read";
const CLOSE = "desktop:terminal-local-close";

type Reply<Method extends keyof DesktopTerminalLocal> = Awaited<ReturnType<DesktopTerminalLocal[Method]>>;

function terminalHubPage(hub: HubAddress, url: string): boolean {
  return inHub(hub, url) && (hub.prefix === "" ||
    !/%(?:25)*(?:2e|2f|5c)/i.test(new URL(url).pathname));
}

/** Only the configured Hub window gets these handlers. A handle belongs to one committed document. */
export function installTerminalLocalIPC(
  window: BrowserWindow,
  hub: HubAddress,
  connect: TerminalNodeConnect = connectPersonaNode,
): () => void {
  const contents = window.webContents;
  const ipc = contents.ipc;
  const active = new Map<string, TerminalLocalConnection>();
  const closed = new Map<string, TerminalLocalEnd>();
  let committedFrame: WebFrameMain | undefined;
  let generation = 0;
  let navigating = false;
  let disposed = false;

  const retireHandles = () => {
    generation++;
    for (const connection of active.values()) connection.close();
    closed.clear();
  };
  const onStart = (details: Electron.Event<WebContentsDidStartNavigationEventParams>) => {
    if (!details.isMainFrame || details.isSameDocument) return;
    navigating = true;
    retireHandles();
  };
  const onCommit = () => {
    retireHandles();
    committedFrame = contents.mainFrame;
    navigating = false;
  };
  // On a canceled provisional load, the prior committed frame can start over with new handles.
  const onStop = () => { navigating = contents.isLoadingMainFrame(); };
  const onInPage = (_event: Electron.Event, url: string, mainFrame: boolean) => {
    if (mainFrame && !terminalHubPage(hub, url)) retireHandles();
  };
  const onCrash = () => {
    committedFrame = undefined;
    retireHandles();
  };

  function authorized(event: IpcMainInvokeEvent, frame: WebFrameMain | null, entered: number): boolean {
    return !disposed && !navigating && generation === entered && !window.isDestroyed() && !contents.isDestroyed() &&
      event.sender === contents && !!frame && frame === event.senderFrame &&
      frame === committedFrame && frame === contents.mainFrame &&
      !frame.detached && frame.parent === null && frame.origin === hub.url.origin &&
      terminalHubPage(hub, frame.url) && terminalHubPage(hub, contents.getURL());
  }

  function guard<T>(
    denied: T,
    operation: (current: () => boolean, ...args: unknown[]) => T | Promise<T>,
  ): (event: IpcMainInvokeEvent, ...args: unknown[]) => Promise<T> {
    return async (event, ...args) => {
      const frame = event.senderFrame;
      const entered = generation;
      const current = () => authorized(event, frame, entered);
      if (!current()) return denied;
      const reply = await operation(current, ...args);
      return current() ? reply : denied;
    };
  }

  ipc.handle(PREPARE, guard<Reply<"prepare">>({ ok: false, reason: "denied" }, async (current, value) => {
    const target = terminalLocalTarget(value);
    if (!target) return { ok: false, reason: "denied" };
    if (active.size >= TERMINAL_LOCAL_VIEWERS) return { ok: false, reason: "unavailable" };
    const handle = randomBytes(32).toString("base64url");
    const connection = new TerminalLocalConnection(target, connect, reason => {
      active.delete(handle);
      closed.set(handle, reason);
      if (closed.size > TERMINAL_LOCAL_VIEWERS) {
        const oldest = closed.keys().next().value;
        if (oldest !== undefined) closed.delete(oldest);
      }
    });
    active.set(handle, connection);
    const reply = await connection.prepare(handle);
    const stillCurrent = current();
    if (!stillCurrent) connection.close();
    if (!reply.ok || !stillCurrent) closed.delete(handle);
    return reply;
  }));
  ipc.handle(CONFIRM, guard<Reply<"confirm">>({ ok: false, reason: "denied" }, (_current, handle, commitment) => {
    if (typeof handle !== "string") return terminalConfirmFailure();
    return active.get(handle)?.confirm(commitment) ?? terminalConfirmFailure(closed.get(handle));
  }));
  ipc.handle(READ, guard<Reply<"read">>({ frames: [], closed: true, reason: "denied" }, (_current, handle) => {
    if (typeof handle !== "string") return { frames: [], closed: true, reason: "invalid_handle" };
    return active.get(handle)?.read() ?? { frames: [], closed: true, reason: closed.get(handle) ?? "invalid_handle" };
  }));
  ipc.handle(CLOSE, guard(undefined, (_current, handle) => {
    if (typeof handle !== "string") return;
    active.get(handle)?.close();
  }));

  const dispose = () => {
    if (disposed) return;
    disposed = true;
    retireHandles();
    for (const channel of [PREPARE, CONFIRM, READ, CLOSE]) ipc.removeHandler(channel);
    contents.removeListener("did-start-navigation", onStart);
    contents.removeListener("did-navigate", onCommit);
    contents.removeListener("did-stop-loading", onStop);
    contents.removeListener("did-navigate-in-page", onInPage);
    contents.removeListener("render-process-gone", onCrash);
    window.removeListener("close", retireHandles);
    window.removeListener("closed", dispose);
  };
  contents.on("did-start-navigation", onStart);
  contents.on("did-navigate", onCommit);
  contents.on("did-stop-loading", onStop);
  contents.on("did-navigate-in-page", onInPage);
  contents.on("render-process-gone", onCrash);
  window.on("close", retireHandles);
  window.once("closed", dispose);
  return dispose;
}
