// Calls and meetings in the desktop app (#21379, docs/desktop/desktop.md "Calls and meetings"): the page tells the app
// what it keeps live (a call, a meeting being recorded) and what it can start (Call Persona, Start Meeting), and acts on
// what the tray asks. The voice and recording modules set their parts as their calls and recordings change; the shell's
// <DesktopLiveOffers> (desktop-live-offers.ts) sets what can be started. Sent only on a change, and only to an app that
// has setLive (an older one, and a browser, get nothing). Nothing but types imported: the modules' code takes it along.
import type { DesktopLive, DesktopLiveAction, DesktopLiveCall, DesktopLiveRecording } from "./desktop-types";

type Handlers = Partial<Record<DesktopLiveAction, () => void>>;
type Part = "call" | "recording" | "offers";

const parts: { call: DesktopLiveCall | null; recording: DesktopLiveRecording | null; offers: DesktopLive["offers"] } = {
  call: null,
  recording: null,
  offers: { call: false, meeting: false },
};
const handlers: Record<Part, Handlers> = { call: {}, recording: {}, offers: {} };
let sent = "";
let listening = false;

function act(action: DesktopLiveAction) {
  for (const part of ["call", "recording", "offers"] as const) {
    const run = handlers[part][action];
    if (run) return run();
  }
}

function send() {
  const app = typeof window === "undefined" ? undefined : window.personaDesktop;
  if (!app?.setLive) return;
  if (!listening && app.onLiveAction) {
    listening = true;
    app.onLiveAction(act);
  }
  const live: DesktopLive = { ...(parts.call ? { call: parts.call } : {}), ...(parts.recording ? { recording: parts.recording } : {}), offers: parts.offers };
  const key = JSON.stringify(live);
  if (key === sent) return;
  sent = key;
  app.setLive(live);
}

/** The live call (null: none) and what Mute, Unmute and Hang Up do to it. */
export function setDesktopCall(call: DesktopLiveCall | null, on: Handlers = {}): void {
  parts.call = call;
  handlers.call = call ? on : {};
  send();
}

/** The meeting being recorded (null: none) and what Stop Recording does. */
export function setDesktopRecording(recording: DesktopLiveRecording | null, on: Handlers = {}): void {
  parts.recording = recording;
  handlers.recording = recording ? on : {};
  send();
}

/** What the tray can start (Call Persona, Start Meeting) and what each does. */
export function setDesktopOffers(offers: DesktopLive["offers"], on: Handlers): void {
  parts.offers = offers;
  handlers.offers = on;
  send();
}

/** For tests: forget what was sent. */
export function resetDesktopLive(): void {
  parts.call = null;
  parts.recording = null;
  parts.offers = { call: false, meeting: false };
  handlers.call = handlers.recording = handlers.offers = {};
  sent = "";
  listening = false;
}
