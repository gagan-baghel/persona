// Attention signals of the web client (#2332): what the first screen reads. The tab title and the favicon's badge
// (lib/attention-signals.ts draws them), whether a session waits only on held cards (the sidebar's count and the store's
// grading), a card's arrival key, and the alert-sound setting's value and subscription. lib/attention.ts re-exports this
// and adds the logic the attention-signals runtime and the settings pages call, which only lazy chunks load.
import { agentKey } from "./pins";
import { homeKey } from "./folded-rows";
import { isDelegating } from "./delegate-reads";
import { supervisorHeld } from "./supervisor-held";
import type { Interaction, Session } from "./types";

const SITE = "Persona";

/** The tab title: the page's label, `(N) ` in front while N sessions need you, and before all of it what is live
 *  (`lead`: a voice call's "● On call 03:12", #20700). */
export function tabTitle(label: string, needs: number, lead = ""): string {
  const page = !label || label === SITE ? SITE : `${label} · ${SITE}`;
  const title = needs > 0 ? `(${needs}) ${page}` : page;
  return lead ? `${lead} · ${title}` : title;
}

/** A page about one computer names it in the tab title too (#34991): "Main · Studio Desktop", so the tabs of several
 *  computers (and their live screens, modules/screen-share/title.ts) can be told apart. The label alone when the
 *  computer's name is not known yet, or is the label itself. */
export function onMachineTitle(label: string, machine: string): string {
  return !machine || machine === label ? label : `${label} · ${machine}`;
}

/** What the favicon's badge says: the count up to 9, "9+" beyond (it is drawn in 16–32 px); nothing for 0. */
export function badgeText(needs: number): string {
  if (needs <= 0) return "";
  return needs > 9 ? "9+" : String(needs);
}

/** Whether an urgency level is held back (non-interrupting) while hub push grading is on. */
export function isHeldLevel(level: string | undefined): boolean {
  return level === "P1" || level === "P2";
}

/** Whether a "Needs you" session waits only on held (P1/P2) non-delegating cards. A card the assistant is still looking
 *  at, or one a task's supervisor holds (lib/supervisor-held.ts), is not the user's yet and is passed over. */
export function heldOnlyNeeds(s: Pick<Session, "machine_id" | "session_id">, interactions: readonly Interaction[]): boolean {
  const key = agentKey(s);
  let sawHeld = false;
  for (const ix of interactions) {
    if (notYetTheUsers(ix) || homeKey(ix) !== key) continue;
    if (!isHeldLevel(ix.push_level)) return false;
    sawHeld = true;
  }
  return sawHeld;
}

/** A card nothing is pushed for yet: a question the assistant is still looking at (#544), or a card a task's supervisor
 *  holds until it passes it up (supervisorHeld). */
export function notYetTheUsers(ix: Interaction): boolean {
  return isDelegating(ix) || supervisorHeld(ix);
}

/** One pending arrival's identity; a timestamp-less legacy card retains its ID-only key. */
export function cardArrivalKey(ix: Pick<Interaction, "id" | "created_at">): string {
  return ix.created_at ? `${ix.id}\n${ix.created_at}` : ix.id;
}

// ── "Alert sound" setting (Settings › Notifications), kept in this browser, off by default ──────────────

export const KEY = "persona.attentionSound";
export const listeners = new Set<() => void>();

export function attentionSoundEnabled(): boolean {
  try {
    return localStorage.getItem(KEY) === "1";
  } catch {
    return false;
  }
}

/** Calls `l` when the setting changes here or in another tab; returns the unsubscribe. */
export function onAttentionSoundChange(l: () => void): () => void {
  listeners.add(l);
  window.addEventListener("storage", l);
  return () => {
    listeners.delete(l);
    window.removeEventListener("storage", l);
  };
}
