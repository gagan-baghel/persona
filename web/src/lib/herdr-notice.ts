// The Agents list's recovery rows with Restart (#1916, docs/integrations/engines.md "When herdr is not running"), as on iOS
// (HerdrNotice.swift) and Android (#2066): told before a message to an agent there fails, not after. Only classic herdr in the
// machine's engine set (engine_hosts): Herdr App's herdr-core has no server for the node to start.

import { ApiError, api, enc } from "./api";
import { currentHosts } from "./engines";
import type { Machine } from "./types";
import { t } from "../i18n";

/** GET /api/v1/machines/{mid}/herdr. `known` false: the node could not say (offline, older, Herdr App), which is not
 *  "it does not run". */
export interface HerdrState {
  autostart: boolean;
  running: boolean;
  known: boolean;
}

/** Why a "Start" did not work: what the row says, in words, and what "Copy details" copies (the hub's own text, its status and
 *  request id), kept out of the row. */
export interface HerdrFailure {
  text: string;
  detail: string;
}

/** How often the list asks while it is shown: once a minute, as on Apple (#4685). Each read is a node round trip on the hub,
 *  and the list asks again at once when a watched machine comes online or changes engine, or the tab is shown (#5060). */
export const HERDR_POLL_MS = 60_000;
const HERDR_SHARED_TTL_MS = HERDR_POLL_MS - 1_000;
const HERDR_SHARED_KEY = "persona.herdr.watch.v1";

interface SharedHerdrState {
  at: number;
  key: string;
  stopped: string[];
  sender?: string;
}

export interface HerdrWatchOptions {
  /** Coordinate polls across same-origin tabs via localStorage/BroadcastChannel (defaults to true for `herdrApi`). */
  shared?: boolean;
  storageKey?: string;
}

/** A machine the row can be about: online, with classic herdr in its engine set (engine_hosts; an older hub's single
 *  engine stands for its set), whether or not herdr is the default host (#17037). */
export function herdrWatched(m: Pick<Machine, "online" | "engine" | "engine_hosts" | "engine_default">): boolean {
  return m.online && currentHosts(m).hosts.includes("herdr");
}

/** The node's and the hub's known failures of herdr.server.start (server/internal/node/herdrstart.go) in words;
 *  unknown failures use the general recovery message. */
export function herdrFailureText(message: string): string {
  const m = message.trim();
  if (m.includes("herdr server stopped right after starting")) return t("herdr-notice.exited");
  if (m.includes("herdr is not installed")) return t("herdr-notice.not_installed");
  if (m.includes("herdr did not answer on")) return t("herdr-notice.no_answer");
  if (m.includes("start herdr server:")) return t("herdr-notice.cannot_run");
  if (m.includes("unknown method herdr.server.start")) return t("herdr-notice.node_too_old");
  if (m.includes("machine is offline")) return t("herdr-notice.offline");
  const low = m.toLowerCase();
  if (low.includes("deadline exceeded") || low.includes("timed out") || low.includes("timeout")) return t("herdr-notice.timeout");
  return t("herdr-notice.cannot_run");
}

export function herdrFailure(error: unknown): HerdrFailure {
  if (error instanceof ApiError) {
    const original = typeof error.body.detail === "string" ? error.body.detail : error.message;
    const lines = [original, `HTTP ${error.status}`];
    if (error.requestId) lines.push(`Request ${error.requestId}`);
    return { text: herdrFailureText(original), detail: lines.join("\n") };
  }
  const text = error instanceof Error ? error.message : String(error);
  return { text: herdrFailureText(text), detail: text };
}

export interface HerdrApi {
  read: (mid: string) => Promise<HerdrState>;
  start: (mid: string) => Promise<HerdrState>;
}

export const herdrApi: HerdrApi = {
  read: (mid) => api<HerdrState>(`/machines/${enc(mid)}/herdr`),
  start: (mid) => api<HerdrState>(`/machines/${enc(mid)}/herdr/start`, { method: "POST" }),
};

export interface HerdrSnapshot {
  /** The machines whose herdr is known not to run, as last read. */
  stopped: ReadonlySet<string>;
  /** "Start" pressed and not answered yet. */
  starting: ReadonlySet<string>;
  /** Why the last "Start" did not work (shown under the row until it is pressed again). */
  failures: ReadonlyMap<string, HerdrFailure>;
}

/** Which machines' herdr does not run, and the starts made from the rows. A plain store (subscribe / snapshot) so a
 *  read that changes nothing redraws nothing. */
export class HerdrWatch {
  private snap: HerdrSnapshot = { stopped: new Set(), starting: new Set(), failures: new Map() };
  private listeners = new Set<() => void>();
  /** Their hub has no such row (older than it, 404): not asked again. */
  private unsupported = new Set<string>();
  /** Started from here and the node said it answers: that stands until the hub says running too (a hub that only
   *  knew what node.info said went on saying "not running"). */
  private started = new Set<string>();
  private readonly shared: boolean;
  private readonly storageKey: string;
  private readonly senderId =
    typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
      ? crypto.randomUUID()
      : `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
  private refreshSeq = 0;
  private watchedIds = new Set<string>();
  private bc?: BroadcastChannel;
  private offSync?: () => void;

  constructor(private readonly hub: HerdrApi = herdrApi, options: HerdrWatchOptions = {}) {
    this.shared = options.shared ?? hub === herdrApi;
    this.storageKey = options.storageKey ?? HERDR_SHARED_KEY;
  }

  subscribe = (fn: () => void) => {
    this.listeners.add(fn);
    if (this.listeners.size === 1) this.attachSync();
    return () => {
      this.listeners.delete(fn);
      if (this.listeners.size === 0) {
        this.offSync?.();
        this.offSync = undefined;
      }
    };
  };
  snapshot = () => this.snap;

  private set(next: Partial<HerdrSnapshot>) {
    this.snap = { ...this.snap, ...next };
    this.listeners.forEach((fn) => fn());
  }

  private attachSync() {
    if (!this.shared || typeof window === "undefined") return;
    const apply = (raw: string | null) => {
      const parsed = parseSharedHerdrState(raw);
      if (!parsed || (parsed.sender && parsed.sender === this.senderId)) return;
      const next = new Set(parsed.stopped.filter((id) => this.watchedIds.has(id) && !this.started.has(id) && !this.snap.starting.has(id)));
      if (!sameSet(next, this.snap.stopped)) this.set({ stopped: next });
    };
    const onStorage = (e: StorageEvent) => {
      if (e.key === this.storageKey) apply(e.newValue);
    };
    window.addEventListener("storage", onStorage);
    let bc: BroadcastChannel | undefined;
    try {
      if (typeof BroadcastChannel !== "undefined") {
        bc = new BroadcastChannel(this.storageKey);
        bc.onmessage = (e) => {
          if (typeof e.data === "string") apply(e.data);
        };
      }
    } catch {
      bc = undefined;
    }
    this.bc = bc;
    this.offSync = () => {
      window.removeEventListener("storage", onStorage);
      if (this.bc === bc) this.bc = undefined;
      bc?.close();
    };
  }

  private readShared(watchedKey: string): SharedHerdrState | undefined {
    if (!this.shared || typeof localStorage === "undefined") return undefined;
    try {
      const parsed = parseSharedHerdrState(localStorage.getItem(this.storageKey));
      if (!parsed || parsed.key !== watchedKey) return undefined;
      if (Date.now() - parsed.at >= HERDR_SHARED_TTL_MS) return undefined;
      return parsed;
    } catch {
      return undefined;
    }
  }

  private writeShared(watchedKey: string, stopped: ReadonlySet<string>, at = Date.now()) {
    if (!this.shared || typeof localStorage === "undefined") return;
    const payload = JSON.stringify({ at, key: watchedKey, stopped: [...stopped].sort(), sender: this.senderId } satisfies SharedHerdrState);
    try {
      localStorage.setItem(this.storageKey, payload);
    } catch {
      // Ignore storage quota / private mode failures.
    }
    try {
      if (this.bc) {
        this.bc.postMessage(payload);
      } else if (typeof BroadcastChannel !== "undefined") {
        const bc = new BroadcastChannel(this.storageKey);
        bc.postMessage(payload);
        bc.close();
      }
    } catch {
      // Ignore environments without BroadcastChannel.
    }
  }

  private invalidateShared(stopped: ReadonlySet<string>) {
    this.writeShared("", stopped, 0);
  }

  /** Asks about each watched machine. A failed read keeps what the row showed (one lost poll must not flash it); a
   *  machine no longer watched (offline, another engine) loses its row. */
  async refresh(machines: Pick<Machine, "id" | "online" | "engine" | "engine_hosts" | "engine_default">[]): Promise<void> {
    const seq = ++this.refreshSeq;
    const ids = new Set(machines.filter(herdrWatched).map((m) => m.id));
    this.watchedIds = ids;
    for (const id of [...this.started]) if (!ids.has(id)) this.started.delete(id);
    if (!ids.size) {
      if (this.snap.stopped.size) this.set({ stopped: new Set() });
      return;
    }
    const pollIds = [...ids].filter((id) => !this.unsupported.has(id)).sort();
    const watchedKey = pollIds.join("|");
    const cached = this.readShared(watchedKey);
    if (cached) {
      const next = new Set(cached.stopped.filter((id) => ids.has(id) && !this.started.has(id) && !this.snap.starting.has(id)));
      if (!sameSet(next, this.snap.stopped)) this.set({ stopped: next });
      return;
    }
    const results = new Map<string, HerdrState>();
    const unsupportedNow = new Set<string>();
    let anySuccess = false;
    await Promise.all(pollIds.map(async (id) => {
      try {
        results.set(id, await this.hub.read(id));
        anySuccess = true;
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) {
          this.unsupported.add(id);
          unsupportedNow.add(id);
        }
      }
    }));
    if (seq !== this.refreshSeq) return;
    const next = new Set([...this.snap.stopped].filter((id) => this.watchedIds.has(id) && !unsupportedNow.has(id)));
    for (const [id, state] of results) {
      if (!this.watchedIds.has(id) || this.snap.starting.has(id)) continue; // a start made meanwhile answers for itself
      if (state.running) this.started.delete(id); // the hub knows now: a later stop shows again
      if (state.known && !state.running && !this.started.has(id)) next.add(id);
      else next.delete(id);
    }
    for (const id of this.started) next.delete(id);
    if (anySuccess) this.writeShared(watchedKey, next);
    if (!sameSet(next, this.snap.stopped)) this.set({ stopped: next });
  }

  /** The row's "Start": the node starts herdr's server whatever "start automatically when needed" says. */
  async start(id: string): Promise<void> {
    if (this.snap.starting.has(id)) return;
    const failures = new Map(this.snap.failures);
    failures.delete(id);
    this.set({ starting: new Set([...this.snap.starting, id]), failures });
    let failure: HerdrFailure | undefined;
    let ran = false;
    try {
      ran = (await this.hub.start(id)).running;
      if (!ran) failure = { text: t("herdr-notice.no_answer_after_start"), detail: "herdr.server.start: running false" };
    } catch (e) {
      failure = herdrFailure(e);
    }
    const starting = new Set(this.snap.starting);
    starting.delete(id);
    const next: Partial<HerdrSnapshot> = { starting };
    if (ran) {
      this.started.add(id);
      const stopped = new Set(this.snap.stopped);
      stopped.delete(id);
      next.stopped = stopped;
      this.invalidateShared(stopped);
    }
    if (failure) next.failures = new Map(this.snap.failures).set(id, failure);
    this.set(next);
  }
}

function parseSharedHerdrState(raw: string | null): SharedHerdrState | undefined {
  if (!raw) return undefined;
  try {
    const parsed = JSON.parse(raw) as Partial<SharedHerdrState>;
    if (typeof parsed.at !== "number" || typeof parsed.key !== "string" || !Array.isArray(parsed.stopped)) return undefined;
    return {
      at: parsed.at,
      key: parsed.key,
      stopped: parsed.stopped.filter((x): x is string => typeof x === "string"),
      ...(typeof parsed.sender === "string" ? { sender: parsed.sender } : {}),
    };
  } catch {
    return undefined;
  }
}

function sameSet(a: ReadonlySet<string>, b: ReadonlySet<string>): boolean {
  return a.size === b.size && [...a].every((x) => b.has(x));
}
