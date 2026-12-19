// @vitest-environment jsdom
// Calls and meetings in the desktop app (#21379): the page tells the app its live call and recording and what it can
// start, only on a change, and the tray's choice reaches the part it belongs to; a browser without the app gets nothing.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DesktopLive, DesktopLiveAction } from "./desktop-types";

const nav = vi.hoisted(() => ({ to: [] as unknown[], calls: [] as string[] }));
const modules = vi.hoisted(() => ({ on: [{ id: "voice" }, { id: "recording" }], tell: null as (() => void) | null }));
vi.mock("../core/module-host", () => ({ enabledModules: () => modules.on, subscribeModules: (l: () => void) => { modules.tell = l; return () => {}; } }));
vi.mock("./router", () => ({ navigate: (r: unknown) => void nav.to.push(r) }));
vi.mock("./voice-request", () => ({ requestVoiceCall: (mid: string, sid: string) => void nav.calls.push(`${mid}/${sid}`) }));
vi.mock("./store", () => ({ getState: () => ({ sessions: [], assistant: { machine_id: "server", main: "main1", conversations: [] } }) }));
vi.mock("./conversation-page", () => ({ conversationRoute: (mid: string, sid: string) => ({ name: "assistant-chat", mid, sid }) }));

import { resetDesktopLive, setDesktopCall, setDesktopRecording } from "./desktop-live";
import { startDesktopOffers } from "./desktop-live-offers";

let sent: DesktopLive[];
let pick: ((action: DesktopLiveAction) => void) | null;

beforeEach(() => {
  resetDesktopLive();
  modules.on = [{ id: "voice" }, { id: "recording" }];
  sent = [];
  pick = null;
  nav.to = [];
  nav.calls = [];
  Object.defineProperty(window, "personaDesktop", {
    configurable: true,
    value: { setLive: (l: DesktopLive) => void sent.push(l), onLiveAction: (cb: (a: DesktopLiveAction) => void) => { pick = cb; return () => {}; } },
  });
});
afterEach(() => {
  Object.defineProperty(window, "personaDesktop", { configurable: true, value: undefined });
});

describe("the desktop app's calls and meetings", () => {
  it("tells the app the call and the recording only as they change, and routes the tray's choice to its part", () => {
    const hangUp = vi.fn();
    const stop = vi.fn();
    setDesktopCall({ name: "Persona", muted: false }, { "hang-up": hangUp });
    setDesktopCall({ name: "Persona", muted: false }, { "hang-up": hangUp }); // the same: not sent again
    setDesktopRecording({ name: "Weekly sync", paused: false }, { "stop-recording": stop });
    expect(sent).toEqual([
      { call: { name: "Persona", muted: false }, offers: { call: false, meeting: false } },
      { call: { name: "Persona", muted: false }, recording: { name: "Weekly sync", paused: false }, offers: { call: false, meeting: false } },
    ]);
    pick!("hang-up");
    pick!("stop-recording");
    expect(hangUp).toHaveBeenCalledTimes(1);
    expect(stop).toHaveBeenCalledTimes(1);
    setDesktopCall(null, { "hang-up": hangUp });
    expect(sent.at(-1)).toEqual({ recording: { name: "Weekly sync", paused: false }, offers: { call: false, meeting: false } });
    pick!("hang-up"); // no call: nothing to hang up
    expect(hangUp).toHaveBeenCalledTimes(1);
  });

  it("offers Call Persona and Start Meeting as their modules are on, again as they change, and acts on them", () => {
    startDesktopOffers();
    expect(sent.at(-1)).toEqual({ offers: { call: true, meeting: true } });
    pick!("start-meeting");
    pick!("call");
    expect(nav.to).toEqual(["/meetings", { name: "assistant-chat", mid: "server", sid: "main1" }]);
    expect(nav.calls).toEqual(["server/main1"]);
    modules.on = [{ id: "voice" }];
    modules.tell!();
    expect(sent.at(-1)).toEqual({ offers: { call: true, meeting: false } });
  });

  it("sends nothing where there is no app, or an app from before it", () => {
    Object.defineProperty(window, "personaDesktop", { configurable: true, value: undefined });
    expect(() => setDesktopCall({ name: "Persona", muted: true })).not.toThrow();
    Object.defineProperty(window, "personaDesktop", { configurable: true, value: { setIslandState: () => {} } });
    expect(() => setDesktopRecording({ name: "Weekly sync", paused: true })).not.toThrow();
    expect(sent).toEqual([]);
  });
});
