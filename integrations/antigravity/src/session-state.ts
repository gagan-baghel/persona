import { randomBytes } from "node:crypto";
import { closeSync, constants, fstatSync, fsyncSync, lstatSync, mkdirSync, openSync, readFileSync, renameSync, rmSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const SESSION_STATE = ".persona-session.json";
const UUID = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/i;
const OPTIONAL_STRING_KEYS = ["model", "explicit_model", "title", "supervision_policy", "origin"] as const;

export interface SessionIdentity {
  runtime: string;
  launcher: string;
  prefix: string;
}

export interface SessionStateInput {
  created_at: number;
  cwd: string;
  awaiting_first_message: boolean;
  assistant: boolean;
  deferred: boolean;
  model?: string;
  explicit_model?: string;
  title?: string;
  title_manual?: boolean;
  supervision_policy?: string;
  origin?: string;
  inbox_policy?: Record<string, unknown> | null;
  mode_info?: Record<string, unknown> | null;
  [key: string]: unknown;
}

export interface PersistedSessionState extends SessionStateInput, SessionIdentity {
  version: 1;
  raw_id: string;
}

export interface SessionStateStore {
  read(rawId: string): PersistedSessionState | undefined;
  write(rawId: string, state: SessionStateInput): void;
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

// Conversation metadata and accepted inputs share the same private, symlink-safe directory.
export function sessionFile(agyDir: string, name: typeof SESSION_STATE | `.persona-queue-${string}.json`) {
  function directory(rawId: string, create = false): string {
    if (!UUID.test(rawId)) throw new Error("Invalid Persona native session id");
    if (create) mkdirSync(agyDir, { recursive: true, mode: 0o700 });
    if (!statSync(agyDir).isDirectory()) throw new Error("Invalid Antigravity configuration directory");
    let dir = agyDir;
    for (const part of ["brain", rawId]) {
      dir = join(dir, part);
      if (create) {
        try {
          mkdirSync(dir, { mode: 0o700 });
        } catch (error) {
          if ((error as NodeJS.ErrnoException | null)?.code !== "EEXIST") throw error;
        }
      }
      if (!lstatSync(dir).isDirectory()) throw new Error("Invalid Persona session directory");
    }
    return dir;
  }

  return {
    read(rawId: string, maxBytes = Infinity): unknown {
      // Most native sessions have neither file. Skip the parent checks when there is nothing to read.
      if (!UUID.test(rawId)) throw new Error("Invalid Persona native session id");
      const path = join(agyDir, "brain", rawId, name);
      const entry = lstatSync(path, { throwIfNoEntry: false });
      if (!entry) return undefined;
      if (!entry.isFile()) throw new Error("Invalid Persona session file");
      directory(rawId);
      const fd = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
      try {
        const info = fstatSync(fd);
        if (!info.isFile() || info.size > maxBytes) throw new Error("Invalid Persona session file");
        return JSON.parse(readFileSync(fd, "utf8"));
      } finally {
        closeSync(fd);
      }
    },
    write(rawId: string, contents: string, flush = false): void {
      const dir = directory(rawId, true);
      const temp = join(dir, `${name}.${process.pid}.${randomBytes(8).toString("hex")}`);
      const fd = openSync(temp, constants.O_WRONLY | constants.O_CREAT | constants.O_EXCL | constants.O_NOFOLLOW, 0o600);
      try {
        try {
          writeFileSync(fd, contents);
          if (flush) fsyncSync(fd);
        } finally {
          closeSync(fd);
        }
        renameSync(temp, join(dir, name));
      } catch (error) {
        try { rmSync(temp, { force: true }); } catch { /* Preserve the write failure. */ }
        throw error;
      }
    },
  };
}

// Only explicit Persona starts get this marker. A native summary or an empty brain directory is not ownership.
export function createSessionStateStore(agyDir: string, identity: SessionIdentity): SessionStateStore {
  const file = sessionFile(agyDir, SESSION_STATE);
  return {
    read(rawId: string): PersistedSessionState | undefined {
      try {
        const parsed = file.read(rawId);
        if (!isPlainObject(parsed)) return undefined;
        if (
          parsed.version !== 1 ||
          parsed.raw_id !== rawId ||
          parsed.runtime !== identity.runtime ||
          parsed.launcher !== identity.launcher ||
          parsed.prefix !== identity.prefix ||
          typeof parsed.created_at !== "number" ||
          !Number.isFinite(parsed.created_at) ||
          parsed.created_at <= 0 ||
          typeof parsed.cwd !== "string" ||
          !parsed.cwd ||
          typeof parsed.awaiting_first_message !== "boolean" ||
          typeof parsed.assistant !== "boolean" ||
          typeof parsed.deferred !== "boolean" ||
          OPTIONAL_STRING_KEYS.some((key) => parsed[key] !== undefined && typeof parsed[key] !== "string") ||
          (parsed.title_manual !== undefined && typeof parsed.title_manual !== "boolean") ||
          (parsed.inbox_policy != null && !isPlainObject(parsed.inbox_policy)) ||
          (parsed.mode_info != null && !isPlainObject(parsed.mode_info))
        ) {
          return undefined;
        }
        return parsed as unknown as PersistedSessionState;
      } catch {
        /* An absent or damaged marker never promotes a native internal session. */
        return undefined;
      }
    },
    write(rawId: string, state: SessionStateInput): void {
      file.write(rawId, `${JSON.stringify({ ...state, ...identity, raw_id: rawId, version: 1 })}\n`);
    },
  };
}

export { SESSION_STATE };
