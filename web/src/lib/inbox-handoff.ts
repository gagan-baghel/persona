// Hand to AI from the Inbox's bar and rows (docs/assistant/inbox.md "Item actions"; the iPhone's InboxHandOffBar and
// InboxHandOffModel): which one-tap asks and Agents an item offers, and the hand-off held for a few seconds behind a
// toast with Undo and View before it goes. What is offered is the item's manager's (`handoff` on the item's page,
// #19151); an older hub sends none of it, and the page keeps this client's own asks and Agents.
import { useSyncExternalStore } from "react";
import { t } from "../i18n";
import { agentTarget, conversationTarget, resolveHandOff, storedConversationPath, type ResolvedHandOff } from "./handoff-memory";
import type { InboxHandoffConversation, InboxHandoffOffers } from "./inbox-offers-wire";
import type { OutboxImage } from "./outbox";

/** One one-tap ask: the chip's words and what goes after the item. */
export interface HandOffPreset {
  id: string;
  title: string;
  ask: string;
}

/** This client's asks, for a hub from before the manager sent them: the same three, in the manager's order, with the
 *  words Hand to AI's dialog has always sent (lib/inbox-page.ts HANDOFF_PRESETS). */
const OWN_PRESETS = [
  ["summarize", "lib-inbox-page.handoff_summarize"],
  ["background", "lib-inbox-page.handoff_research"],
  ["handle", "lib-inbox-page.handoff_handle"],
] as const;

/** The asks an item offers, in the order the bar draws them (the first is the default ask): its manager's, else this
 *  client's own words. */
export function handOffPresets(offers?: Pick<InboxHandoffOffers, "presets"> | null): HandOffPreset[] {
  const hub = Array.isArray(offers?.presets) ? offers.presets.filter((p) => p && typeof p.title === "string" && typeof p.ask === "string" && p.ask.trim()) : [];
  if (hub.length) return hub.map((p) => ({ id: String(p.id), title: p.title.trim() || p.ask, ask: p.ask }));
  return OWN_PRESETS.map(([id, ask]) => ({ id, title: t(`inbox-quick.preset_${id}`), ask: t(ask) }));
}

/** An Agent a hand-off can go to, as the bar's menu names it. */
export interface AgentChoice {
  machine_id: string;
  session_id: string;
  title: string;
  /** The computer's name. */
  machine: string;
}

export type ConversationChoice = Pick<InboxHandoffConversation, "machine_id" | "session_id" | "title">;

/** Where a hand-off goes. Existing destinations carry both parts of the session reference. */
export type HandOffTarget = { kind: "main" } | { kind: "new" } | ({ kind: "agent" } & AgentChoice) | ({ kind: "conversation" } & ConversationChoice);

export const sessionTargetPath = (a: Pick<AgentChoice, "machine_id" | "session_id">) => `${a.machine_id}/${a.session_id}`;

export function storedHandOffTarget(target: HandOffTarget): string {
  switch (target.kind) {
    case "agent": return agentTarget(target.machine_id, target.session_id);
    case "conversation": return conversationTarget(target.machine_id, target.session_id);
    default: return target.kind;
  }
}

/** How many Agents the menu shows before More…, and at most in all (the iPhone's). */
export const AGENTS_IN_MENU = 3;
export const AGENTS_LISTED = 12;

/**
 * The Agents the bar's menu offers: the manager's (its three newest, `targets`) and, under More…, the others this
 * client lists, only when the manager counts more (`more`). From an older hub: this client's own list, three, then the
 * rest under More…. `own`: this client's Agents that can take a hand-off, newest first.
 */
export function agentChoices(offers: Pick<InboxHandoffOffers, "targets" | "more"> | null | undefined, own: AgentChoice[]): { first: AgentChoice[]; more: AgentChoice[] } {
  if (!offers || !Array.isArray(offers.targets)) return { first: own.slice(0, AGENTS_IN_MENU), more: own.slice(AGENTS_IN_MENU, AGENTS_LISTED) };
  const first = offers.targets.map((a) => ({ machine_id: a.machine_id, session_id: a.session_id, title: a.title, machine: a.machine }));
  const taken = new Set(first.map(sessionTargetPath));
  const more = Number(offers.more) > 0 ? own.filter((a) => !taken.has(sessionTargetPath(a))).slice(0, AGENTS_LISTED - first.length) : [];
  return { first, more };
}

/** Conversation offers always come from this item's manager, including when the manager offers none. */
export function conversationChoices(offers?: InboxHandoffOffers): ConversationChoice[] {
  return (offers?.conversations ?? []).map(({ machine_id, session_id, title }) => ({ machine_id, session_id, title }));
}

/** Keep the current destination visible and leave room for the other target types. */
export function conversationChoicesInMenu(choices: ConversationChoice[], current: HandOffTarget): ConversationChoice[] {
  const first = choices.slice(0, 2);
  if (current.kind === "conversation" && !first.some((c) => sessionTargetPath(c) === sessionTargetPath(current))) {
    return [current, ...first.slice(0, 1)];
  }
  return first;
}

/** Where the bar starts: where this item's source went last time while that is still offered (marked Last time), the
 *  main chat with a word when that session is gone, else the main chat (#2121). */
export function startTarget(stored: string | null | undefined, agents: AgentChoice[], conversations: ConversationChoice[] = []): { target: HandOffTarget; resolved: ResolvedHandOff | null } {
  const agent = stored?.startsWith("agent:") ? agents.find((a) => agentTarget(a.machine_id, a.session_id) === stored) : undefined;
  const path = storedConversationPath(stored);
  const conversation = path ? conversations.find((c) => sessionTargetPath(c) === path) : undefined;
  const resolved = resolveHandOff(stored, () => Boolean(agent), () => Boolean(conversation));
  if (resolved?.target === "new") return { target: { kind: "new" }, resolved };
  if (agent) return { target: { ...agent, kind: "agent" }, resolved };
  if (conversation) return { target: { ...conversation, kind: "conversation" }, resolved };
  return { target: { kind: "main" }, resolved };
}

// ── the hand-off held behind a toast ──────────────────────

/** queued: waiting out the Undo window; sending; sent (with View, for a moment); failed (with Retry). */
export type HandOffPhase = "queued" | "sending" | "sent" | "failed";

/** One hand-off, as its toast shows it. */
export interface HandOffJob<I = unknown> {
  id: number;
  /** The item's key (itemKey): one waiting hand-off per item, as the iPhone's bar. */
  key: string;
  item: I;
  page?: I;
  target: HandOffTarget;
  /** What the toast names: the ask's chip, or the words typed. */
  label: string;
  ask: string;
  /** The ask's id when it was a chip: the words are the manager's at the time it goes. */
  preset?: string;
  /** Typed into the bar's field: Undo puts the words back there. */
  typed: boolean;
  /** Attached images sent with a typed hand-off. */
  images?: OutboxImage[];
  /** The dialog's explicit choice to file the item after delivery. */
  markDone?: boolean;
  phase: HandOffPhase;
  error?: string;
}

export interface HandOffQueueDeps<I> {
  /** Sends it; resolves once it went. A rejection is shown with Retry. */
  deliver: (job: HandOffJob<I>) => Promise<void>;
  /** Opens where it went (View). */
  open: (job: HandOffJob<I>) => void;
  /** Words for a failure. */
  describe?: (e: unknown) => string;
  /** The Undo window, and how long "Handed to …" stays. */
  windowMs?: number;
  sentMs?: number;
}

/** The Undo window: the iPhone's InboxHandOffModel.undoWindow. */
export const HANDOFF_UNDO_MS = 5000;

type Timer = { left: number; since: number; handle?: ReturnType<typeof setTimeout> };

/**
 * The hand-offs the toasts show (the iPhone's InboxHandOffModel, for every item at once). A queued one goes when its
 * window has run out, unless Undo came first; View sends it at once and opens where it went. Leaving the item does not
 * stop it. The pointer or the focus on its toast holds its time (the web's toast rule, #18014). Undo of a typed ask
 * puts the words back (`restore`); a failure stays with Retry until it is closed.
 */
export class HandOffQueue<I = unknown> {
  private jobs: HandOffJob<I>[] = [];
  private timers = new Map<number, Timer>();
  private held = new Set<number>();
  private opensWhenSent = new Map<number, () => boolean>();
  private listeners = new Set<() => void>();
  private next = 0;
  private deps: HandOffQueueDeps<I>;
  /** Undo of a typed ask: where its words (and any staged images) go back to (the bar's field of that item). */
  restore: (key: string, text: string, id: number) => void = () => {};

  constructor(deps: HandOffQueueDeps<I>) {
    this.deps = deps;
  }

  /** Swaps what sends and opens (the page sets the real ones; tests their fakes). */
  configure(deps: Partial<HandOffQueueDeps<I>>) {
    this.deps = { ...this.deps, ...deps };
  }

  subscribe = (l: () => void) => {
    this.listeners.add(l);
    return () => void this.listeners.delete(l);
  };

  snapshot = () => this.jobs;

  /** The item's hand-off in flight (queued or sending), if any. */
  pending(key: string): HandOffJob<I> | undefined {
    return this.jobs.find((j) => j.key === key && (j.phase === "queued" || j.phase === "sending"));
  }

  /** Holds `ask` for the Undo window, then sends it. Another one still waiting for the same item is replaced (not sent). */
  queue(job: Omit<HandOffJob<I>, "id" | "phase" | "error">, sendNow = false): number {
    for (const j of this.jobs) if (j.key === job.key && j.phase === "queued") this.drop(j.id);
    const id = ++this.next;
    this.put([...this.jobs, { ...job, id, phase: "queued" }]);
    if (sendNow) void this.fire(id);
    else this.start(id, this.deps.windowMs ?? HANDOFF_UNDO_MS, () => void this.fire(id));
    return id;
  }

  /** Takes a waiting hand-off back: nothing went. A typed ask's words go back to its field before subscribers drop it. */
  undo(id: number): HandOffJob<I> | undefined {
    const job = this.jobs.find((j) => j.id === id);
    if (!job || job.phase !== "queued") return undefined;
    try {
      if (job.typed) this.restore(job.key, job.ask, id);
    } finally {
      this.drop(id);
    }
    return job;
  }

  /** View: a waiting one goes now and opens once it went; one sending opens when it went; a sent one opens. */
  view(id: number, stillHere = () => true) {
    const job = this.jobs.find((j) => j.id === id);
    if (!job) return;
    if (job.phase === "sent") {
      this.deps.open(job);
      this.drop(id);
      return;
    }
    this.opensWhenSent.set(id, stillHere);
    if (job.phase === "queued") void this.fire(id);
  }

  /** A known destination can open on admission while the turn is still queued. */
  openAccepted(id: number): boolean {
    const job = this.jobs.find((j) => j.id === id);
    const allowed = this.opensWhenSent.get(id);
    if (!job || !allowed?.()) return false;
    this.opensWhenSent.delete(id);
    this.deps.open(job);
    return true;
  }

  /** Retry of a failed one: it goes again, the same hand-off (`deliver` keeps what made it one). */
  retry(id: number) {
    const job = this.jobs.find((j) => j.id === id);
    if (job?.phase === "failed") void this.fire(id);
  }

  /** Closes a toast. A waiting hand-off is not taken back by it: it goes as it would have (Undo takes it back). */
  dismiss(id: number) {
    const job = this.jobs.find((j) => j.id === id);
    if (!job) return;
    if (job.phase === "queued") {
      void this.fire(id);
      return;
    }
    if (job.phase !== "sending") this.drop(id);
  }

  /** The pointer or the focus is on its toast: its time waits until it leaves. */
  hold(id: number, on: boolean) {
    if (on === this.held.has(id)) return;
    const timer = this.timers.get(id);
    if (on) {
      this.held.add(id);
      if (timer?.handle !== undefined) {
        clearTimeout(timer.handle);
        timer.handle = undefined;
        timer.left -= Date.now() - timer.since;
      }
      return;
    }
    this.held.delete(id);
    if (timer && timer.handle === undefined) this.resume(id, timer);
  }

  /** Tests: nothing waiting, nothing shown. */
  reset() {
    for (const t of this.timers.values()) clearTimeout(t.handle);
    this.timers.clear();
    this.held.clear();
    this.opensWhenSent.clear();
    this.put([]);
  }

  private run: Map<number, () => void> = new Map();

  private start(id: number, ms: number, done: () => void) {
    this.stop(id);
    this.run.set(id, done);
    const timer: Timer = { left: ms, since: Date.now() };
    this.timers.set(id, timer);
    if (!this.held.has(id)) this.resume(id, timer);
  }

  private resume(id: number, timer: Timer) {
    timer.since = Date.now();
    timer.handle = setTimeout(() => {
      this.timers.delete(id);
      const done = this.run.get(id);
      this.run.delete(id);
      done?.();
    }, Math.max(0, timer.left));
  }

  private stop(id: number) {
    clearTimeout(this.timers.get(id)?.handle);
    this.timers.delete(id);
    this.run.delete(id);
  }

  private async fire(id: number) {
    const job = this.jobs.find((j) => j.id === id);
    if (!job || job.phase === "sending" || job.phase === "sent") return;
    this.stop(id);
    this.patch(id, { phase: "sending", error: undefined });
    try {
      await this.deps.deliver({ ...job, phase: "sending", error: undefined });
    } catch (e) {
      this.opensWhenSent.delete(id);
      this.patch(id, { phase: "failed", error: (this.deps.describe ?? String)(e) });
      return;
    }
    const sent = this.patch(id, { phase: "sent" });
    if (!sent) return;
    if (this.openAccepted(id)) {
      this.drop(id);
      return;
    }
    this.opensWhenSent.delete(id);
    this.start(id, this.deps.sentMs ?? HANDOFF_UNDO_MS, () => this.drop(id));
  }

  private patch(id: number, change: Partial<HandOffJob<I>>): HandOffJob<I> | undefined {
    let out: HandOffJob<I> | undefined;
    this.put(this.jobs.map((j) => (j.id === id ? (out = { ...j, ...change }) : j)));
    return out;
  }

  private drop(id: number) {
    this.stop(id);
    this.held.delete(id);
    this.opensWhenSent.delete(id);
    if (this.jobs.some((j) => j.id === id)) this.put(this.jobs.filter((j) => j.id !== id));
  }

  private put(jobs: HandOffJob<I>[]) {
    // at most three toasts: the oldest settled ones go first (one waiting or sending stays: it is on its way)
    let list = jobs;
    while (list.length > 3) {
      const old = list.find((j) => j.phase === "sent" || j.phase === "failed");
      if (!old) break;
      this.stop(old.id);
      list = list.filter((j) => j !== old);
    }
    this.jobs = list;
    this.listeners.forEach((l) => l());
  }
}

// ── the words typed into an item's bar ─────────────────────

/** What is typed into each item's bar (by itemKey): kept while the user looks at other items, and where Undo puts a
 *  typed ask back. Not kept across reloads. */
const asks = new Map<string, string>();
const askListeners = new Set<() => void>();

export function typedAsk(key: string): string {
  return asks.get(key) ?? "";
}

export function setTypedAsk(key: string, text: string) {
  if ((asks.get(key) ?? "") === text) return;
  if (text) asks.set(key, text);
  else asks.delete(key);
  askListeners.forEach((l) => l());
}

const subscribeAsks = (l: () => void) => {
  askListeners.add(l);
  return () => void askListeners.delete(l);
};

export function useTypedAsk(key: string): string {
  return useSyncExternalStore(subscribeAsks, () => typedAsk(key), () => typedAsk(key));
}

/** Tests: nothing typed anywhere. */
export function resetTypedAsksForTests() {
  asks.clear();
}
