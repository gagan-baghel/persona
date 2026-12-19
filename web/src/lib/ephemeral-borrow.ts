// A one-time, read-only borrow of a private space (#29609, server/internal/assistant/spaceborrow): conversation_read
// returns the borrowed transcript wrapped in the envelope server/internal/prompts/assistant/space_borrow_result.md
// writes. The chat draws it as a privacy note and the transcript, never as the raw tag. Strict: only a whole result
// that is exactly one envelope, with the server's own attributes in the server's order and bounds, is recognized;
// anything else (a partial tag, a second closing tag, the tag quoted in other text) stays verbatim.
import { readPersonaToolCall } from "./persona-tool-call";
import type { Item } from "./types";

export interface EphemeralBorrow {
  id: string;
  space: string;
  turns: number;
  /** The borrowed transcript, without the envelope and without the note written for the model. */
  body: string;
  /** The result was cut by the hub and its closing tag is not in this text yet. */
  partial: boolean;
}

// borrow.go: newID is 6 random bytes in hex, MaxTurns is 6, and a space matches ^[a-z0-9][a-z0-9_-]{0,63}$.
const OPEN_RE =
  /^<persona-ephemeral-borrow id="([0-9a-f]{12})" space="([a-z0-9][a-z0-9_-]{0,63})" turns="([1-6])" read_only="true" no_memory="true" no_kb="true" no_search="true">\n/;
const CLOSE = "</persona-ephemeral-borrow>";
// Envelope breaks every closing tag inside the body this way so it cannot end the envelope early.
const BROKEN_CLOSE = "</persona-ephemeral-borrow_>";
const PREFIX = "<persona-ephemeral-borrow";

/** The note the server writes for the model before the transcript (space_borrow_result.md), and the blank line after. */
const modelNote = (space: string) =>
  `One-time, read-only view of the user's ${space} space, which they confirmed on the phone for this answer only. ` +
  "Use it to answer this turn; do not save it to memory or the knowledge base, do not hand it to another conversation, " +
  "Agent or person, and do not quote it later unless the user asks again.\n\n";

/** Cheap test before parsing: a result that cannot be an envelope. */
export function mayBeEphemeralBorrow(text: string | undefined): boolean {
  return Boolean(text) && text!.trimStart().startsWith(PREFIX);
}

/** Cheap test for a step: Persona's own conversation_read (directly or through persona_call) whose result may be an
 *  envelope. Another server's tool of the same name is not Persona's and never reads as a borrow. */
export function readsBorrow(use: Item, result: Item | undefined): boolean {
  return mayBeEphemeralBorrow(result?.text) && readPersonaToolCall(use).bareName === "conversation_read";
}

/** The borrow a conversation_read result carries, or null when the text is not exactly one envelope. `clipped`: the
 *  hub cut the result (`full_size`), so a missing closing tag is expected and the head alone is accepted. */
export function parseEphemeralBorrow(text: string | undefined, opts?: { clipped?: boolean }): EphemeralBorrow | null {
  if (!mayBeEphemeralBorrow(text)) return null;
  const whole = text!.trimStart();
  const open = OPEN_RE.exec(whole);
  if (!open) return null;
  let inner = whole.slice(open[0].length);
  const close = inner.indexOf(CLOSE);
  let partial = false;
  if (close < 0) {
    if (!opts?.clipped) return null;
    partial = true;
  } else {
    // a second closing tag, or text after the first, is not the server's envelope
    if (inner.slice(close + CLOSE.length).trim() !== "") return null;
    inner = inner.slice(0, close);
  }
  const [, id, space, turns] = open;
  const body = withoutModelNote(inner, space, partial).replace(/\n$/, "").split(BROKEN_CLOSE).join(CLOSE);
  return { id, space, turns: Number(turns), body, partial };
}

/** The envelope's first paragraph tells the model how to treat the read; the chat says it in the reader's words. Only
 *  the server's exact note is dropped; in a cut result, a head that stops inside the note drops what it holds of it. */
function withoutModelNote(inner: string, space: string, partial: boolean): string {
  const note = modelNote(space);
  if (inner.startsWith(note)) return inner.slice(note.length);
  if (partial && note.startsWith(inner)) return "";
  return inner;
}
