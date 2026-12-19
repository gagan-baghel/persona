// Which replies show their translation (docs/web/web.md "One-click translation"): a reply translated stays translated
// when its chat is opened again, when it scrolls back into view, and after a reload. Kept in this browser by the reply's
// id (its computer, conversation, item and source fingerprint), with the language it was translated into and how it
// showed; never its text: the translations stay in this page's memory (lib/reply-translation-stream.ts), and after a
// reload the hub sends again what it translated before. Bounded: the last KEPT replies, none older than KEPT_DAYS;
// forgotten on sign-out. A browser that cannot read or write it keeps it for this page only, with no error.
//
// Nothing is read before a reply asks: importing this module does not touch storage.
import { BASE } from "./base";
import type { ReplyTranslationMode } from "./reply-translation-mode";

/** How many replies are kept, and for how long. */
export const KEPT = 200;
export const KEPT_DAYS = 30;
const DAY = 86_400_000;

/** One per hub sub-path of this origin. */
export const STORE = BASE ? `persona.replyTranslations.${BASE}` : "persona.replyTranslations";

interface Kept {
  /** When it was turned on (or last drawn, at most once a day): the oldest go first. */
  at: number;
  /** The language it was translated into. */
  lang: string;
  mode: ReplyTranslationMode;
}

/** A reply as the memory keys it: an item id may name only a position, so its source fingerprint goes with it. */
export function replyTranslationId(mid: string, sid: string, item: string, fingerprint?: string): string {
  return JSON.stringify([mid, sid, item, fingerprint ?? ""]);
}

const valid = (e: unknown, now: number): e is Kept =>
  Boolean(e && typeof e === "object" && typeof (e as Kept).at === "number" && typeof (e as Kept).lang === "string" && now - (e as Kept).at < KEPT_DAYS * DAY);

// What was last read or written, by its text: another tab writing (or a test clearing the storage) is read again.
let text: string | null | undefined;
let kept: Record<string, Kept> = {};

function read(): Record<string, Kept> {
  let now: string | null;
  try {
    now = localStorage.getItem(STORE);
  } catch {
    return kept; // no storage: what this page kept
  }
  if (now === text) return kept;
  text = now;
  try {
    const v: unknown = JSON.parse(now ?? "null");
    kept = v && typeof v === "object" && !Array.isArray(v) ? (v as Record<string, Kept>) : {};
  } catch {
    kept = {};
  }
  return kept;
}

/** Writes what is kept, bounded; a browser that refuses (private mode, full) keeps it for this page. */
function write(next: Record<string, Kept>) {
  const now = Date.now();
  const live = Object.entries(next).filter(([, e]) => valid(e, now)).sort((a, b) => b[1].at - a[1].at).slice(0, KEPT);
  kept = Object.fromEntries(live);
  const out = live.length ? JSON.stringify(kept) : null;
  try {
    if (out === null) localStorage.removeItem(STORE);
    else localStorage.setItem(STORE, out);
    text = out;
  } catch {
    // not kept past this page
  }
}

/** How reply `id` showed its translation into `lang` when it was left showing; undefined when it was not. */
export function keptTranslation(id: string, lang: string): ReplyTranslationMode | undefined {
  const e = read()[id];
  if (!valid(e, Date.now()) || e.lang !== lang) return undefined;
  return e.mode === "translation" ? "translation" : "bilingual";
}

/** Keeps reply `id` showing its translation into `lang` in `mode`, or forgets it (null: Show original). */
export function keepTranslation(id: string, lang: string, mode: ReplyTranslationMode | null) {
  const m = read();
  const was = m[id];
  const now = Date.now();
  if (mode === null) {
    if (!was) return;
    const { [id]: _, ...rest } = m;
    write(rest);
    return;
  }
  if (valid(was, now) && was.lang === lang && was.mode === mode && now - was.at < DAY) return;
  write({ ...m, [id]: { at: now, lang, mode } });
}

/** Forgets every reply (signing out: they are of a hub this browser leaves). */
export function forgetTranslations() {
  write({});
}
