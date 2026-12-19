// Small parts of a meeting recorded in this browser (docs/web/web.md "Meetings"): its clock, and which sound sources
// this browser (or the desktop app) can record, in the menu's words.
import { t } from "../../../i18n";
import type { MeetingSource } from "./recorder-audio";

/** 03:12, then 1:03:12 past an hour. */
/** The browser lock the tab recording meeting `id` holds while it records (recorder.ts): another tab finishing kept
 *  meetings leaves it alone, and the Meetings page knows it records on this computer (Elsewhere.tsx). */
export const meetingLockName = (id: string) => `persona-meeting-${id}`;

/** The channel this browser's tabs tell each other on: `{type: "end", id}` asks the tab recording meeting `id` to end
 *  it (#22594), local and at once, also with a hub too old to end it (POST …/stop, #22551). */
export const MEETINGS_CHANNEL = "persona-meetings";

/** Asks the tab of this browser that records meeting `id` to end it (nothing where the browser has no channels). */
export function askTabToEnd(id: string): void {
  if (typeof BroadcastChannel === "undefined") return;
  const c = new BroadcastChannel(MEETINGS_CHANNEL);
  c.postMessage({ type: "end", id });
  c.close();
}

export function liveClock(ms: number): string {
  const all = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(all / 3600);
  const two = (n: number) => String(n).padStart(2, "0");
  const rest = `${two(Math.floor((all % 3600) / 60))}:${two(all % 60)}`;
  return h ? `${h}:${rest}` : rest;
}

/** What the desktop app can share, as its bridge says (`displayCapture`, #21411; absent in apps before it). */
type DesktopShare = { readonly displayCapture?: () => { readonly sound: boolean } } | undefined;

/** Which sources can be recorded here (`ok`), whether this is the desktop app, and whether the screen's sound comes with
 *  the screen. In a browser: the microphone wherever there is one; a tab's or the screen's sound only in Chrome and Edge
 *  (Safari and Firefox share no sound). In the desktop app: never a tab (only a browser shares one); the screen once the
 *  app shares it, with its sound on Windows and the picture only on macOS (docs/desktop/desktop.md "Calls and
 *  meetings"). */
export interface SourceSupport {
  readonly ok: Record<MeetingSource, boolean>;
  readonly inApp: boolean;
  readonly screenSound: boolean;
}

export function sourceSupport(
  nav: Navigator | undefined = typeof navigator === "undefined" ? undefined : navigator,
  desktop: DesktopShare = typeof window === "undefined" ? undefined : window.personaDesktop,
): SourceSupport {
  const md = nav?.mediaDevices;
  const mic = Boolean(md && typeof md.getUserMedia === "function");
  const display = Boolean(md && typeof md.getDisplayMedia === "function");
  if (desktop) {
    const screen = display && typeof desktop.displayCapture === "function";
    return { ok: { mic, tab: false, screen }, inApp: true, screenSound: screen && Boolean(desktop.displayCapture?.().sound) };
  }
  const share = display && /Chrome\/|Edg\//.test(nav?.userAgent ?? "");
  return { ok: { mic, tab: share, screen: share }, inApp: false, screenSound: share };
}

/** A source's words in the menu: its name and what it is for, or why it is off here. */
export function sourceWords(s: MeetingSource, support: SourceSupport): { label: string; detail: string } {
  if (s === "screen" && support.ok.screen && !support.screenSound) {
    return { label: t("recording.meet_source_screen_picture"), detail: t("recording.meet_source_screen_picture_hint") };
  }
  if (!support.ok[s] && support.inApp && s !== "mic") {
    return { label: t(`recording.meet_source_${s}`), detail: t(s === "tab" ? "recording.meet_source_off_tab_app" : "recording.meet_source_off_screen_app") };
  }
  return { label: t(`recording.meet_source_${s}`), detail: support.ok[s] ? t(`recording.meet_source_${s}_hint`) : t(`recording.meet_source_off_${s}`) };
}
