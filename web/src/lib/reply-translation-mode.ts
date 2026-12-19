// How a reply's translation shows by default (#20453): Settings › Translation and the menu beside Translate set it,
// lib/reply-translation-stream.ts reads it. Kept in this browser like the other translation settings (lib/translate.ts),
// and apart from the translation code so the settings page does not load it.

/** How a translation shows: under each block of the original, or in place of the original. */
export type ReplyTranslationMode = "bilingual" | "translation";

export const MODE_KEY = "translate.replyMode";

/** The default way a translation shows (Settings › Translation), kept in this browser. */
export function defaultReplyMode(): ReplyTranslationMode {
  try {
    return localStorage.getItem(MODE_KEY) === "translation" ? "translation" : "bilingual";
  } catch {
    return "bilingual";
  }
}

export function setDefaultReplyMode(mode: ReplyTranslationMode) {
  try {
    localStorage.setItem(MODE_KEY, mode);
  } catch {
    // not kept: this page still uses it
  }
}
