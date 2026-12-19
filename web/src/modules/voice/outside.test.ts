// What shows a live call outside its tab (#20700): the tab title's lead while it is live, the media controls (who, Hang up,
// the microphone) set once per call and taken away after, and the picture-in-picture window only where the browser has
// one, closed when the call ends.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const lead = vi.hoisted(() => ({ text: "" }));
vi.mock("../../lib/attention-signals", () => ({ setTitleLead: (s: string) => void (lead.text = s) }));
// the voice strings are not loaded here: a key with its arguments
vi.mock("../../i18n", async (orig) => ({ ...(await orig<typeof import("../../i18n")>()), t: (k: string, a?: Record<string, string>) => (a ? `${k} ${Object.values(a).join(" ")}` : k) }));
const pip = vi.hoisted(() => ({ mounted: 0, unmounted: 0, failMount: false }));
vi.mock("./chat/PipCall", () => ({
  mountPipCall: () => {
    if (pip.failMount) throw new Error("mount failed");
    pip.mounted++;
    return () => void pip.unmounted++;
  },
}));

type Handler = (() => void) | null;
function fakeSession() {
  const handlers = new Map<string, Handler>();
  return {
    handlers,
    metadata: null as unknown,
    mic: [] as boolean[],
    setActionHandler(action: string, h: Handler) {
      if (action === "enterpictureinpicture" && !("documentPictureInPicture" in globalThis)) throw new TypeError("unknown action");
      handlers.set(action, h);
    },
    setMicrophoneActive(on: boolean) {
      this.mic.push(on);
    },
  };
}

function fakeCall() {
  let muted = false;
  return { getSnapshot: () => ({ muted }), setMuted: vi.fn((m: boolean) => void (muted = m)) };
}

let ms: ReturnType<typeof fakeSession>;
beforeEach(() => {
  vi.resetModules();
  vi.useFakeTimers();
  lead.text = "";
  pip.mounted = 0;
  pip.unmounted = 0;
  pip.failMount = false;
  ms = fakeSession();
  vi.stubGlobal("navigator", { mediaSession: ms });
  vi.stubGlobal("MediaMetadata", class {
    constructor(readonly init: { title: string; artist: string }) {}
  });
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("a live call outside its tab", () => {
  it("leads the tab title while it is live, the clock ticking, and nothing after", async () => {
    const { showOutside } = await import("./outside");
    const call = fakeCall();
    showOutside({ call: call as never, label: "Persona", since: Date.now(), end: () => {} });
    expect(lead.text).toMatch(/^● .*00:00/);
    vi.advanceTimersByTime(3000);
    expect(lead.text).toMatch(/00:03/);
    showOutside(null);
    expect(lead.text).toBe("");
    vi.advanceTimersByTime(3000);
    expect(lead.text).toBe("");
  });

  it("gives the media controls who it is, Hang up and the microphone, and takes them back after", async () => {
    const { showOutside } = await import("./outside");
    const call = fakeCall();
    const end = vi.fn();
    showOutside({ call: call as never, label: "Persona", since: Date.now(), end });
    expect((ms.metadata as { init: { title: string } }).init.title).toBe("Persona");
    ms.handlers.get("hangup")!();
    expect(end).toHaveBeenCalledTimes(1);
    ms.handlers.get("togglemicrophone")!();
    expect(call.setMuted).toHaveBeenCalledWith(true);
    showOutside({ call: call as never, label: "Persona", since: Date.now(), end });
    expect(ms.mic).toEqual([true, false]);
    // a browser without picture-in-picture: the action is not offered (and its refusal does not stop the rest)
    expect(ms.handlers.has("enterpictureinpicture")).toBe(false);
    showOutside(null);
    expect(ms.metadata).toBeNull();
    expect([...ms.handlers.values()].every((h) => h === null)).toBe(true);
  });

  it("opens one small window where the browser has one, and closes it when the call ends", async () => {
    const win = { closed: false, close: vi.fn(() => void (win.closed = true)), document: { head: { append: () => {} }, documentElement: { setAttribute: () => {} }, title: "" }, addEventListener: () => {} };
    const requestWindow = vi.fn(async () => win);
    vi.stubGlobal("documentPictureInPicture", { requestWindow });
    vi.stubGlobal("window", globalThis);
    vi.stubGlobal("document", { head: { querySelectorAll: () => [] }, documentElement: { attributes: [] } });
    const { openCallPip, pipSupported, showOutside } = await import("./outside");
    expect(pipSupported()).toBe(true);
    openCallPip();
    expect(requestWindow).not.toHaveBeenCalled(); // no call, no window
    showOutside({ call: fakeCall() as never, label: "Persona", since: Date.now(), end: () => {} });
    expect(ms.handlers.get("enterpictureinpicture")).toBe(openCallPip);
    openCallPip();
    expect(requestWindow).toHaveBeenCalledWith({ width: 340, height: 96 });
    await vi.waitFor(() => expect(pip.mounted).toBe(1));
    expect(win.document.title).toBe("Persona");
    openCallPip(); // one window is enough
    expect(requestWindow).toHaveBeenCalledTimes(1);
    showOutside(null);
    expect(win.close).toHaveBeenCalledTimes(1);
    expect(ms.handlers.get("enterpictureinpicture")).toBeNull();
  });

  it("ignores concurrent openCallPip calls while requestWindow is still pending", async () => {
    const win = { closed: false, close: vi.fn(() => void (win.closed = true)), document: { head: { append: () => {} }, documentElement: { setAttribute: () => {} }, title: "" }, addEventListener: () => {} };
    let resolveWindow!: (w: typeof win) => void;
    const requestWindow = vi.fn(() => new Promise<typeof win>((r) => void (resolveWindow = r)));
    vi.stubGlobal("documentPictureInPicture", { requestWindow });
    vi.stubGlobal("window", globalThis);
    vi.stubGlobal("document", { head: { querySelectorAll: () => [] }, documentElement: { attributes: [] } });
    const { openCallPip, showOutside } = await import("./outside");

    showOutside({ call: fakeCall() as never, label: "Persona", since: Date.now(), end: () => {} });
    openCallPip();
    openCallPip();
    expect(requestWindow).toHaveBeenCalledTimes(1);

    resolveWindow(win);
    await vi.waitFor(() => expect(pip.mounted).toBe(1));
    showOutside(null);
    expect(win.close).toHaveBeenCalledTimes(1);
  });

  it("closes a late-resolving PiP window without copying styles or blocking the next call", async () => {
    const makeWin = () => {
      const w = { closed: false, close: vi.fn(() => void (w.closed = true)), document: { head: { append: vi.fn() }, documentElement: { setAttribute: vi.fn() }, title: "" }, addEventListener: () => {} };
      return w;
    };
    const w1 = makeWin();
    const w2 = makeWin();
    const resolvers: Array<(w: typeof w1) => void> = [];
    const requestWindow = vi.fn(() => new Promise<typeof w1>((r) => void resolvers.push(r)));
    vi.stubGlobal("documentPictureInPicture", { requestWindow });
    vi.stubGlobal("window", globalThis);
    vi.stubGlobal("document", { head: { querySelectorAll: () => [] }, documentElement: { attributes: [] } });
    const { openCallPip, showOutside } = await import("./outside");

    showOutside({ call: fakeCall() as never, label: "First", since: Date.now(), end: () => {} });
    openCallPip();
    showOutside(null);

    showOutside({ call: fakeCall() as never, label: "Second", since: Date.now(), end: () => {} });
    openCallPip();
    expect(requestWindow).toHaveBeenCalledTimes(2);

    resolvers[0]!(w1);
    await vi.waitFor(() => expect(w1.close).toHaveBeenCalledTimes(1));
    expect(w1.document.title).toBe("");
    expect(pip.mounted).toBe(0);

    resolvers[1]!(w2);
    await vi.waitFor(() => expect(pip.mounted).toBe(1));
    expect(w2.document.title).toBe("Second");
    showOutside(null);
    expect(w2.close).toHaveBeenCalledTimes(1);
  });

  it("closes the open PiP window when switching directly to another call", async () => {
    const makeWin = () => {
      const w = { closed: false, close: vi.fn(() => void (w.closed = true)), document: { head: { append: () => {} }, documentElement: { setAttribute: () => {} }, title: "" }, addEventListener: () => {} };
      return w;
    };
    const w1 = makeWin();
    const w2 = makeWin();
    const requestWindow = vi.fn().mockResolvedValueOnce(w1).mockResolvedValueOnce(w2);
    vi.stubGlobal("documentPictureInPicture", { requestWindow });
    vi.stubGlobal("window", globalThis);
    vi.stubGlobal("document", { head: { querySelectorAll: () => [] }, documentElement: { attributes: [] } });
    const { openCallPip, showOutside } = await import("./outside");

    showOutside({ call: fakeCall() as never, label: "First", since: Date.now(), end: () => {} });
    openCallPip();
    await vi.waitFor(() => expect(pip.mounted).toBe(1));

    showOutside({ call: fakeCall() as never, label: "Second", since: Date.now(), end: () => {} });
    expect(w1.close).toHaveBeenCalledTimes(1);

    openCallPip();
    await vi.waitFor(() => expect(pip.mounted).toBe(2));
    expect(w2.document.title).toBe("Second");
    showOutside(null);
    expect(w2.close).toHaveBeenCalledTimes(1);
  });

  it("closes the blank PiP window and allows reopening when mounting fails", async () => {
    const makeWin = () => {
      const w = { closed: false, close: vi.fn(() => void (w.closed = true)), document: { head: { append: () => {} }, documentElement: { setAttribute: () => {} }, title: "" }, addEventListener: () => {} };
      return w;
    };
    const w1 = makeWin();
    const w2 = makeWin();
    const requestWindow = vi.fn().mockResolvedValueOnce(w1).mockResolvedValueOnce(w2);
    vi.stubGlobal("documentPictureInPicture", { requestWindow });
    vi.stubGlobal("window", globalThis);
    vi.stubGlobal("document", { head: { querySelectorAll: () => [] }, documentElement: { attributes: [] } });
    const { openCallPip, showOutside } = await import("./outside");

    pip.failMount = true;
    showOutside({ call: fakeCall() as never, label: "Persona", since: Date.now(), end: () => {} });
    openCallPip();
    await vi.waitFor(() => expect(w1.close).toHaveBeenCalledTimes(1));
    expect(pip.mounted).toBe(0);

    pip.failMount = false;
    openCallPip();
    await vi.waitFor(() => expect(pip.mounted).toBe(1));
    showOutside(null);
    expect(w2.close).toHaveBeenCalledTimes(1);
  });

  it("resizes the open PiP window when avatar mode turns on or off after opening", async () => {
    const win = {
      closed: false,
      innerWidth: 340,
      innerHeight: 96,
      outerWidth: 348,
      outerHeight: 124,
      resizeTo: vi.fn(),
      close: vi.fn(() => void (win.closed = true)),
      document: { head: { append: () => {} }, documentElement: { setAttribute: () => {} }, title: "" },
      addEventListener: () => {},
    };
    const requestWindow = vi.fn(async () => win);
    vi.stubGlobal("documentPictureInPicture", { requestWindow });
    vi.stubGlobal("window", globalThis);
    vi.stubGlobal("document", { head: { querySelectorAll: () => [] }, documentElement: { attributes: [] } });
    const { openCallPip, showOutside } = await import("./outside");

    let snap = { muted: false, avatarNegotiated: false, avatarEnabled: true, avatarState: "starting" };
    const call = { getSnapshot: () => snap, setMuted: vi.fn() };
    const outside = { call: call as never, label: "Persona", since: Date.now(), end: () => {} };

    // Opened before `ready` negotiated avatar -> compact 340x96 window.
    showOutside(outside);
    openCallPip();
    expect(requestWindow).toHaveBeenCalledWith({ width: 340, height: 96 });
    await vi.waitFor(() => expect(pip.mounted).toBe(1));

    // Avatar negotiates with no size said -> a square picture over the row of buttons (including chrome delta 8x28).
    snap = { muted: false, avatarNegotiated: true, avatarEnabled: true, avatarState: "live" };
    showOutside(outside);
    expect(win.resizeTo).toHaveBeenLastCalledWith(240 + 8, 240 + 56 + 28);

    // The portrait's size said ahead -> a portrait window, 240 wide.
    snap = { muted: false, avatarNegotiated: true, avatarEnabled: true, avatarState: "live", avatarVideoSize: { width: 448, height: 768 } } as typeof snap;
    showOutside(outside);
    expect(win.resizeTo).toHaveBeenLastCalledWith(240 + 8, 411 + 56 + 28);
    expect(win.resizeTo).toHaveBeenCalledTimes(2);

    // Avatar state transiently goes off -> keeps avatar size (no jump without user action).
    snap = { muted: false, avatarNegotiated: true, avatarEnabled: true, avatarState: "off", avatarVideoSize: { width: 448, height: 768 } } as typeof snap;
    showOutside(outside);
    expect(win.resizeTo).toHaveBeenCalledTimes(2);

    // User picks Voice only -> asks PiP window to shrink back to compact size.
    snap = { muted: false, avatarNegotiated: true, avatarEnabled: false, avatarState: "live" };
    showOutside(outside);
    expect(win.resizeTo).toHaveBeenLastCalledWith(340 + 8, 96 + 28);

    showOutside(null);
    expect(win.close).toHaveBeenCalledTimes(1);
  });

  it("under Reduce Motion opens and resizes the PiP window for the still poster, as PipCall lays it out", async () => {
    const makeWin = () => {
      const w = {
        closed: false,
        innerWidth: 340,
        innerHeight: 96,
        outerWidth: 340,
        outerHeight: 96,
        resizeTo: vi.fn(),
        close: vi.fn(() => void (w.closed = true)),
        document: { head: { append: () => {} }, documentElement: { setAttribute: () => {} }, title: "" },
        addEventListener: () => {},
      };
      return w;
    };
    const win = makeWin();
    const requestWindow = vi.fn(async () => (requestWindow.mock.calls.length > 1 ? makeWin() : win));
    vi.stubGlobal("documentPictureInPicture", { requestWindow });
    vi.stubGlobal("window", globalThis);
    vi.stubGlobal("document", { head: { querySelectorAll: () => [] }, documentElement: { attributes: [] } });
    vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("prefers-reduced-motion"), media: q }));
    const { openCallPip, showOutside } = await import("./outside");

    const base = { muted: false, avatarNegotiated: true, avatarEnabled: true, avatarState: "live" };
    // The poster still loading: no square yet (PipCall shows none under Reduce Motion without a picture).
    let snap: Record<string, unknown> = { ...base, avatarPosterState: "loading", avatarPoster: null };
    const call = { getSnapshot: () => snap, setMuted: vi.fn() };
    const outside = { call: call as never, label: "Persona", since: Date.now(), end: () => {} };
    showOutside(outside);
    openCallPip();
    expect(requestWindow).toHaveBeenCalledWith({ width: 340, height: 96 });
    await vi.waitFor(() => expect(pip.mounted).toBe(1));

    // The poster is in: the window grows to the picture's size (a square: no size said).
    snap = { ...base, avatarPosterState: "ready", avatarPoster: "blob:p1" };
    showOutside(outside);
    expect(win.resizeTo).toHaveBeenLastCalledWith(240, 296);
    showOutside(null);

    // Opened with the poster already in and the portrait's size said: a portrait window from the start.
    snap = { ...base, avatarPosterState: "ready", avatarPoster: "blob:p1", avatarVideoSize: { width: 448, height: 768 } };
    const again = { ...outside, call: { getSnapshot: () => snap, setMuted: vi.fn() } as never };
    showOutside(again);
    openCallPip();
    expect(requestWindow).toHaveBeenLastCalledWith({ width: 240, height: 467 });
    await vi.waitFor(() => expect(pip.mounted).toBe(2));
    showOutside(null);
  });
});
