import type { DesktopRing, DesktopRingAction } from "../../spec/desktop-bridge.js";

// A call ringing in the page rings the app (#21403, docs/desktop/desktop.md "Calls and meetings"): a notification with
// Answer and Decline, the Dock bouncing (the taskbar flashing on Windows), and the window shown in front without taking
// the keyboard (a person typing in another app keeps typing there). The page answers or declines as its own buttons do;
// it says when the ring stops. No Electron here at run time: what it touches comes in, so all of it is unit-tested.

const ID = /^[A-Za-z0-9_-]{1,100}$/;

function text(value: unknown, most: number): string {
  return typeof value === "string" ? value.replace(/\s+/g, " ").trim().slice(0, most) : "";
}

/** What the page sent, kept to the bridge's shape; undefined when it is not a ring this app can show. */
export function parseRing(value: unknown): DesktopRing | undefined {
  if (!value || typeof value !== "object") return undefined;
  const v = value as Record<string, unknown>;
  const ring = { id: typeof v.id === "string" ? v.id : "", title: text(v.title, 200), body: text(v.body, 500), answer: text(v.answer, 40), decline: text(v.decline, 40) };
  return ID.test(ring.id) && ring.title && ring.answer && ring.decline ? ring : undefined;
}

/** What a ring needs of Electron and the window. */
export interface RingDeps {
  /** Shows the notification with the two buttons; `action` gets the button's index, `click` a click on it. */
  notify(n: { title: string; body: string; buttons: readonly [string, string] }, on: { action: (index: number) => void; click: () => void }): { close(): void };
  /** Bounces the Dock or flashes the taskbar; returns what stops it. */
  attention(): () => void;
  /** Shows the window in front without taking the keyboard (macOS: `showInactive`). */
  showInactive(): void;
  /** Shows the window and gives it the keyboard: the person answered, or clicked the notification. */
  focus(): void;
  /** Tells the page. */
  send(id: string, action: DesktopRingAction): void;
}

export class DesktopRinger {
  private readonly rings = new Map<string, { ring: DesktopRing; stop: () => void; act: (action: DesktopRingAction) => void }>();

  /** `changed`: the calls ringing now, the latest last (the island shows them, #21418). */
  constructor(private readonly deps: RingDeps, private readonly changed: (rings: readonly DesktopRing[]) => void = () => {}) {}

  /** Rings for what the page sent (a ring of the same call again replaces it). */
  ring(value: unknown): void {
    const r = parseRing(value);
    if (!r) return;
    this.stop(r.id);
    let entry: { ring: DesktopRing; stop: () => void; act: (action: DesktopRingAction) => void } | undefined;
    const answered = (action: DesktopRingAction) => {
      if (!entry || this.rings.get(r.id) !== entry) return;
      this.stop(r.id);
      if (action !== "decline") this.deps.focus();
      this.deps.send(r.id, action);
    };
    const shown = this.deps.notify({ title: r.title, body: r.body, buttons: [r.answer, r.decline] }, {
      action: index => answered(index === 0 ? "answer" : "decline"),
      click: () => answered("open"),
    });
    const stopAttention = this.deps.attention();
    this.deps.showInactive();
    entry = {
      ring: r,
      stop: () => {
        shown.close();
        stopAttention();
      },
      act: answered,
    };
    this.rings.set(r.id, entry);
    this.changed(this.now());
  }

  /** What the person did with call `id` elsewhere than its notification (the island's Answer and Decline): the same. */
  act(id: string, action: DesktopRingAction): void {
    this.rings.get(id)?.act(action);
  }

  /** The calls ringing now, the latest last. */
  now(): readonly DesktopRing[] {
    return [...this.rings.values()].map(r => r.ring);
  }

  /** The call `id` stopped ringing. */
  stop(id: unknown): void {
    if (typeof id !== "string") return;
    const ring = this.rings.get(id);
    if (!ring) return;
    this.rings.delete(id);
    ring.stop();
    this.changed(this.now());
  }

  /** The page went: nothing it rang rings on. */
  stopAll(): void {
    for (const id of [...this.rings.keys()]) this.stop(id);
  }

  /** How many calls ring (tests). */
  get size(): number {
    return this.rings.size;
  }
}
