// @vitest-environment jsdom
// UI tests for the call's avatar stage in its three display modes (Full screen over the call area, Side by side beside
// the conversation or as a narrow page's banner, Voice only's one row), laid out by the picture's shape, the picture
// as the Interrupt button while the voice speaks, and the bar's three-way switch.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ChatStageContext, type ChatStageHost } from "../../../core/ChatSlots";
import enVoice from "../../../i18n/locales/en/voice.json";
import jaVoice from "../../../i18n/locales/ja/voice.json";
import zhVoice from "../../../i18n/locales/zh-Hans/voice.json";
import { VoiceAvatarStage } from "./VoiceAvatarStage";
import { VoiceBar } from "./VoiceBar";

const snap = vi.hoisted(() => ({ value: null as Record<string, unknown> | null }));
vi.mock("../calls", () => ({
  useVoiceSnapshot: () => snap.value,
  voiceCalls: { end: vi.fn() },
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let top: HTMLDivElement;
let area: HTMLDivElement;
let side: HTMLDivElement;
let cover: HTMLDivElement;
let root: Root;
let reducedMotion = false;
let narrowScreen = false;
const mqListeners = new Map<string, Set<() => void>>();

function setReducedMotion(on: boolean) {
  reducedMotion = on;
  for (const [q, fns] of mqListeners) {
    if (q.includes("prefers-reduced-motion")) fns.forEach((fn) => fn());
  }
}

beforeEach(() => {
  reducedMotion = false;
  narrowScreen = false;
  mqListeners.clear();
  document.documentElement.removeAttribute("data-kb");
  host = document.createElement("div");
  top = document.createElement("div");
  area = document.createElement("div");
  side = document.createElement("div");
  cover = document.createElement("div");
  area.append(side, cover);
  document.body.append(top, area, host);
  root = createRoot(host);
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    configurable: true,
    value: (query: string) => ({
      get matches() {
        return query.includes("prefers-reduced-motion") ? reducedMotion : query.includes("max-width: 1023px") ? narrowScreen : false;
      },
      media: query,
      addEventListener: (_: string, fn: () => void) => {
        let set = mqListeners.get(query);
        if (!set) mqListeners.set(query, (set = new Set()));
        set.add(fn);
      },
      removeEventListener: (_: string, fn: () => void) => {
        mqListeners.get(query)?.delete(fn);
      },
    }),
  });
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  top.remove();
  area.remove();
  document.documentElement.removeAttribute("data-kb");
  vi.restoreAllMocks();
});

function makeCall() {
  return {
    extensionID: "voice",
    setAvatarSurface: vi.fn(),
    refreshAvatarVisibility: vi.fn(),
    setAvatarMode: vi.fn(),
    interruptSpeech: vi.fn(),
    avatarPosterBroken: vi.fn(),
    levels: () => ({ input: 0, output: 0 }),
    cue: vi.fn(),
  };
}

const LIVE = { avatarNegotiated: true, avatarState: "live", avatarShowing: false, avatarEnabled: true, avatarMode: null, avatarPosterState: "none" };

function stageHost(o: Partial<ChatStageHost> = {}): ChatStageHost {
  return { host: top, side, cover, visible: true, compact: false, narrow: false, ...o };
}

function renderStage(call: ReturnType<typeof makeCall>, ctx: ChatStageHost, phase: "listening" | "speaking" = "listening") {
  act(() => {
    root.render(
      <ChatStageContext.Provider value={ctx}>
        <VoiceAvatarStage call={call as never} phase={phase} statusText="Listening" />
      </ChatStageContext.Provider>,
    );
  });
}

const q = (id: string) => document.body.querySelector(`[data-testid="${id}"]`) as HTMLElement | null;

describe("VoiceAvatarStage", () => {
  it("renders nothing on older hubs or when avatar is not negotiated", () => {
    snap.value = { ...LIVE, avatarNegotiated: false, avatarState: "off" };
    const call = makeCall();
    renderStage(call, stageHost());
    expect(q("voice-avatar-stage")).toBeNull();
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", false, null, null);
  });

  it("defaults a wide page to Side by side: a column beside the conversation with the video canvas over the orb", () => {
    snap.value = { ...LIVE };
    const call = makeCall();
    renderStage(call, stageHost());
    const stage = q("voice-avatar-stage")!;
    expect(side.contains(stage)).toBe(true);
    expect(stage.getAttribute("data-avatar-place")).toBe("side");
    expect(stage.getAttribute("data-avatar-mode")).toBe("side");
    expect(q("voice-avatar-fallback")!.className).toContain("opacity-100");
    // the stage's orb is decorative: only the bar's orb is the Interrupt button
    expect(stage.querySelector('[data-testid="voice-orb"]')!.tagName).toBe("SPAN");
    const canvas = q("voice-avatar-canvas")!;
    expect(canvas.getAttribute("role")).toBe("img");
    expect(canvas.getAttribute("aria-hidden")).toBe("true");
    expect(canvas.className).toContain("opacity-0");
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", true, expect.any(HTMLCanvasElement), window);

    // frames show: the canvas fades in over the orb in place
    snap.value = { ...LIVE, avatarShowing: true };
    renderStage(call, stageHost());
    expect(q("voice-avatar-stage")!.getAttribute("data-avatar-showing")).toBe("true");
    expect(q("voice-avatar-canvas")!.className).toContain("opacity-100");
    expect(q("voice-avatar-canvas")!.getAttribute("aria-hidden")).toBeNull();
    expect(q("voice-avatar-fallback")!.className).toContain("opacity-0");
  });

  it("sizes the side column by the picture's shape: 30-40% of the call area, as tall as it", () => {
    vi.spyOn(area, "getBoundingClientRect").mockReturnValue({ width: 1030, height: 800, top: 0, left: 0, right: 1030, bottom: 800, x: 0, y: 0, toJSON: () => ({}) });
    const call = makeCall();
    snap.value = { ...LIVE, avatarVideoSize: { width: 448, height: 768 } };
    renderStage(call, stageHost());
    // 40% of 1030 (the portrait at full height would be wider), plus the inset from the conversation
    expect(q("voice-avatar-stage")!.style.width).toBe(`${412 + 12}px`);
    expect(q("voice-avatar-area")!.getAttribute("data-avatar-aspect")).toBe("0.583");
    // the decoded frame's real size wins over the size said ahead; none at all is a square
    snap.value = { ...LIVE, avatarVideoSize: { width: 448, height: 768 }, avatarFrameSize: { width: 512, height: 512 } };
    renderStage(call, stageHost());
    expect(q("voice-avatar-area")!.getAttribute("data-avatar-aspect")).toBe("1.000");
    snap.value = { ...LIVE };
    renderStage(call, stageHost());
    expect(q("voice-avatar-area")!.getAttribute("data-avatar-aspect")).toBe("1.000");
  });

  it("defaults a narrow page to Full screen over the call area, filling it with a portrait", () => {
    narrowScreen = true;
    const rect = (w: number, h: number) => ({ width: w, height: h, top: 0, left: 0, right: w, bottom: h, x: 0, y: 0, toJSON: () => ({}) });
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      return this.getAttribute("data-testid") === "voice-avatar-area" ? rect(390, 790) : rect(0, 0);
    });
    const call = makeCall();
    snap.value = { ...LIVE, avatarShowing: true, avatarVideoSize: { width: 448, height: 768 }, avatarBackdrop: "rgb(20, 30, 40)" };
    renderStage(call, stageHost({ narrow: true }));
    const stage = q("voice-avatar-stage")!;
    expect(cover.contains(stage)).toBe(true);
    expect(stage.getAttribute("data-avatar-place")).toBe("cover");
    expect(stage.getAttribute("data-avatar-mode")).toBe("full");
    // the picture fills the area, a little off its sides, on its own edge colour
    const frame = q("voice-avatar-frame")!;
    expect(frame.style.height).toBe("790px");
    expect(parseFloat(frame.style.width)).toBeCloseTo(460.83, 1);
    expect(parseFloat(frame.style.left)).toBeCloseTo(-35.42, 1);
    expect(q("voice-avatar-area")!.style.backgroundColor).toBe("rgb(20, 30, 40)");
  });

  it("turns a narrow page's Full screen into the banner while a card or the keyboard needs the room, and back after", async () => {
    narrowScreen = true;
    const call = makeCall();
    const syncScroll = vi.fn();
    snap.value = { ...LIVE, avatarShowing: true };
    renderStage(call, stageHost({ narrow: true, syncScroll }));
    expect(q("voice-avatar-stage")!.getAttribute("data-avatar-place")).toBe("cover");

    // a card waits for an answer: the banner over the conversation, compact, the video still running
    renderStage(call, stageHost({ narrow: true, compact: true, syncScroll }));
    let stage = q("voice-avatar-stage")!;
    expect(top.contains(stage)).toBe(true);
    expect(stage.getAttribute("data-avatar-place")).toBe("banner");
    expect(stage.getAttribute("data-avatar-compact")).toBe("true");
    expect(cover.childElementCount).toBe(0);
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", true, expect.any(HTMLCanvasElement), window);
    expect(syncScroll).toHaveBeenCalled();

    // answered: Full screen again
    renderStage(call, stageHost({ narrow: true, syncScroll }));
    expect(q("voice-avatar-stage")!.getAttribute("data-avatar-place")).toBe("cover");

    // the on-screen keyboard does the same
    await act(async () => {
      document.documentElement.setAttribute("data-kb", "");
      await Promise.resolve();
    });
    stage = q("voice-avatar-stage")!;
    expect(stage.getAttribute("data-avatar-place")).toBe("banner");
    expect(stage.getAttribute("data-avatar-compact")).toBe("true");
    await act(async () => {
      document.documentElement.removeAttribute("data-kb");
      await Promise.resolve();
    });
    expect(q("voice-avatar-stage")!.getAttribute("data-avatar-place")).toBe("cover");
  });

  it("shows a narrow page's Side by side as a banner cut to face and shoulders, shrinking for a card", () => {
    narrowScreen = true;
    const call = makeCall();
    snap.value = { ...LIVE, avatarMode: "side" };
    renderStage(call, stageHost({ narrow: true }));
    const stage = q("voice-avatar-stage")!;
    expect(top.contains(stage)).toBe(true);
    expect(stage.getAttribute("data-avatar-place")).toBe("banner");
    expect(stage.getAttribute("data-avatar-compact")).toBe("false");
    renderStage(call, stageHost({ narrow: true, compact: true }));
    expect(q("voice-avatar-stage")!.getAttribute("data-avatar-compact")).toBe("true");
  });

  it("finds the chat page's column and cover around its stage host", async () => {
    // as ChatView draws them: [data-chat-call] > (conversation > stage host), column, cover
    const call = document.createElement("div");
    call.setAttribute("data-chat-call", "");
    const column = document.createElement("div");
    const pageTop = document.createElement("div");
    const pageSide = document.createElement("div");
    pageSide.setAttribute("data-chat-stage-side", "");
    const pageCover = document.createElement("div");
    pageCover.setAttribute("data-chat-stage-cover", "");
    column.append(pageTop);
    call.append(column, pageSide, pageCover);
    document.body.append(call);
    const c = makeCall();
    snap.value = { ...LIVE };
    renderStage(c, { host: pageTop, visible: true, narrow: false });
    expect(pageSide.contains(q("voice-avatar-stage"))).toBe(true);
    snap.value = { ...LIVE, avatarMode: "full" };
    renderStage(c, { host: pageTop, visible: true, narrow: false });
    expect(pageCover.contains(q("voice-avatar-stage"))).toBe(true);
    // the page hides the conversation under a full cover by this mark, set in a microtask before the paint (#35633)
    await Promise.resolve();
    expect(call.hasAttribute("data-chat-covered")).toBe(true);
    act(() => root.render(<></>));
    expect(call.hasAttribute("data-chat-covered")).toBe(false);
    call.remove();
  });

  it("draws over the conversation where the page has no column or cover", () => {
    const call = makeCall();
    snap.value = { ...LIVE };
    renderStage(call, { host: top, visible: true });
    expect(q("voice-avatar-stage")!.getAttribute("data-avatar-place")).toBe("banner");
    expect(top.contains(q("voice-avatar-stage"))).toBe(true);
  });

  it("keeps Voice only to one row with the video off, and Show avatar brings back the page's default", () => {
    const call = makeCall();
    snap.value = { ...LIVE, avatarMode: "voice", avatarEnabled: false };
    renderStage(call, stageHost());
    expect(q("voice-avatar-stage")).toBeNull();
    const row = q("voice-avatar-collapsed")!;
    expect(top.contains(row)).toBe(true);
    expect(row.textContent).toContain("Listening");
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", false, null, null);
    act(() => q("voice-avatar-expand")!.click());
    expect(call.setAvatarMode).toHaveBeenCalledWith("side");

    narrowScreen = true;
    renderStage(call, stageHost({ narrow: true }));
    act(() => q("voice-avatar-expand")!.click());
    expect(call.setAvatarMode).toHaveBeenLastCalledWith("full");
  });

  it("is the Interrupt button while the voice speaks, and only then", () => {
    const call = makeCall();
    snap.value = { ...LIVE, avatarShowing: true };
    renderStage(call, stageHost(), "listening");
    expect(q("voice-avatar-interrupt")).toBeNull();
    renderStage(call, stageHost(), "speaking");
    const tap = q("voice-avatar-interrupt")!;
    expect(tap.tagName).toBe("BUTTON");
    expect(tap.getAttribute("title")).toBe(zhVoice.interrupt);
    // a pointer's shortcut: the bar's orb stays the one Interrupt control for the keyboard and screen readers
    expect(tap.getAttribute("aria-hidden")).toBe("true");
    expect(tap.tabIndex).toBe(-1);
    act(() => tap.click());
    expect(call.interruptSpeech).toHaveBeenCalledTimes(1);
  });

  it("keeps the stage mounted with the orb when the avatar goes off, and drops the video for reduced motion without a poster", () => {
    const call = makeCall();
    snap.value = { ...LIVE, avatarState: "off" };
    renderStage(call, stageHost());
    expect(q("voice-avatar-stage")!.getAttribute("data-avatar-state")).toBe("off");
    expect(q("voice-avatar-fallback")!.className).toContain("opacity-100");

    snap.value = { ...LIVE, avatarShowing: true };
    act(() => setReducedMotion(true));
    renderStage(call, stageHost(), "speaking");
    expect(q("voice-avatar-stage")).toBeNull();
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", false, null, null);
    expect(call.refreshAvatarVisibility).toHaveBeenCalled();
  });

  it("shows the poster (same box as the video) on its edge colour, the plain backdrop while it loads, and a still poster under reduced motion", () => {
    const call = makeCall();
    const base = { ...LIVE, avatarState: "starting" };
    snap.value = { ...base, avatarPosterState: "loading", avatarPoster: null, avatarBackdrop: null };
    renderStage(call, stageHost());
    expect(q("voice-avatar-stage")!.getAttribute("data-avatar-poster")).toBe("loading");
    expect(q("voice-avatar-fallback")!.className).toContain("opacity-0");
    expect(q("voice-avatar-fallback")!.getAttribute("aria-hidden")).toBe("true");
    expect(q("voice-avatar-poster")).toBeNull();
    expect(q("voice-avatar-area")!.className).toContain("bg-inset");

    snap.value = { ...base, avatarPosterState: "ready", avatarPoster: "blob:p1", avatarBackdrop: "rgb(0, 160, 170)" };
    renderStage(call, stageHost());
    const poster = q("voice-avatar-poster") as HTMLImageElement;
    expect(poster.getAttribute("src")).toBe("blob:p1");
    expect(poster.getAttribute("alt")).toBeTruthy();
    expect(poster.className).toContain("object-contain");
    expect(poster.parentElement).toBe(q("voice-avatar-frame"));
    expect(q("voice-avatar-canvas")!.parentElement).toBe(q("voice-avatar-frame"));
    expect(q("voice-avatar-area")!.style.backgroundColor).toBe("rgb(0, 160, 170)");

    snap.value = { ...base, avatarState: "live", avatarShowing: true, avatarPosterState: "ready", avatarPoster: "blob:p1", avatarBackdrop: "rgb(0, 160, 170)" };
    renderStage(call, stageHost(), "speaking");
    expect(q("voice-avatar-poster")!.getAttribute("aria-hidden")).toBe("true");
    expect(q("voice-avatar-canvas")!.className).toContain("opacity-100");

    snap.value = { ...base, avatarState: "off", avatarPosterState: "failed", avatarPoster: null, avatarBackdrop: null };
    renderStage(call, stageHost());
    expect(q("voice-avatar-fallback")!.className).toContain("opacity-100");
    expect(q("voice-avatar-poster")).toBeNull();

    snap.value = { ...base, avatarState: "live", avatarPosterState: "ready", avatarPoster: "blob:p1", avatarBackdrop: "rgb(0, 160, 170)" };
    act(() => setReducedMotion(true));
    renderStage(call, stageHost());
    expect(q("voice-avatar-stage")).not.toBeNull();
    expect(q("voice-avatar-poster")!.getAttribute("src")).toBe("blob:p1");
    expect(call.refreshAvatarVisibility).toHaveBeenCalled(); // the call drops its video under reduced motion
  });
});

describe("the bar's three-way switch", () => {
  const barSnap = {
    phase: { kind: "live", state: "speaking" }, link: "live", captions: [], runs: [], askingID: null, features: ["avatar"], notice: null,
    tools: [], muted: false, dismissed: [], resendable: [], mustTapToInterrupt: false, ...LIVE,
  };
  const renderBar = (call: ReturnType<typeof makeCall>, ctx: ChatStageHost = stageHost()) =>
    act(() => {
      root.render(
        <ChatStageContext.Provider value={ctx}>
          <VoiceBar call={call as never} session={undefined} cards={[]} label="Persona" persona="Persona" onStopAgent={() => {}} />
        </ChatStageContext.Provider>,
      );
    });

  it("replaces Show avatar with Full screen / Side by side / Voice only, the mode shown checked", () => {
    const call = makeCall();
    snap.value = { ...barSnap };
    renderBar(call);
    expect(q("voice-avatar-toggle")).toBeNull();
    const group = q("voice-avatar-mode")!;
    expect(group.getAttribute("role")).toBe("radiogroup");
    expect(group.getAttribute("aria-label")).toBe(zhVoice.avatar_mode); // the tests run in zh-Hans
    const radios = [...group.querySelectorAll('[role="radio"]')] as HTMLElement[];
    expect(radios.map((r) => r.getAttribute("aria-label"))).toEqual([zhVoice.avatar_mode_full, zhVoice.avatar_mode_side, zhVoice.avatar_mode_voice]);
    expect(radios.map((r) => r.getAttribute("aria-checked"))).toEqual(["false", "true", "false"]);
    act(() => radios[0]!.click());
    expect(call.setAvatarMode).toHaveBeenCalledWith("full");
    act(() => radios[2]!.click());
    expect(call.setAvatarMode).toHaveBeenLastCalledWith("voice");

    // the mode kept on the device is the one checked; a narrow page's default is Full screen
    snap.value = { ...barSnap, avatarMode: "voice", avatarEnabled: false };
    renderBar(call);
    expect([...q("voice-avatar-mode")!.querySelectorAll('[role="radio"]')].map((r) => r.getAttribute("aria-checked"))).toEqual(["false", "false", "true"]);
    narrowScreen = true;
    snap.value = { ...barSnap };
    renderBar(call, stageHost({ narrow: true }));
    expect([...q("voice-avatar-mode")!.querySelectorAll('[role="radio"]')].map((r) => r.getAttribute("aria-checked"))).toEqual(["true", "false", "false"]);
    expect(q("voice-bar")!.getAttribute("data-avatar-place")).toBe("cover");
  });

  it("keeps one Interrupt control in the bar beside the picture's tap, and no switch without the avatar", () => {
    const call = makeCall();
    snap.value = { ...barSnap };
    renderBar(call);
    const orbButtons = document.body.querySelectorAll('button[data-testid="voice-orb"]');
    expect(orbButtons).toHaveLength(1);
    expect(host.contains(orbButtons[0]!)).toBe(true);
    expect(q("voice-avatar-interrupt")!.getAttribute("aria-hidden")).toBe("true"); // the picture's tap is a pointer's shortcut
    snap.value = { ...barSnap, avatarNegotiated: false };
    renderBar(call);
    expect(q("voice-avatar-mode")).toBeNull();
  });

  it("ships the words in en, zh-Hans and ja, as the iPhone names the modes", () => {
    for (const key of ["avatar_toggle", "avatar_label", "avatar_mode", "avatar_mode_full", "avatar_mode_side", "avatar_mode_voice"] as const) {
      expect(enVoice[key]).toBeTruthy();
      expect(zhVoice[key]).toBeTruthy();
      expect(jaVoice[key]).toBeTruthy();
    }
    expect([zhVoice.avatar_mode_full, zhVoice.avatar_mode_side, zhVoice.avatar_mode_voice]).toEqual(["全屏", "边看边聊", "只语音"]);
    expect([enVoice.avatar_mode_full, enVoice.avatar_mode_side, enVoice.avatar_mode_voice]).toEqual(["Full screen", "Side by side", "Voice only"]);
  });
});
