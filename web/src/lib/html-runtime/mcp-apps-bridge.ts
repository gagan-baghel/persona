// SEP-1865 MCP Apps JSON-RPC 2.0 Host Bridge Adapter (RFC 5.1, Phase 3).
// Translates SEP-1865 `ui/*` postMessage requests & notifications into Persona's native
// confirmation flow (`reply`, `open`), height clamping `[44..640]`, display mode switching,
// live `--p-*` theme token updates, and 50–100 ms throttled `tool-input-partial` streaming.
import { openTarget } from "../assistant-blocks";
import { CONTENT_MOST, FRAME_MIN, HEIGHT_MAX } from "./height";
import { MORPH_DEFAULT_MS, MORPH_MAX_MS, MORPH_MIN_MS } from "./morphdom";
import type { ExecutionLane, HtmlDisplayMode } from "./tier-router";
import { effectiveDisplayMode, normalizeDisplayMode } from "./tier-router";

export const SEP_1865_PROTOCOL_VERSION = "2026-01-26";

export interface JsonRpcRequest {
  jsonrpc: "2.0";
  id?: string | number | null;
  method: string;
  params?: Record<string, unknown>;
}

export interface JsonRpcResponse {
  jsonrpc: "2.0";
  id: string | number | null;
  result?: unknown;
  error?: { code: number; message: string };
}

export interface McpHostContext {
  theme: "light" | "dark";
  themeVars: Readonly<Record<string, string>>;
  locale: string;
  containerWidth: number;
  displayMode: HtmlDisplayMode;
  availableDisplayModes: readonly HtmlDisplayMode[];
  tier: ExecutionLane;
  networkBlocked: true;
}

export interface McpAppsBridgeHandlers {
  /** Expected per-instance nonce when verifying envelopes from an opaque-origin srcdoc frame. */
  nonce: string;
  /** Initial host context (theme, `--p-*` vars, locale, width, display mode, tier). */
  getContext: () => McpHostContext;
  /** Sends a JSON-RPC response or notification back to the guest frame. */
  postToGuest: (message: Record<string, unknown>) => void;
  /** Routes `ui/message` through Persona's native confirmation dialog & `expected_version` CAS. */
  onMessage: (text: string) => Promise<boolean>;
  /** Routes `ui/open-link` (after `openTarget` allowlist check) through Persona's native confirmation dialog. */
  onOpenLink: (url: string) => Promise<boolean>;
  /** Handles `ui/size-changed` (clamped height in CSS px). */
  onSizeChanged?: (height: number) => void;
  /** Handles `ui/request-display-mode`, returning the settled display mode. */
  onRequestDisplayMode?: (mode: HtmlDisplayMode) => HtmlDisplayMode;
  /** Optional viewport width provider for narrow-screen `side_panel` -> `fullscreen` fallback. */
  getViewportWidth?: () => number;
  /** Throttle window (50–100 ms) for `ui/notifications/tool-input-partial`. Default: 75 ms. */
  partialIntervalMs?: number;
}

export interface McpAppsHostBridge {
  /** Handles one inbound message from the guest frame; returns true if recognized as SEP-1865 JSON-RPC. */
  handleGuestMessage(raw: unknown): Promise<boolean>;
  /** Pushes `ui/notifications/tool-input` (final complete tool input, unlocks write actions). */
  sendToolInput(args: Record<string, unknown>): void;
  /** Pushes `ui/notifications/tool-input-partial` on a 50–100 ms throttle window (locks writes until final). */
  sendToolInputPartial(partialArgs: Record<string, unknown>): void;
  /** Pushes `ui/notifications/host-context-changed` (live `--p-*` tokens, theme, locale, width, displayMode). */
  sendHostContextChanged(patch?: Partial<McpHostContext>): void;
  /** Whether the guest completed `ui/initialize`. */
  readonly initialized: boolean;
  /** Whether write operations (`ui/message`, `ui/open-link`) are locked while tool-input is still streaming. */
  readonly streamingLocked: boolean;
  /** Stops any pending partial-input timers. */
  dispose(): void;
}

const SENSITIVE_KEY_PATTERN = /(cookie|authorization|hub_token|access_token|secret|password)/i;
const FORBIDDEN_PROTO_KEYS: ReadonlySet<string> = new Set(["__proto__", "constructor", "prototype"]);

function sanitizeToolValue(value: unknown, depth: number): unknown {
  if (Array.isArray(value)) {
    if (depth > 6) return [];
    return value.map((item) => sanitizeToolValue(item, depth + 1));
  }
  if (value && typeof value === "object") {
    return sanitizeToolInput(value as Record<string, unknown>, depth);
  }
  return value;
}

/** Strips sensitive credential-like keys before forwarding tool input to a guest MCP App. */
export function sanitizeToolInput(input: Record<string, unknown>, depth = 0): Record<string, unknown> {
  if (depth > 6) return {};
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(input)) {
    if (FORBIDDEN_PROTO_KEYS.has(k) || SENSITIVE_KEY_PATTERN.test(k)) continue;
    if (Array.isArray(v)) {
      out[k] = sanitizeToolValue(v, depth + 1);
    } else if (v && typeof v === "object") {
      out[k] = sanitizeToolInput(v as Record<string, unknown>, depth + 1);
    } else {
      out[k] = v;
    }
  }
  return out;
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

/**
 * Extracts a text message from SEP-1865 `ui/message` params:
 * supports `{ text: string }`, `{ content: { type: "text", text: string } }`,
 * or `{ content: Array<{ type: "text", text: string }> }`.
 */
function extractMessageText(params: Record<string, unknown> | undefined): string {
  if (!params) return "";
  if (typeof params.text === "string" && params.text.trim()) return params.text.trim();
  const content = params.content;
  if (typeof content === "string" && content.trim()) return content.trim();
  if (isObject(content) && typeof content.text === "string") return content.text.trim();
  if (Array.isArray(content)) {
    const joined = content
      .filter((c): c is Record<string, unknown> => isObject(c) && typeof c.text === "string")
      .map((c) => (c.text as string).trim())
      .filter(Boolean)
      .join("\n");
    if (joined) return joined;
  }
  return "";
}

/**
 * Creates a SEP-1865 JSON-RPC 2.0 host bridge adapter bound to one mounted sandbox frame.
 */
export function createMcpAppsHostBridge(handlers: McpAppsBridgeHandlers): McpAppsHostBridge {
  const rawInterval = typeof handlers.partialIntervalMs === "number" && Number.isFinite(handlers.partialIntervalMs)
    ? handlers.partialIntervalMs
    : MORPH_DEFAULT_MS;
  const intervalMs = Math.min(MORPH_MAX_MS, Math.max(MORPH_MIN_MS, Math.round(rawInterval)));
  let initialized = false;
  let streamingLocked = false;
  let disposed = false;
  let pendingPartial: Record<string, unknown> | null = null;
  let partialTimer: ReturnType<typeof setTimeout> | null = null;
  let lastPartialAt = 0;

  const sendResponse = (id: string | number | null | undefined, result?: unknown, error?: { code: number; message: string }) => {
    if (disposed || id === undefined) return;
    const msg: JsonRpcResponse = error
      ? { jsonrpc: "2.0", id, error }
      : { jsonrpc: "2.0", id, result };
    handlers.postToGuest({ ...msg, n: handlers.nonce });
  };

  const sendNotification = (method: string, params: Record<string, unknown>) => {
    if (disposed) return;
    handlers.postToGuest({ jsonrpc: "2.0", method, params, n: handlers.nonce });
  };

  const flushPartial = () => {
    partialTimer = null;
    if (disposed || !pendingPartial) return;
    const payload = pendingPartial;
    pendingPartial = null;
    lastPartialAt = Date.now();
    sendNotification("ui/notifications/tool-input-partial", { arguments: sanitizeToolInput(payload) });
  };

  return {
    get initialized() {
      return initialized;
    },
    get streamingLocked() {
      return streamingLocked;
    },
    async handleGuestMessage(raw: unknown): Promise<boolean> {
      if (disposed || !isObject(raw)) return false;
      // Optional envelope nonce verification: if message carries `n`, it must match this instance's nonce.
      if ("n" in raw && raw.n !== handlers.nonce) return false;
      if (raw.jsonrpc !== "2.0" || typeof raw.method !== "string") return false;

      const id = (typeof raw.id === "string" || typeof raw.id === "number" || raw.id === null) ? raw.id : undefined;
      const params = isObject(raw.params) ? raw.params : undefined;

      switch (raw.method) {
        case "ui/initialize": {
          initialized = true;
          const ctx = handlers.getContext();
          sendResponse(id, {
            protocolVersion: SEP_1865_PROTOCOL_VERSION,
            hostInfo: { name: "Persona", version: "1.1" },
            hostCapabilities: {
              message: true,
              openLink: true,
              displayModes: [...ctx.availableDisplayModes],
              hostContextChanged: true,
              toolInputPartial: true,
            },
            hostContext: ctx,
          });
          return true;
        }

        case "ui/size-changed": {
          const rawHeight = typeof params?.height === "number" ? params.height : Number.NaN;
          if (Number.isFinite(rawHeight) && rawHeight >= 0 && rawHeight <= CONTENT_MOST) {
            const ctx = handlers.getContext();
            const clamped = ctx.displayMode === "inline"
              ? Math.min(HEIGHT_MAX, Math.max(FRAME_MIN, Math.ceil(rawHeight)))
              : Math.max(FRAME_MIN, Math.ceil(rawHeight));
            handlers.onSizeChanged?.(clamped);
          }
          if (id !== undefined) sendResponse(id, { ok: true });
          return true;
        }

        case "ui/message": {
          if (streamingLocked) {
            sendResponse(id, undefined, { code: -32001, message: "Tool input is still streaming; writes are locked" });
            return true;
          }
          const text = extractMessageText(params);
          if (!text) {
            sendResponse(id, undefined, { code: -32602, message: "ui/message requires non-empty text" });
            return true;
          }
          try {
            const accepted = await handlers.onMessage(text);
            sendResponse(id, { accepted, isError: !accepted });
          } catch {
            sendResponse(id, undefined, { code: -32603, message: "Internal host error" });
          }
          return true;
        }

        case "ui/open-link": {
          if (streamingLocked) {
            sendResponse(id, undefined, { code: -32001, message: "Tool input is still streaming; writes are locked" });
            return true;
          }
          const url = typeof params?.url === "string" ? params.url.trim() : "";
          if (!url || !openTarget(url)) {
            sendResponse(id, undefined, { code: -32602, message: "Link target is not allowed" });
            return true;
          }
          try {
            const opened = await handlers.onOpenLink(url);
            sendResponse(id, { opened, isError: !opened });
          } catch {
            sendResponse(id, undefined, { code: -32603, message: "Internal host error" });
          }
          return true;
        }

        case "ui/request-display-mode": {
          const requested = normalizeDisplayMode(typeof params?.mode === "string" ? params.mode : "inline");
          const effective = effectiveDisplayMode(requested, handlers.getViewportWidth?.());
          const settled = handlers.onRequestDisplayMode ? handlers.onRequestDisplayMode(effective) : effective;
          sendResponse(id, { mode: settled });
          return true;
        }

        default: {
          if (id !== undefined) {
            sendResponse(id, undefined, { code: -32601, message: `Unsupported method: ${raw.method}` });
          }
          return true;
        }
      }
    },

    sendToolInput(args: Record<string, unknown>) {
      if (disposed) return;
      if (partialTimer !== null) {
        clearTimeout(partialTimer);
        partialTimer = null;
      }
      pendingPartial = null;
      streamingLocked = false;
      sendNotification("ui/notifications/tool-input", { arguments: sanitizeToolInput(args) });
    },

    sendToolInputPartial(partialArgs: Record<string, unknown>) {
      if (disposed) return;
      streamingLocked = true;
      pendingPartial = partialArgs;
      const elapsed = Date.now() - lastPartialAt;
      if (lastPartialAt === 0 || elapsed >= intervalMs) {
        if (partialTimer !== null) {
          clearTimeout(partialTimer);
          partialTimer = null;
        }
        flushPartial();
      } else if (partialTimer === null) {
        partialTimer = setTimeout(flushPartial, Math.max(1, intervalMs - elapsed));
      }
    },

    sendHostContextChanged(patch?: Partial<McpHostContext>) {
      if (disposed) return;
      const ctx = { ...handlers.getContext(), ...(patch ?? {}) };
      sendNotification("ui/notifications/host-context-changed", ctx as unknown as Record<string, unknown>);
    },

    dispose() {
      disposed = true;
      pendingPartial = null;
      if (partialTimer !== null) {
        clearTimeout(partialTimer);
        partialTimer = null;
      }
    },
  };
}
