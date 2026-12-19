import type { TerminalFrame } from "../../../lib/terminal";

const MAX_BATCH_FRAMES = 16;
const MAX_BATCH_BYTES = 256 * 1024;
const PREPARE_REASONS = ["not_local", "unavailable", "unsupported", "denied", "timeout"] as const;
const CONFIRM_REASONS = ["mismatch", "denied", "closed", "timeout", "invalid_handle"] as const;

interface Target {
  machineId: string;
  sessionId: string;
  paneAddress?: string;
}

type PrepareReply = { ok: true; handle: string; nonce: string; machineId: string }
  | { ok: false; reason: typeof PREPARE_REASONS[number] };

type ConfirmReply = { ok: true } | { ok: false; reason: typeof CONFIRM_REASONS[number] };

interface ReadReply {
  frames: TerminalFrame[];
  closed?: boolean;
  reason?: string;
}

interface PreloadTerminalLocal {
  prepare(target: Target): Promise<unknown>;
  confirm(handle: string, commitment: string): Promise<unknown>;
  read(handle: string): Promise<unknown>;
  close(handle: string): Promise<unknown>;
}

export interface TerminalLocalBridge {
  prepare(target: Target): Promise<PrepareReply | null>;
  confirm(handle: string, commitment: string): Promise<ConfirmReply | null>;
  read(handle: string): Promise<ReadReply | null>;
  close(handle: string): Promise<void>;
}

// Core's strict unpadded base64url encoding of 32 bytes leaves two zero bits in the last character.
export function isTerminalOutputSecret(value: unknown): value is string {
  return typeof value === "string" && /^[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$/.test(value);
}

function record(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? value as Record<string, unknown>
    : undefined;
}

function positiveInteger(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0;
}

function isBase64(data: string): boolean {
  if (data.length % 4 !== 0 || /[^A-Za-z0-9+/=]/.test(data)) return false;
  const padding = data.indexOf("=");
  if (padding < 0) return true;
  if (padding === data.length - 1) return /^[AEIMQUYcgkosw048]$/.test(data[padding - 1]);
  return padding === data.length - 2 && data.endsWith("==") && /^[AQgw]$/.test(data[padding - 1]);
}

function frameFrom(frame: Record<string, unknown>): TerminalFrame | null {
  const { epoch, seq, full, cols, rows, data } = frame;
  if (typeof epoch !== "string" || !epoch || epoch.length > 1024 || /[\p{Cc}\p{Z}]/u.test(epoch) ||
      !positiveInteger(seq) || typeof full !== "boolean" ||
      !positiveInteger(cols) || !positiveInteger(rows) || typeof data !== "string" || !isBase64(data)) return null;
  return { epoch, seq, full, cols, rows, data };
}

/** The optional Desktop preload, narrowed at runtime so older bridges and plain browsers skip it. */
export function desktopTerminalLocal(): TerminalLocalBridge | null {
  const desktop = typeof window === "undefined" ? undefined : record(window.personaDesktop);
  const local = record(desktop?.terminalLocal) as Partial<PreloadTerminalLocal> | undefined;
  if (!local || typeof local.prepare !== "function" || typeof local.confirm !== "function" ||
      typeof local.read !== "function" || typeof local.close !== "function") return null;
  const preload = local as PreloadTerminalLocal;

  async function close(handle: string): Promise<void> {
    try { await preload.close(handle); } catch { /* A closed window can no longer reach its preload. */ }
  }

  return {
    async prepare(target) {
      const result = record(await preload.prepare(target));
      if (result?.ok === false) {
        const reason = PREPARE_REASONS.find((reason) => reason === result.reason);
        return reason ? { ok: false, reason } : null;
      }
      if (result?.ok !== true || typeof result.handle !== "string" || !result.handle) return null;
      const { handle, nonce, machineId } = result;
      if (machineId !== target.machineId || !isTerminalOutputSecret(nonce)) {
        void close(handle);
        return null;
      }
      return { ok: true, handle, nonce, machineId };
    },
    async confirm(handle, commitment) {
      const result = record(await preload.confirm(handle, commitment));
      if (result?.ok === true) return { ok: true };
      if (result?.ok !== false) return null;
      const reason = CONFIRM_REASONS.find((reason) => reason === result.reason);
      return reason ? { ok: false, reason } : null;
    },
    async read(handle) {
      const result = record(await preload.read(handle));
      if (!result) return null;
      const { frames: batch, closed, reason } = result;
      if (!Array.isArray(batch) || batch.length > MAX_BATCH_FRAMES || (closed !== undefined && typeof closed !== "boolean") ||
          (reason !== undefined && typeof reason !== "string")) return null;
      const frames: TerminalFrame[] = [];
      let bytes = 0;
      for (const value of batch) {
        const raw = record(value);
        if (typeof raw?.data !== "string") return null;
        bytes += raw.data.length;
        if (bytes > MAX_BATCH_BYTES) return null;
        const frame = frameFrom(raw);
        if (!frame) return null;
        frames.push(frame);
      }
      return { frames, ...(closed === undefined ? {} : { closed }), ...(reason === undefined ? {} : { reason }) };
    },
    close,
  };
}
