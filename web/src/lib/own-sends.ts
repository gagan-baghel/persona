// What this tab sent, by client_msg_id, so a message Claude Code took back before answering it (Item.withdrawn, #24231,
// docs/protocol/protocol.md "Withdrawn messages") goes back into the composer of the tab that sent it, and of no other.
// The pending bubble, the outbox and the send feedback all let go of a message once the transcript has it, which comes
// before the withdrawal, so this keeps the last few sends on its own.
//
// - The words (and how many pictures went with them) are kept in sessionStorage: this tab's own, still there after a
//   reload of it, never seen by another tab of the browser, which only stops drawing the message, as another device does.
// - The pictures stay in this page's memory (a reload rebuilds them from the withdrawn items: queue-restore.ts).
// - Which messages were put back is kept in localStorage, shared by every tab, so neither a reload nor a duplicated tab
//   (it copies sessionStorage) puts the same message back twice.
// Nothing here is read at import (docs/lessons/web.md, "Importing the store must not read storage").
import { isUserInput } from "./turns";
import type { Item } from "./types";

export interface OwnPicture {
  mime: string;
  data: string; // base64
}

/** One message this tab sent. */
export interface OwnSend {
  /** Its client_msg_id. */
  id: string;
  /** What the composer sent, contexts, files and inline references included (Composer's Outgoing.text). */
  text: string;
  /** How many pictures went with it. */
  images: number;
  at: number;
  /** The pictures themselves, while the page that sent them lives. */
  pictures?: OwnPicture[];
}

const SENDS = "persona.ownSends";
const RESTORED = "persona.ownSendsRestored";
/** Sends kept, across this tab's chats: only a chat's newest message can come back, so a few per chat would do, and
 *  every send rewrites the list. */
const MAX_SENDS = 30;
/** Messages remembered as put back, across the browser's tabs. */
const MAX_RESTORED = 200;
/** Sends whose pictures stay in memory. */
const MAX_PICTURES = 10;

type Kept = Omit<OwnSend, "pictures"> & { chat: string };

let memory: Kept[] | undefined;
const pictures = new Map<string, OwnPicture[]>();
const pictureKey = (chat: string, id: string) => `${chat}\n${id}`;

function readList<T>(store: () => Storage, key: string): T[] {
  try {
    const v: unknown = JSON.parse(store().getItem(key) ?? "[]");
    return Array.isArray(v) ? (v as T[]) : [];
  } catch {
    return []; // storage refused or an unreadable value: nothing kept
  }
}

function writeList(store: () => Storage, key: string, list: unknown[]) {
  try {
    store().setItem(key, JSON.stringify(list));
  } catch {
    // storage full or refused: this page's memory still has it
  }
}

const session = () => sessionStorage;
const local = () => localStorage;

function sends(): Kept[] {
  return (memory ??= readList<Kept>(session, SENDS).filter((s) => s && typeof s.id === "string" && typeof s.chat === "string" && typeof s.text === "string"));
}

/** Notes a message this tab is sending to `chat` (`mid/sid`). */
export function noteOwnSend(chat: string, id: string, out: { text: string; images: readonly OwnPicture[] }, at = Date.now()) {
  const next = [...sends().filter((s) => !(s.chat === chat && s.id === id)), { chat, id, text: out.text, images: out.images.length, at }].slice(-MAX_SENDS);
  memory = next;
  writeList(session, SENDS, next);
  const key = pictureKey(chat, id);
  pictures.delete(key);
  if (!out.images.length) return;
  pictures.set(key, out.images.map(({ mime, data }) => ({ mime, data })));
  while (pictures.size > MAX_PICTURES) pictures.delete(pictures.keys().next().value!);
}

/** The message this tab sent to `chat` under `id`; undefined when it is not one of this tab's (another tab's or device's,
 *  one typed at the computer, or this tab's storage was cleared). */
export function ownSend(chat: string, id: string): OwnSend | undefined {
  const s = sends().find((x) => x.chat === chat && x.id === id);
  if (!s) return undefined;
  const pics = pictures.get(pictureKey(chat, id));
  return { id: s.id, text: s.text, images: s.images, at: s.at, ...(pics ? { pictures: pics } : {}) };
}

const restoredKey = (chat: string, id: string) => `${chat}\n${id}`;

function wasRestored(chat: string, id: string): boolean {
  return readList<string>(local, RESTORED).includes(restoredKey(chat, id));
}

/** Claims putting `id` back into `chat`'s composer: true once, false when it already went back (in this tab or another). */
export function claimRestore(chat: string, id: string): boolean {
  const list = readList<string>(local, RESTORED);
  const key = restoredKey(chat, id);
  if (list.includes(key)) return false;
  writeList(local, RESTORED, [...list, key].slice(-MAX_RESTORED));
  return true;
}

/** A message of this tab's that Claude Code took back and the composer should get again (#24231). */
export interface Withdrawn {
  send: OwnSend;
  /** The message's items in the transcript: its words and its pictures. */
  items: Item[];
}

/**
 * The message `chat`'s composer should get back: the newest message of the owner's in `items`, when Claude Code took it
 * back (every item of it carries `withdrawn`), it is one of this tab's sends, and it has not gone back yet. A later
 * message, even one only queued, means it is not the newest any more, and nothing goes back; a background task's wake
 * line is no message of the owner's, and never touches Claude's input box.
 *
 * A withdrawn message with no client_msg_id (typed at the computer, or one the node could not tie to a send), or with
 * one this tab has no record of (another tab or device sent it, or this tab's storage was cleared), goes back nowhere:
 * its words are still in the terminal's input box, and two composers holding them could send them twice.
 */
export function withdrawnOwnSend(chat: string, items: readonly Item[]): Withdrawn | undefined {
  const last = items.findLast((it) => isUserInput(it) && !it.wake);
  if (!last?.withdrawn) return undefined;
  const line = last.id.split("#")[0];
  const message = items.filter((it) => it.withdrawn && it.id.split("#")[0] === line);
  const id = message.find((it) => it.client_msg_id)?.client_msg_id;
  if (!id) return undefined;
  const send = ownSend(chat, id);
  if (!send || wasRestored(chat, id)) return undefined;
  return { send, items: message };
}

/** A fresh page for the tests: this page's memory of its sends and pictures goes (storage is the test's to clear). */
export function resetOwnSendsForTests() {
  memory = undefined;
  pictures.clear();
}
