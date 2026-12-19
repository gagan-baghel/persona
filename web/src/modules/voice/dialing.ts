// A call pressed where there is no conversation yet (docs/assistant/voice.md 6.14, docs/web/web.md "Voice chat"): the
// new-conversation page, and the main page before there is a main conversation. The press makes the call's audio (a
// browser starts audio only from a gesture), the page opens the conversation (core `starter.trailingAction` `open`) and
// moves to it, and the conversation's page starts the call with that audio once it can (lib/voice-request.ts, taken in
// chat/VoiceParts.tsx). The request is made when the conversation is open, for DIALING_TAKE_MS from then: however long
// opening it took, the conversation's page gets its full time. "Calling…" shows from the press: on the
// new-conversation page while the conversation opens, then over the conversation's composer until its call starts, and
// in the shell's live strip while no page shows it (the user went elsewhere). One at a time: a new press, Cancel, a
// refused start, a page that cannot call or the time running out ends the one before, its audio closed and its request
// taken back; Cancel while the conversation is still being opened shows "Hanging up…" until that start is over.
import { useEffect, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { requestVoiceCall, takeVoiceCall } from "../../lib/voice-request";
import { toast } from "../../ui/atoms";
import { closeContexts, openContexts, type VoiceContexts } from "./audio-contexts";
import { DEFAULT_OUTPUT_RATE } from "./wire";

/** How long the conversation's page has to start the call once the conversation is open: more than a hand-off's usual
 *  20 s (lib/voice-request.ts), since that page still has to read the new conversation's row. */
export const DIALING_TAKE_MS = 30_000;

/** A call on its way to a conversation being opened for it. */
export interface Dialing {
  /** The press it came from: the same through its states. */
  id: number;
  /** Who it calls, in words. */
  label: string;
  /** The conversation, once it is open (the page has moved to it). */
  mid?: string;
  sid?: string;
  /** When it was pressed (ms). */
  since: number;
  /** Hung up while its conversation was still being opened: it shows as hanging up until that start is over (the
   *  hub may still open the conversation; the page's box waits for it too). */
  ending?: boolean;
}

let dialing: Dialing | null = null;
/** The press's audio, until the conversation's page takes it or the call goes. */
let audio: VoiceContexts | null = null;
let timer: ReturnType<typeof setTimeout> | undefined;
let presses = 0;
/** How many pages draw the call on its way now (VoiceDialing): with none, the shell's live strip does. */
let shown = 0;
const listeners = new Set<() => void>();

function emit() {
  listeners.forEach((l) => l());
}

function set(next: Dialing | null) {
  clearTimeout(timer);
  dialing = next;
  emit();
}

function closeAudio() {
  if (audio) closeContexts(audio);
  audio = null;
}

const current = (id: number) => dialing?.id === id;

/** Starts a call to a conversation `open` makes, inside the click: its audio now, Calling… until its page takes it. A
 *  call still on its way ends first. */
export function dial(label: string, open: (wanted: () => boolean) => Promise<{ machine_id: string; session_id: string } | null>, contexts = () => openContexts(DEFAULT_OUTPUT_RATE)): Dialing {
  hangUp();
  const d: Dialing = { id: ++presses, label, since: Date.now() };
  audio = contexts();
  set(d);
  const done = () => {
    if (!current(d.id)) return;
    closeAudio();
    set(null);
  };
  open(() => current(d.id) && !dialing!.ending).then((c) => (c && current(d.id) && !dialing!.ending ? opened(c.machine_id, c.session_id) : done()), done);
  return d;
}

function opened(mid: string, sid: string) {
  const next = { ...dialing!, mid, sid };
  set(next);
  requestVoiceCall(mid, sid, DIALING_TAKE_MS);
  // its page never took it (it could not call there after all): say so rather than let it fade away
  timer = setTimeout(() => {
    if (!current(next.id)) return;
    hangUp(next);
    toast(t("voice.dialing_failed"), "error");
  }, DIALING_TAKE_MS);
}

/** Ends the call on its way (Cancel, a page that cannot take it, a new press): its audio is closed and its request
 *  taken back, so its page does not start it later. One whose conversation is still being opened shows as hanging up
 *  until that start is over. */
export function hangUp(d: Dialing | null = dialing): void {
  if (!d || !dialing || !current(d.id) || dialing.ending) return;
  closeAudio();
  if (dialing.sid) {
    takeVoiceCall(dialing.mid!, dialing.sid);
    set(null);
  } else set({ ...dialing, ending: true });
}

/** The page of conversation mid/sid starts its call: the audio the press made, which the call owns from now on
 *  (undefined when no call was pressed for it). */
export function takeDialing(mid: string, sid: string): VoiceContexts | undefined {
  const d = dialing;
  if (!d || d.mid !== mid || d.sid !== sid) return undefined;
  const taken = audio ?? undefined;
  audio = null;
  set(null);
  return taken;
}

function subscribe(l: () => void) {
  listeners.add(l);
  return () => void listeners.delete(l);
}

/** The call on its way that this page shows: the new-conversation page's (no `sid`) while its conversation opens, or
 *  conversation mid/sid's until its call starts. */
export function useDialing(mid?: string, sid?: string): Dialing | null {
  const get = () => (dialing && (sid ? dialing.mid === mid && dialing.sid === sid : !dialing.sid) ? dialing : null);
  return useSyncExternalStore(subscribe, get, get);
}

/** A page draws the call on its way (VoiceDialing): the shell's live strip leaves it to the page meanwhile. */
export function useShowsDialing(): void {
  useEffect(() => {
    shown++;
    emit();
    return () => {
      shown--;
      emit();
    };
  }, []);
}

/** The call on its way when no page draws it (the user went elsewhere while its conversation opens): the shell's live
 *  strip shows it, with Cancel. */
export function useDialingAway(): Dialing | null {
  const get = () => (dialing && !shown ? dialing : null);
  return useSyncExternalStore(subscribe, get, get);
}
