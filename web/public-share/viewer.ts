import { PUBLIC_PAGE_LIMIT, PublicReadError, readPublic, type PublicReadQuery } from "./api";
import type { PublicSharePage } from "./types";

export type ViewerTransition =
  | "replace-start"
  | "replace-latest"
  | "replace-around"
  | "prepend"
  | "append"
  | "keep";

export interface ViewerState {
  phase: "loading" | "ready" | "hidden" | "unavailable" | "error";
  page: PublicSharePage | null;
  busy: boolean;
  loadingOlder: boolean;
  loadingNewer: boolean;
  transition: ViewerTransition;
  targetMessageId: string | null;
  deltaCount: number;
}

type RequestKind = "initial" | "revalidate" | "start" | "latest" | "around" | "older" | "newer";

export type PublicReader = (
  token: string,
  query: PublicReadQuery | undefined,
  signal: AbortSignal,
) => Promise<PublicSharePage>;

export class Viewer {
  state: ViewerState = {
    phase: "loading",
    page: null,
    busy: false,
    loadingOlder: false,
    loadingNewer: false,
    transition: "keep",
    targetMessageId: null,
    deltaCount: 0,
  };
  private generation = 0;
  private controller?: AbortController;
  private flight: RequestKind | null = null;
  private pending = false;
  private queued: { kind: RequestKind; query: PublicReadQuery; targetMessageId: string | null } | null = null;
  private hidden = false;
  private stopped = false;
  private failures = 0;
  private notBefore = 0;
  private poll?: ReturnType<typeof setTimeout>;
  private expiry?: ReturnType<typeof setTimeout>;
  private pendingAroundId: string | null = null;

  constructor(
    private readonly token: string,
    private readonly changed: (state: ViewerState) => void,
    private readonly read: PublicReader = readPublic,
    private readonly pageLimit = PUBLIC_PAGE_LIMIT,
  ) {}

  private emit(
    phase: ViewerState["phase"],
    page: PublicSharePage | null = this.state.page,
    transition: ViewerTransition = "keep",
    deltaCount = 0,
    targetMessageId: string | null = null,
  ) {
    this.state = {
      phase,
      page,
      busy: this.flight !== null,
      loadingOlder: this.flight === "older",
      loadingNewer: this.flight === "newer",
      transition,
      targetMessageId,
      deltaCount,
    };
    this.changed(this.state);
  }

  start(initialMessageId?: string) {
    this.pendingAroundId = initialMessageId?.trim() || null;
    if (this.pendingAroundId) {
      void this.run("around", { mode: "around", messageId: this.pendingAroundId, limit: this.pageLimit }, this.pendingAroundId);
    } else {
      void this.run("initial", { mode: "initial", limit: this.pageLimit }, null);
    }
  }

  dispose() {
    this.stopped = true;
    this.invalidate();
  }

  private invalidate() {
    this.generation++;
    this.controller?.abort();
    this.queued = null;
    clearTimeout(this.poll);
    clearTimeout(this.expiry);
  }

  visibility(hidden: boolean) {
    if (this.stopped || hidden === this.hidden) return;
    this.hidden = hidden;
    this.invalidate();
    // Even bfcache/resume must not paint previously authorized content before a fresh root read.
    this.emit(hidden ? "hidden" : "loading", null, "keep", 0, null);
    this.pending = !hidden;
    if (!hidden) {
      if (this.pendingAroundId) {
        void this.run("around", { mode: "around", messageId: this.pendingAroundId, limit: this.pageLimit }, this.pendingAroundId);
      } else {
        void this.run("initial", { mode: "initial", limit: this.pageLimit }, null);
      }
    }
  }

  retry() {
    if (this.stopped || this.hidden) return;
    if (this.pendingAroundId) {
      void this.run("around", { mode: "around", messageId: this.pendingAroundId, limit: this.pageLimit }, this.pendingAroundId);
    } else {
      void this.run("initial", { mode: "initial", limit: this.pageLimit }, null);
    }
  }

  jumpToStart() {
    if (this.stopped || this.hidden) return;
    this.pendingAroundId = null;
    this.enqueueOrRun("start", { mode: "start", limit: this.pageLimit }, null);
  }

  jumpToLatest() {
    if (this.stopped || this.hidden) return;
    this.pendingAroundId = null;
    this.enqueueOrRun("latest", { mode: "latest", limit: this.pageLimit }, null);
  }

  jumpAround(messageId: string) {
    const clean = messageId.trim();
    if (!clean || this.stopped || this.hidden) return;
    this.pendingAroundId = clean;
    this.enqueueOrRun("around", { mode: "around", messageId: clean, limit: this.pageLimit }, clean);
  }

  loadOlder() {
    const base = this.state.page;
    if (!base?.before_cursor || this.stopped || this.hidden) return;
    void this.run("older", { mode: "before", cursor: base.before_cursor, limit: this.pageLimit }, null);
  }

  loadNewer() {
    const base = this.state.page;
    if (!base || this.stopped || this.hidden) return;
    if (base.after_cursor) {
      void this.run("newer", { mode: "after", cursor: base.after_cursor, limit: this.pageLimit }, null);
    } else if (base.next_cursor) {
      void this.run("newer", { mode: "cursor", cursor: base.next_cursor, limit: 100 }, null);
    }
  }

  /** Backward-compatible alias for loading the next newer page. */
  more() {
    this.loadNewer();
  }

  private enqueueOrRun(kind: RequestKind, query: PublicReadQuery, targetMessageId: string | null) {
    if (this.flight !== null) {
      this.queued = { kind, query, targetMessageId };
      this.pending = false;
      this.generation++;
      this.controller?.abort();
      return;
    }
    void this.run(kind, query, targetMessageId);
  }

  private unavailable() {
    this.stopped = true;
    this.invalidate();
    this.emit("unavailable", null, "keep", 0, null);
  }

  private armExpiry(page: PublicSharePage) {
    clearTimeout(this.expiry);
    if (!page.expires_at) return true;
    const expiresAt = page.expires_at;
    const remaining = Date.parse(expiresAt) - Date.now();
    if (remaining <= 0) {
      this.unavailable();
      return false;
    }
    this.expiry = setTimeout(() => {
      if (Date.parse(expiresAt) <= Date.now()) this.unavailable();
      else this.armExpiry(page);
    }, Math.min(remaining, 2_147_483_647));
    return true;
  }

  private schedule(ms: number) {
    clearTimeout(this.poll);
    if (this.stopped || this.hidden) return;
    this.poll = setTimeout(() => {
      void this.run("revalidate", { mode: "initial", limit: this.pageLimit }, null);
    }, Math.min(ms, 2_147_483_647));
  }

  private async run(kind: RequestKind, query: PublicReadQuery, targetMessageId: string | null) {
    if (this.stopped || this.hidden) return;
    if (this.flight !== null) {
      if (kind === "initial" || kind === "revalidate") this.pending = true;
      return;
    }
    if (Date.now() < this.notBefore) {
      this.schedule(this.notBefore - Date.now());
      return;
    }

    const base = this.state.page;
    if (kind === "older" && (!base || query.mode !== "before" || query.cursor !== base.before_cursor)) return;
    if (kind === "newer") {
      if (!base) return;
      if (query.mode === "after" && query.cursor !== base.after_cursor) return;
      if (query.mode === "cursor" && query.cursor !== base.next_cursor) return;
    }

    this.flight = kind;
    this.pending = false;
    const generation = this.generation;
    const controller = (this.controller = new AbortController());
    const timer = setTimeout(() => controller.abort(), 15_000);
    this.emit(this.state.phase, this.state.page, "keep", 0, null);

    try {
      const page = await this.read(this.token, query, controller.signal);
      if (this.stopped || this.hidden || generation !== this.generation) return;
      if (!this.armExpiry(page)) return;

      if ((kind === "older" || kind === "newer") && base) {
        if (base.revision !== page.revision || base.content_version !== page.content_version) {
          this.generation++;
          this.emit("loading", null, "keep", 0, null);
          this.pending = true;
          return;
        }
        const ids = new Set(base.messages.map((m) => m.message_id));
        if (page.messages.some((m) => ids.has(m.message_id)) || base.messages.length + page.messages.length > 10000) {
          throw new PublicReadError(0, "invalid_response");
        }
        const combined: PublicSharePage =
          kind === "older"
            ? {
                ...page,
                messages: [...page.messages, ...base.messages],
                before_cursor: page.before_cursor,
                has_older: page.has_older,
                after_cursor: base.after_cursor,
                has_newer: base.has_newer,
                next_cursor: base.next_cursor,
              }
            : {
                ...page,
                messages: [...base.messages, ...page.messages],
                before_cursor: base.before_cursor,
                has_older: base.has_older,
                after_cursor: page.after_cursor,
                has_newer: page.has_newer,
                next_cursor: page.next_cursor,
              };
        if (new TextEncoder().encode(JSON.stringify(combined)).length > 16 * 1024 * 1024) {
          throw new PublicReadError(0, "response_limit");
        }
        this.flight = null;
        this.emit("ready", combined, kind === "older" ? "prepend" : "append", page.messages.length, null);
      } else if (kind === "revalidate" && base && base.revision === page.revision && base.content_version === page.content_version) {
        // Equivalent validity reads preserve loaded history, scroll position, and manual disclosures.
        this.flight = null;
        this.emit("ready", base, "keep", 0, null);
      } else {
        this.flight = null;
        if (kind === "around") {
          this.pendingAroundId = null;
          this.emit("ready", page, "replace-around", page.messages.length, targetMessageId);
        } else if (kind === "start") {
          this.emit("ready", page, "replace-start", page.messages.length, null);
        } else if (kind === "latest") {
          this.emit("ready", page, "replace-latest", page.messages.length, null);
        } else {
          const transition: ViewerTransition = page.open_at === "latest" ? "replace-latest" : "replace-start";
          this.emit("ready", page, transition, page.messages.length, null);
        }
      }
      this.failures = 0;
      this.schedule(Math.max(page.publication_status === "live" ? 15000 : 30000, page.poll_after_seconds * 1000));
    } catch (error) {
      if (this.stopped || this.hidden || generation !== this.generation) return;
      this.flight = null;
      if (error instanceof PublicReadError && error.status === 404) return this.unavailable();
      if (error instanceof PublicReadError && error.status === 409) {
        this.emit("loading", null, "keep", 0, null);
        this.pending = true;
        // Avoid an invalid-cursor loop: the next request has no cursor.
        this.notBefore = Date.now() + 1000;
      } else {
        this.emit("error", null, "keep", 0, null);
        const backoff = Math.min(300000, 5000 * 2 ** Math.min(this.failures++, 6));
        this.notBefore = Date.now() + Math.max(backoff, error instanceof PublicReadError ? error.retryAfter : 0);
        this.schedule(this.notBefore - Date.now());
      }
    } finally {
      clearTimeout(timer);
      const wasActive = this.flight !== null;
      this.flight = null;
      if (wasActive && !this.stopped && !this.hidden && generation === this.generation) {
        this.emit(this.state.phase, this.state.page, "keep", 0, null);
      }
      if (!this.stopped && !this.hidden) {
        if (this.queued) {
          const next = this.queued;
          this.queued = null;
          void this.run(next.kind, next.query, next.targetMessageId);
        } else if (this.pending) {
          this.pending = false;
          if (this.pendingAroundId) {
            void this.run("around", { mode: "around", messageId: this.pendingAroundId, limit: this.pageLimit }, this.pendingAroundId);
          } else {
            void this.run("initial", { mode: "initial", limit: this.pageLimit }, null);
          }
        }
      }
    }
  }
}
