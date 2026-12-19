// A reply's translation block by block, as the model writes it (#20453; docs/protocol/protocol.md, the
// `/api/v1/translate/message` `stream` row). The hub's manager splits the reply into blocks (paragraphs, headings,
// list items, quotes, table cells; code and math stay as they are) and answers at once with them; this then asks the
// same route for what came since (a poll the manager holds for at most 1.5 s), until the translation is done.
//
// Loaded on intent with lib/translate.ts, never on the first screen. One entry per signed-in owner, manager, target
// and exact text: showing, hiding, switching between Bilingual and Translation only or opening the reply again never
// asks again. An entry whose last view went away (the chat closed, the reply scrolled out of a list, the language
// changed) cancels its translation on the hub at once; drawn again, it goes on from what the hub kept (each block's
// translation is cached there). No message text is stored in browser storage; only which replies were left showing
// their translation is (lib/reply-translation-memory.ts).

import type { Components } from "react-markdown";
import type { PluggableList } from "unified";
import { t } from "../i18n";
import { api, ApiError, credentialOwner, errorText, onCredentialChange } from "./api";
import { stampedHeaders } from "./manager-choice";

import { defaultReplyMode, type ReplyTranslationMode } from "./reply-translation-mode";

export type { ReplyTranslationMode } from "./reply-translation-mode";

/** One block of the reply as the hub split it. */
export interface TranslationBlock {
  id: string;
  kind: "heading" | "paragraph" | "item" | "quote" | "cell" | string;
  prefix: string;
  source: string;
  cont?: string;
}

interface TranslationEvent {
  type: "start" | "delta" | "end" | "wait" | "error" | "done";
  id?: string;
  text?: string;
  kept?: boolean;
  target?: string;
  blocks?: TranslationBlock[];
  suffix?: string;
  code?: string;
  error?: string;
  retry_after?: number;
}

interface TranslationAnswer {
  id?: string;
  events?: TranslationEvent[];
  next?: number;
  /** An older manager's whole translation. */
  text?: string;
}

/** Where a translation is. */
export type TranslationPhase = "idle" | "starting" | "streaming" | "done" | "failed" | "stopped";

/** The longest Retry-After of a busy translation model a translation waits out before asking once more (#20110). */
export const BUSY_RETRY_MOST = 60;
/** Polls that may fail in a row (a dropped connection) before the translation fails. */
const POLL_RETRIES = 3;

/** A placeholder in the Bilingual reply for a block's translation (ReplyTranslationView rehypeSlots). Private-use
 *  characters other than those ui/Markdown.tsx normalizeMath holds text with. */
export const SLOT_OPEN = "";
export const SLOT_CLOSE = "";
export const SLOT = /([^]{1,12})/g;

type Listener = () => void;

/**
 * One reply's translation into one language. Its fields change as events come; `version` counts the changes, so a
 * view reads it with useSyncExternalStore.
 */
export class ReplyTranslationEntry {
  phase: TranslationPhase = "idle";
  /** The hub's blocks; null before the start, and for an older manager's whole translation. */
  blocks: TranslationBlock[] | null = null;
  suffix = "";
  /** An older manager's whole translation (no blocks). */
  whole?: string;
  readonly texts = new Map<string, string>();
  readonly ended = new Set<string>();
  readonly kept = new Set<string>();
  error?: string;
  notice?: string;
  version = 0;
  /** Shown on screen (the button pressed), and how. */
  shown = false;
  mode: ReplyTranslationMode = "bilingual";
  private everShown = false;
  private readonly listeners = new Set<Listener>();
  private views = 0;
  private stopping?: ReturnType<typeof setTimeout>;
  private run?: { abort: AbortController; id?: string };
  private busyRetried = false;
  private goneRetried = false;

  constructor(
    readonly text: string,
    readonly target: string,
    readonly manager: string,
    readonly owner: string,
  ) {}

  subscribe = (l: Listener) => {
    this.listeners.add(l);
    return () => { this.listeners.delete(l); };
  };

  /** Tells the views something changed. */
  changed() {
    this.version++;
    this.listeners.forEach((l) => l());
  }

  /** Running on the hub, or about to. */
  get running(): boolean {
    return this.phase === "starting" || this.phase === "streaming";
  }

  /** On screen: shown, unless it failed before anything came. */
  get visible(): boolean {
    return this.shown && !(this.phase === "failed" && !this.hasText);
  }

  /** The translation shows in place of the reply (Translation only, an older manager's whole one, a reply whose
   *  Markdown did not take the slots), rather than under its blocks. */
  get inPlace(): boolean {
    if (!this.visible || (this.blocks === null && this.whole === undefined)) return false;
    return this.whole !== undefined || this.mode === "translation" || this.unplaced || !layoutMatches(this);
  }

  /** Bilingual's text for the reply's Markdown (ui/markdown-context.ts MarkdownOverride), while it shows that way; the same
   *  object every time, so the reply's Markdown parses it once. */
  get override(): BilingualOverride | null {
    if (!slotParts || !this.visible || this.inPlace || !this.blocks?.length) return null;
    return (this.bilingual ??= { source: this.text, text: bilingualText(this), rehype: slotParts.rehype, components: slotParts.components(this), key: `|translation:${this.target}` });
  }

  /** Slots the reply's Markdown drew for it (TranslationSlot counts itself in and out). */
  placed = 0;
  private unplaced = false;
  private bilingual?: BilingualOverride;

  /** The reply's Markdown drew no slot: it shows other text than the one translated, so the translation goes in place. */
  notPlaced() {
    if (this.unplaced) return;
    this.unplaced = true;
    this.changed();
  }

  /** The translation the reader can already see something of. */
  get hasText(): boolean {
    return this.whole !== undefined || this.texts.size > 0 || (this.blocks !== null && this.phase === "done");
  }

  /** What Copy copies while it shows (copiedText). */
  copied(): string {
    return copiedText(this);
  }

  setMode(mode: ReplyTranslationMode) {
    if (mode === this.mode) return;
    this.mode = mode;
    this.changed();
  }

  /** Show it: ask the hub when nothing is running or done yet. Shown the first time, it takes `mode` (the way it was
   *  left showing, lib/reply-translation-memory.ts), else the default way. */
  show(mode?: ReplyTranslationMode) {
    if (!this.everShown) this.mode = mode ?? defaultReplyMode();
    this.everShown = this.shown = true;
    this.error = undefined;
    if (this.phase !== "done" && !this.running) this.start();
    else this.changed();
  }

  /** Back to the original. A running translation stops: nobody is reading it. */
  hide() {
    this.shown = false;
    if (this.running) this.stop();
    else this.changed();
  }

  /** A view of this entry is on screen; the returned function says it went away. The last one going stops a running
   *  translation (a moment later, so a view drawn again at once, as React's development checks do, keeps it); asked
   *  again, it goes on from what the hub kept. */
  attach(): () => void {
    this.views++;
    this.clearStopping();
    let attached = true;
    return () => {
      if (!attached) return;
      attached = false;
      if (--this.views > 0 || !this.running) return;
      this.stopping = setTimeout(() => {
        this.stopping = undefined;
        if (this.views === 0 && this.running) this.stop();
      }, 0);
    };
  }

  /** Cancels the translation on the hub and stops asking. What came stays for the next start. */
  stop() {
    this.clearStopping();
    const run = this.run;
    this.run = undefined;
    if (run) {
      run.abort.abort();
      if (run.id) void cancelOnHub(run.id, this.manager);
    }
    this.dropPartial();
    if (this.running) this.phase = "stopped";
    this.notice = undefined;
    this.changed();
  }

  private clearStopping() {
    if (this.stopping) {
      clearTimeout(this.stopping);
      this.stopping = undefined;
    }
  }

  /** The page goes away: tell the hub, with keepalive, so it stops the model now rather than after its idle wait. */
  stopForPageExit() {
    if (this.run?.id) void cancelOnHub(this.run.id, this.manager, true);
  }

  /** A block's text the deltas brought, without its end: not shown once the translation stops or fails. */
  private dropPartial() {
    for (const id of [...this.texts.keys()]) if (!this.ended.has(id)) this.texts.delete(id);
  }

  private start(opts?: { busyRetried?: boolean; goneRetried?: boolean }) {
    this.clearStopping();
    this.run?.abort.abort();
    const run = { abort: new AbortController() } as { abort: AbortController; id?: string };
    this.run = run;
    this.phase = "starting";
    this.error = undefined;
    this.notice = undefined;
    this.busyRetried = opts?.busyRetried ?? false;
    this.goneRetried = opts?.goneRetried ?? false;
    this.changed();
    void this.drive(run);
  }

  private current(run: { abort: AbortController }) {
    return this.run === run && !run.abort.signal.aborted && credentialOwner() === this.owner;
  }

  private async drive(run: { abort: AbortController; id?: string }) {
    const headers = stampedHeaders(this.manager);
    const signal = run.abort.signal;
    try {
      // The start is not aborted: one stopped meanwhile is cancelled on the hub as soon as its id is known.
      let answer: TranslationAnswer = await api<TranslationAnswer>("/translate/message", {
        method: "POST", json: { text: this.text, target: this.target, stream: true }, headers,
      });
      if (!this.current(run)) {
        if (answer.id) void cancelOnHub(answer.id, this.manager);
        return;
      }
      if (!answer.id) { // an older manager: the whole translation at once
        if (!answer.text?.trim()) throw new Error(t("chat-messageactions.translation_failed"));
        this.whole = answer.text;
        this.finish(run, "done");
        return;
      }
      run.id = answer.id;
      let cursor = 0;
      let failures = 0;
      for (;;) {
        cursor = answer.next ?? cursor;
        const end = this.apply(answer.events ?? []);
        if (end) {
          if (end.type === "done") return this.finish(run, "done");
          return await this.failed(run, end);
        }
        try {
          answer = await api<TranslationAnswer>("/translate/message", { method: "POST", json: { id: run.id, after: cursor }, headers, signal });
          failures = 0;
        } catch (error) {
          if (!this.current(run)) return;
          if (error instanceof ApiError && error.code === "translation_gone" && !this.goneRetried) { // the hub let it go (or restarted)
            return this.restart(run, { busyRetried: this.busyRetried, goneRetried: true });
          }
          if (error instanceof ApiError || ++failures > POLL_RETRIES) throw error;
          await sleep(300 * failures, signal);
          answer = { events: [], next: cursor };
        }
        if (!this.current(run)) return;
      }
    } catch (error) {
      if (!this.current(run)) return;
      await this.failed(run, { type: "error", error: errorText(error), code: error instanceof ApiError ? error.code : undefined, retry_after: error instanceof ApiError ? error.retryAfter : undefined });
    }
  }

  /** Takes a poll's events; the last one when it ended the translation. */
  private apply(events: TranslationEvent[]): TranslationEvent | undefined {
    let end: TranslationEvent | undefined;
    for (const ev of events) {
      switch (ev.type) {
        case "start": {
          const nextBlocks = ev.blocks ?? [];
          const nextSuffix = ev.suffix ?? "";
          if (!sameLayout(this.blocks, this.suffix, nextBlocks, nextSuffix)) {
            this.bilingual = undefined;
            this.unplaced = false;
            const validIds = new Set(nextBlocks.map((b) => b.id));
            for (const id of [...this.texts.keys()]) if (!validIds.has(id)) this.texts.delete(id);
            for (const id of [...this.ended]) if (!validIds.has(id)) this.ended.delete(id);
            for (const id of [...this.kept]) if (!validIds.has(id)) this.kept.delete(id);
          }
          this.blocks = nextBlocks;
          this.suffix = nextSuffix;
          this.phase = "streaming";
          break;
        }
        case "delta":
          if (ev.id && !this.ended.has(ev.id)) this.texts.set(ev.id, (this.texts.get(ev.id) ?? "") + (ev.text ?? ""));
          this.notice = undefined;
          break;
        case "end":
          if (!ev.id) break;
          this.ended.add(ev.id);
          if (ev.kept) {
            this.kept.add(ev.id);
            this.texts.delete(ev.id);
          } else {
            this.kept.delete(ev.id);
            this.texts.set(ev.id, ev.text ?? "");
          }
          this.notice = undefined;
          break;
        case "wait":
          this.notice = ev.error;
          break;
        case "done":
        case "error":
          end = ev;
      }
    }
    if (events.length) this.changed();
    return end;
  }

  private finish(run: { abort: AbortController }, phase: TranslationPhase) {
    if (this.run === run) this.run = undefined;
    this.phase = phase;
    this.notice = undefined;
    this.changed();
  }

  /** A failure: a busy model is waited out once (Retry-After, at most BUSY_RETRY_MOST seconds), the hub's words
   *  shown meanwhile; anything else ends the translation with its words, what came kept for an explicit retry. */
  private async failed(run: { abort: AbortController; id?: string }, ev: TranslationEvent) {
    if (ev.code === "cancelled") {
      if (this.run === run) {
        this.run = undefined;
        this.dropPartial();
        if (this.running) this.phase = "stopped";
        this.notice = undefined;
        this.changed();
      }
      return;
    }
    this.dropPartial();
    const wait = ev.code === "model_busy" ? ev.retry_after : undefined;
    if (wait !== undefined && Number.isFinite(wait) && wait >= 0 && wait <= BUSY_RETRY_MOST && !this.busyRetried) {
      this.busyRetried = true;
      this.notice = ev.error;
      this.phase = "starting";
      this.changed();
      if (!(await sleep(wait * 1000, run.abort.signal)) || !this.current(run)) return;
      return this.restart(run, { busyRetried: true, goneRetried: this.goneRetried });
    }
    if (this.run === run) this.run = undefined;
    this.phase = "failed";
    this.notice = undefined;
    this.error = ev.error || t("chat-messageactions.translation_failed");
    this.changed();
  }

  /** Asks again in the same run: the hub sends at once what it translated before. */
  private restart(run: { abort: AbortController; id?: string }, opts?: { busyRetried?: boolean; goneRetried?: boolean }) {
    if (!this.current(run)) return;
    this.start(opts);
  }
}

function sameLayout(a: TranslationBlock[] | null, aSuffix: string, b: TranslationBlock[], bSuffix: string): boolean {
  if (!a || aSuffix !== bSuffix || a.length !== b.length) return false;
  return a.every((x, i) => x.id === b[i].id && x.kind === b[i].kind && x.prefix === b[i].prefix && x.source === b[i].source && x.cont === b[i].cont);
}

function sleep(ms: number, signal: AbortSignal): Promise<boolean> {
  return new Promise((done) => {
    if (signal.aborted) return done(false);
    const onAbort = () => { clearTimeout(timer); done(false); };
    const timer = setTimeout(() => { signal.removeEventListener("abort", onAbort); done(true); }, ms);
    signal.addEventListener("abort", onAbort, { once: true });
  });
}

/** Tells the hub to stop a translation; a page going away sends it with keepalive. */
function cancelOnHub(id: string, manager: string, keepalive = false): Promise<unknown> {
  return api("/translate/message", { method: "POST", json: { id, cancel: true }, headers: stampedHeaders(manager), keepalive }).catch(() => undefined);
}

/** What the reply's Markdown draws Bilingual with (ui/markdown-context.ts MarkdownOverride). */
export interface BilingualOverride {
  source: string;
  text: string;
  rehype: PluggableList;
  components: Components;
  key: string;
}

/** The slots' rehype plugin and components, from the translation's views (ReplyTranslationView.tsx) once they load:
 *  this module draws nothing itself. */
let slotParts: { rehype: PluggableList; components: (entry: ReplyTranslationEntry) => Components } | undefined;

export function installSlots(parts: NonNullable<typeof slotParts>) {
  if (slotParts) return;
  slotParts = parts;
  entries.forEach((e) => e.visible && e.changed());
}

// ── the cache ────────────────────────────────────────────

const entries = new Map<string, ReplyTranslationEntry>();
const KEPT = 200;
let watching = false;

/** The entry of a reply's translation (made, not started, when there is none). */
export function replyTranslationEntry(text: string, target: string, manager: string): ReplyTranslationEntry {
  if (!watching) {
    watching = true;
    onCredentialChange(() => {
      entries.forEach((e) => e.stop());
      entries.clear();
    });
    if (typeof window !== "undefined") {
      // A closed tab cannot poll: tell the hub now rather than after its idle wait.
      window.addEventListener("pagehide", () => entries.forEach((e) => e.running && e.stopForPageExit()));
    }
  }
  const owner = credentialOwner();
  const key = JSON.stringify([owner, manager, target, text]);
  let entry = entries.get(key);
  if (entry) {
    entries.delete(key); // read now: the last to go
  } else {
    entry = new ReplyTranslationEntry(text, target, manager, owner);
  }
  entries.set(key, entry);
  for (const [k, old] of entries) {
    if (entries.size <= KEPT) break;
    if (old.running) continue;
    entries.delete(k);
  }
  return entry;
}

/** Tests only. */
export function resetReplyTranslationsForTests() {
  entries.forEach((e) => e.stop());
  entries.clear();
}

// ── the reply, put together ─────────────────────────────

/** A block's translation in place of its source: its later lines continue the block's quote or list item. */
function inPlace(block: TranslationBlock, text: string): string {
  return block.cont ? text.replaceAll("\n", `\n${block.cont}`) : text;
}

/** The blocks put back together give the reply exactly (the hub's promise); a layout that does not is not used. */
export function layoutMatches(entry: ReplyTranslationEntry): boolean {
  if (!entry.blocks) return false;
  return entry.blocks.map((b) => b.prefix + b.source).join("") + entry.suffix === entry.text;
}

/** Bilingual: the original with a placeholder at the end of each block, where its translation goes. */
export function bilingualText(entry: ReplyTranslationEntry): string {
  if (!entry.blocks) return entry.text;
  // A space first: a bare web address at a block's end would otherwise take the placeholder into its link.
  return entry.blocks.map((b) => `${b.prefix}${b.source} ${SLOT_OPEN}${b.id}${SLOT_CLOSE}`).join("") + entry.suffix;
}

/**
 * Translation only: the reply with each block's translation in place of its source. While it streams, it grows as a
 * streamed reply does: the blocks in order up to the first not translated yet (with what came of it); done or
 * failed, a block without a translation keeps its source.
 */
export function translatedText(entry: ReplyTranslationEntry): string {
  if (entry.whole !== undefined) return entry.whole;
  if (!entry.blocks) return "";
  const settled = !entry.running;
  let out = "";
  for (const b of entry.blocks) {
    const text = entry.texts.get(b.id);
    if (entry.ended.has(b.id)) {
      out += b.prefix + (entry.kept.has(b.id) || !text ? b.source : inPlace(b, text));
      continue;
    }
    if (settled) {
      out += b.prefix + b.source;
      continue;
    }
    if (text) out += b.prefix + inPlace(b, text);
    return out;
  }
  return out + entry.suffix;
}

/** What Copy copies while the translation shows: Translation only's reply, or Bilingual's original with each
 *  translation after its block (in a table cell after a line break, so the row stays one line). */
export function copiedText(entry: ReplyTranslationEntry): string {
  if (entry.whole !== undefined || entry.mode === "translation") return translatedText(entry);
  if (!entry.blocks) return entry.text;
  let out = "";
  for (const b of entry.blocks) {
    out += b.prefix + b.source;
    const text = entry.ended.has(b.id) && !entry.kept.has(b.id) ? entry.texts.get(b.id) : undefined;
    if (text) out += b.kind === "cell" ? `<br>${text}` : `\n${b.cont ?? ""}${inPlace(b, text)}`;
  }
  return out + entry.suffix;
}
