import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { currentLanguage, t } from "../i18n";
import { credentialOwner, errorText } from "./api";
import { shownManager, useLinkManager } from "./manager-choice";
import { keepTranslation, keptTranslation } from "./reply-translation-memory";
import type { ReplyTranslationMode } from "./reply-translation-mode";
import type { BilingualOverride, ReplyTranslationEntry } from "./reply-translation-stream";

export interface ReplyTranslation {
  /** The translation is on screen (the button is pressed). */
  shown: boolean;
  /** Loading what translating needs, or asking the hub: the button waits. */
  pending: boolean;
  /** The blocks are coming: the button stops it. */
  streaming: boolean;
  error?: string;
  /** The hub's words while its translation model is busy (#20110). */
  notice?: string;
  label: string;
  toggle: () => void;
  /** The translation's state (lib/reply-translation-stream.ts), once it was asked for: what ReplyTranslationView draws. */
  entry?: ReplyTranslationEntry;
  /** What Copy copies while the translation shows. */
  copy?: () => string;
  /** Shown in place of the reply (ReplyTranslationView), rather than under its blocks through `override`. */
  inPlace: boolean;
  /** Bilingual's text for the reply's Markdown (ui/markdown-context.ts MarkdownOverride), null otherwise. */
  override: BilingualOverride | null;
}

/** A paged reply's stable identity and the loader that returns its complete, not merely visible, words. */
export interface ReplyTranslationSource {
  key: string;
  load: () => Promise<string>;
}

const quiet = () => () => {};

/** Whether a reply gets the Translate button: unless the hub said it is already in the interface language
 *  (Item.text_lang, #21695; spec/fixtures/reply-language). An older hub, or a reply it could not tell, keeps it. */
export function offersTranslation(textLang: string | undefined, target: string = currentLanguage()): boolean {
  const family = (code: string) => code.split("-")[0].toLowerCase();
  return !textLang || family(textLang) !== family(target);
}

// The translations this page drew for remembered replies, by the hook's key: a reply drawn again (its chat opened again,
// scrolled back into view) takes its translation at once, as it was left; lib/reply-translation-memory.ts keeps which
// replies were left showing past the page.
const drawn = new Map<string, ReplyTranslationEntry>();
const DRAWN = 200;

function keepDrawn(key: string, entry: ReplyTranslationEntry) {
  drawn.delete(key);
  drawn.set(key, entry);
  if (drawn.size > DRAWN) drawn.delete(drawn.keys().next().value!);
}

/** `id`: the reply as lib/reply-translation-memory.ts keeps it (replyTranslationId); a translation left showing shows
 *  again when the reply is drawn again, and Show original forgets it. Without one nothing is remembered. */
export function useReplyTranslation(text: string, source?: ReplyTranslationSource, id?: string): ReplyTranslation {
  const manager = useLinkManager() ?? shownManager();
  const target = currentLanguage();
  const owner = typeof window === "undefined" ? "" : credentialOwner();
  const key = JSON.stringify([owner, manager, target, source ? [source.key] : text]);
  const current = useRef(key);
  current.current = key;
  const mounted = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  // Before the hub is asked: loading the translation code or a paged reply's whole text, or that failing.
  // A remembered reply drawn again starts with the translation this page drew for it (kept while it shows).
  const [state, setState] = useState<{ key: string; entry?: ReplyTranslationEntry; loading?: boolean; error?: string } | undefined>(() => {
    const entry = id ? drawn.get(key) : undefined;
    return entry && { key, entry };
  });
  const again = id ? drawn.get(key) : undefined;
  const value = state?.key === key ? state : again && { key, entry: again };
  const entry = value?.entry;
  const version = () => entry?.version ?? 0;
  useSyncExternalStore(entry?.subscribe ?? quiet, version, version);
  // Leaving the reply (or its language, or its text) stops a translation still running.
  useEffect(() => entry?.attach(), [entry]);
  // Drawn again after that stopped it: it goes on from what the hub kept.
  useEffect(() => {
    if (entry?.shown && entry.phase === "stopped") entry.show();
  }, [entry]);
  const phase = entry?.shown ? entry.phase : undefined;
  const streaming = phase === "streaming";
  const pending = Boolean(value?.loading) || phase === "starting";
  const shown = Boolean(phase && phase !== "starting" && (phase !== "failed" || entry!.hasText));
  // What the reader left it at: shown (and how) or the original.
  const on = entry?.shown;
  const mode = entry?.mode;
  useEffect(() => {
    if (id && entry) keepTranslation(id, target, on ? mode! : null);
  }, [id, target, entry, on, mode]);
  const start = (keptMode?: ReplyTranslationMode) => {
    setState({ key, loading: true });
    const active = () => mounted.current && current.current === key && credentialOwner() === owner;
    void import("./reply-translation-stream")
      .then(async ({ replyTranslationEntry }) => {
        if (!active()) return;
        const whole = source ? await source.load() : text;
        if (!active()) return;
        const next = replyTranslationEntry(whole, target, manager);
        next.show(keptMode);
        if (id) keepDrawn(key, next);
        setState({ key, entry: next });
      })
      .catch((error: unknown) => {
        if (active()) setState({ key, error: errorText(error) });
      });
  };
  // A reply left showing its translation that this page has none for (a reload, another tab): asked for again, the hub
  // sends what it translated before.
  const kept = id && !value ? keptTranslation(id, target) : undefined;
  useEffect(() => {
    if (kept) start(kept);
    // Once per reply and language: `start` is this render's.
  }, [key, kept]);
  return {
    entry,
    copy: entry && (() => entry.copied()),
    inPlace: Boolean(entry?.inPlace),
    override: entry?.override ?? null,
    shown,
    pending,
    streaming,
    error: value?.error ?? (phase === "failed" ? entry!.error : undefined),
    notice: entry?.notice,
    label: t(pending ? "chat-messageactions.translating" : streaming ? "chat-messageactions.stop_translating" : shown ? "chat-messageactions.show_original" : "chat-messageactions.translate"),
    toggle: () => {
      if (pending) return;
      if (entry) {
        if (shown) entry.hide();
        else entry.show();
        return;
      }
      start();
    },
  };
}
