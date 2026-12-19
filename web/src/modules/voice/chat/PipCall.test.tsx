// @vitest-environment jsdom
// The small call window (#20700): who, what the voice does and for how long, Mute (pressed while muted) and End,
// plus responsive avatar/audio layouts when the avatar turns on or off after PiP opened: with the avatar a portrait
// picture over one row of buttons, the picture the Interrupt tap while the voice speaks.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { PipCall } from "./PipCall";

const snap = vi.hoisted(() => ({ value: null as unknown }));
vi.mock("../calls", () => ({ useVoiceSnapshot: () => snap.value }));
vi.mock("./VoiceBar", () => ({
  avatarFallbackBackdrop: (dim: boolean) => (dim ? "dim-backdrop" : "live-backdrop"),
  VoiceOrb: ({ phase, variant }: { phase: string; variant?: string }) => (
    <span data-testid="voice-orb" data-orb={phase} data-variant={variant ?? "bar"} />
  ),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

function makePipWindow(innerHeight: number) {
  const listeners = new Set<() => void>();
  return {
    innerHeight,
    document: { visibilityState: "visible", addEventListener: vi.fn(), removeEventListener: vi.fn() },
    addEventListener(type: string, fn: () => void) {
      if (type === "resize") listeners.add(fn);
    },
    removeEventListener(type: string, fn: () => void) {
      if (type === "resize") listeners.delete(fn);
    },
    resizeTo(h: number) {
      this.innerHeight = h;
      listeners.forEach((fn) => fn());
    },
  };
}

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

function live(muted: boolean) {
  return { phase: { kind: "live", state: "listening" }, link: "live", muted, tools: [] };
}

describe("the small call window", () => {
  it("says who, what the voice does and how long, and Mute and End act on the call", () => {
    snap.value = live(false);
    const call = { setMuted: vi.fn(), interruptSpeech: vi.fn() };
    const end = vi.fn();
    const win = makePipWindow(96);
    act(() => root.render(<PipCall o={{ call: call as never, label: "Persona", since: Date.now() - 65_000, end }} win={win as never} />));
    const box = host.querySelector('[data-testid="voice-pip"]')!;
    expect(box.getAttribute("data-pip-layout")).toBe("strip");
    expect(box.textContent).toContain("Persona");
    expect(box.textContent).toMatch(/01:0\d/);
    expect(host.querySelector('[data-testid="voice-orb"]')!.getAttribute("data-orb")).toBe("listening");
    act(() => (host.querySelector('[data-testid="voice-pip-mute"]') as HTMLElement).click());
    expect(call.setMuted).toHaveBeenCalledWith(true);
    act(() => (host.querySelector('[data-testid="voice-pip-end"]') as HTMLElement).click());
    expect(end).toHaveBeenCalledTimes(1);
  });

  it("shows Mute pressed while muted", () => {
    snap.value = live(true);
    const win = makePipWindow(96);
    act(() => root.render(<PipCall o={{ call: { setMuted: vi.fn() } as never, label: "Persona", since: Date.now(), end: () => {} }} win={win as never} />));
    expect(host.querySelector('[data-testid="voice-pip-mute"]')!.getAttribute("aria-pressed")).toBe("true");
  });

  it("shows the portrait picture with role=img canvas over the row of buttons in a tall window and keeps orb when avatar goes off", () => {
    const setAvatarSurface = vi.fn();
    const call = { setMuted: vi.fn(), interruptSpeech: vi.fn(), setAvatarSurface, refreshAvatarVisibility: vi.fn() };
    const win = makePipWindow(467);
    snap.value = { ...live(false), avatarNegotiated: true, avatarState: "live", avatarShowing: false, avatarEnabled: true, avatarVideoSize: { width: 448, height: 768 } };
    act(() => root.render(<PipCall o={{ call: call as never, label: "Persona", since: Date.now(), end: () => {} }} win={win as never} />));
    expect(host.querySelector('[data-testid="voice-pip"]')?.getAttribute("data-pip-layout")).toBe("stacked");
    expect(host.querySelector('[data-testid="voice-pip"]')?.getAttribute("data-pip-avatar")).toBe("true");
    expect(host.querySelector('[data-testid="voice-pip-avatar-fallback"]')?.className).toContain("opacity-100");
    // laid out by the portrait's shape said ahead, before its first frame
    expect(host.querySelector('[data-testid="voice-pip-avatar-area"]')?.getAttribute("data-avatar-aspect")).toBe("0.583");
    const canvas = host.querySelector('[data-testid="voice-pip-avatar-canvas"]')!;
    expect(canvas.getAttribute("role")).toBe("img");
    expect(canvas.className).toContain("opacity-0");
    expect(setAvatarSurface).toHaveBeenLastCalledWith("pip", true, expect.any(HTMLCanvasElement), win);

    snap.value = { ...live(false), avatarNegotiated: true, avatarState: "live", avatarShowing: true, avatarEnabled: true };
    act(() => root.render(<PipCall o={{ call: call as never, label: "Persona", since: Date.now(), end: () => {} }} win={win as never} />));
    expect(host.querySelector('[data-testid="voice-pip-avatar-canvas"]')?.className).toContain("opacity-100");
    expect(host.querySelector('[data-testid="voice-pip-avatar-canvas"]')?.getAttribute("aria-hidden")).toBeNull();
    expect(host.querySelector('[data-testid="voice-pip-avatar-fallback"]')?.className).toContain("opacity-0");
    expect(host.querySelector('[data-testid="voice-pip-mute"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="voice-pip-end"]')).not.toBeNull();

    // Avatar state goes off mid-call: keeps the stacked frame with the orb inside.
    snap.value = { ...live(false), avatarNegotiated: true, avatarState: "off", avatarShowing: false, avatarEnabled: true };
    act(() => root.render(<PipCall o={{ call: call as never, label: "Persona", since: Date.now(), end: () => {} }} win={win as never} />));
    expect(host.querySelector('[data-testid="voice-pip"]')?.getAttribute("data-pip-layout")).toBe("stacked");
    expect(host.querySelector('[data-testid="voice-pip-avatar-fallback"]')?.className).toContain("opacity-100");
  });

  it("shows the avatar's poster in place of the orb in both avatar layouts", () => {
    const call = { setMuted: vi.fn(), interruptSpeech: vi.fn(), setAvatarSurface: vi.fn(), refreshAvatarVisibility: vi.fn() };
    const posterSnap = {
      ...live(false), avatarNegotiated: true, avatarState: "starting", avatarShowing: false, avatarEnabled: true,
      avatarPosterState: "ready", avatarPoster: "blob:p1", avatarBackdrop: "rgb(0, 160, 170)",
    };
    for (const height of [467, 96]) {
      const win = makePipWindow(height);
      snap.value = posterSnap;
      act(() => root.render(<PipCall o={{ call: call as never, label: "Persona", since: Date.now(), end: () => {} }} win={win as never} />));
      expect(host.querySelector('[data-testid="voice-pip"]')?.getAttribute("data-pip-layout")).toBe(height > 200 ? "stacked" : "avatar-strip");
      expect(host.querySelector('[data-testid="voice-pip-avatar-poster"]')?.getAttribute("src")).toBe("blob:p1");
      expect(host.querySelector('[data-testid="voice-pip-avatar-fallback"]')?.className).toContain("opacity-0");
      // the poster in the video's box, on the picture's own edge colour
      expect(host.querySelector('[data-testid="voice-pip-avatar-poster"]')!.parentElement).toBe(host.querySelector('[data-testid="voice-pip-avatar-frame"]'));
      expect((host.querySelector('[data-testid="voice-pip-avatar-area"]') as HTMLElement).style.backgroundColor).toBe("rgb(0, 160, 170)");
    }
  });

  it("interrupts the voice when its picture is tapped while it speaks, in both avatar layouts", () => {
    const call = { setMuted: vi.fn(), interruptSpeech: vi.fn(), setAvatarSurface: vi.fn(), refreshAvatarVisibility: vi.fn() };
    for (const height of [467, 96]) {
      const win = makePipWindow(height);
      snap.value = { ...live(false), phase: { kind: "live", state: "listening" }, avatarNegotiated: true, avatarState: "live", avatarShowing: true, avatarEnabled: true };
      act(() => root.render(<PipCall o={{ call: call as never, label: "Persona", since: Date.now(), end: () => {} }} win={win as never} />));
      expect(host.querySelector('[data-testid="voice-pip-avatar-interrupt"]')).toBeNull();
      snap.value = { ...(snap.value as object), phase: { kind: "live", state: "speaking" } };
      act(() => root.render(<PipCall o={{ call: call as never, label: "Persona", since: Date.now(), end: () => {} }} win={win as never} />));
      act(() => (host.querySelector('[data-testid="voice-pip-avatar-interrupt"]') as HTMLElement).click());
    }
    expect(call.interruptSpeech).toHaveBeenCalledTimes(2);
  });

  it("adapts cleanly when avatar turns on in a short strip or turns off in a tall window, and re-attaches canvas on resize", () => {
    const setAvatarSurface = vi.fn();
    const call = { setMuted: vi.fn(), interruptSpeech: vi.fn(), setAvatarSurface, refreshAvatarVisibility: vi.fn() };
    const win = makePipWindow(96);

    // Opened as 340x96 strip before avatar negotiated -> avatar turns on without window resize -> horizontal avatar-strip (not squished stacked).
    snap.value = { ...live(false), avatarNegotiated: true, avatarState: "live", avatarShowing: true, avatarEnabled: true };
    act(() => root.render(<PipCall o={{ call: call as never, label: "Persona", since: Date.now(), end: () => {} }} win={win as never} />));
    expect(host.querySelector('[data-testid="voice-pip"]')?.getAttribute("data-pip-layout")).toBe("avatar-strip");
    expect(host.querySelector('[data-testid="voice-orb"]')?.getAttribute("data-variant")).toBe("stage");
    const stripCanvas = host.querySelector('[data-testid="voice-pip-avatar-canvas"]')!;
    expect(stripCanvas.getAttribute("role")).toBe("img");
    expect(setAvatarSurface).toHaveBeenLastCalledWith("pip", true, stripCanvas, win);

    // Window grows to the portrait window -> switches to stacked and re-attaches the new canvas node!
    act(() => win.resizeTo(467));
    expect(host.querySelector('[data-testid="voice-pip"]')?.getAttribute("data-pip-layout")).toBe("stacked");
    const stackedCanvas = host.querySelector('[data-testid="voice-pip-avatar-canvas"]')!;
    expect(setAvatarSurface).toHaveBeenLastCalledWith("pip", true, stackedCanvas, win);

    // Voice only while the window stays tall -> balanced tall-audio card (not a lone row floating in a tall window).
    snap.value = { ...live(false), avatarNegotiated: true, avatarState: "live", avatarShowing: false, avatarEnabled: false };
    act(() => root.render(<PipCall o={{ call: call as never, label: "Persona", since: Date.now(), end: () => {} }} win={win as never} />));
    expect(host.querySelector('[data-testid="voice-pip"]')?.getAttribute("data-pip-layout")).toBe("tall-audio");
    expect(host.querySelector('[data-testid="voice-pip-mute"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="voice-pip-end"]')).not.toBeNull();
    expect(setAvatarSurface).toHaveBeenLastCalledWith("pip", false, null, null);
  });
});
