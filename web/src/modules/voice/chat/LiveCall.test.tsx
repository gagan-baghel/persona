// @vitest-environment jsdom
// The live strip of a call no page shows (#20622): it says who and for how long in the sidebar's foot, on the folded rail
// and over a narrow screen's page; Back opens the conversation, Mute and End act on the call; a call that ended by itself
// while away says so until dismissed. Nothing is drawn while a page shows the call.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../../i18n";
import type { LiveCall as LiveCallWire } from "../../../lib/live-calls-wire";
import type { DetachedCall } from "../calls";
import { liveClock } from "../live-clock";
import { LiveCall } from "./LiveCall";

const state = vi.hoisted(() => ({ detached: null as DetachedCall | null, muted: false, elsewhere: [] as LiveCallWire[] }));
const calls = vi.hoisted(() => ({ end: vi.fn(), dismiss: vi.fn() }));
const nav = vi.hoisted(() => ({ to: [] as unknown[] }));
vi.mock("../calls", () => ({
  useDetachedCall: () => state.detached,
  useVoiceSnapshot: () => ({ muted: state.muted }),
  voiceCalls: calls,
}));
vi.mock("../elsewhere", () => ({
  useCallsElsewhere: () => state.elsewhere,
  deviceLabel: (c: LiveCallWire) => c.device.name ?? "your phone",
}));
vi.mock("../../../lib/router", async (orig) => ({ ...(await orig<typeof import("../../../lib/router")>()), navigate: (r: unknown) => void nav.to.push(r) }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const setMuted = vi.fn();

function detached(over = false): DetachedCall {
  return { call: { mid: "macbook", sid: "s1", setMuted } as never, label: "Persona", since: Date.now() - 192_000, over };
}

function draw(place: "sidebar" | "rail" | "top") {
  act(() => root.render(<LiveCall place={place} />));
  return host;
}

const click = (sel: string) => act(() => (host.querySelector(sel) as HTMLElement).click());

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  state.detached = null;
  state.muted = false;
  state.elsewhere = [];
  nav.to = [];
  calls.end.mockReset();
  calls.dismiss.mockReset();
  setMuted.mockReset();
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("the live strip", () => {
  it("draws nothing while a page shows the call", () => {
    for (const place of ["sidebar", "rail", "top"] as const) expect(draw(place).innerHTML).toBe("");
  });

  it("says who and how long in the sidebar, and Mute, Back and End act on the call", () => {
    state.detached = detached();
    draw("sidebar");
    const strip = host.querySelector('[data-testid="voice-live"]')!;
    expect(strip.getAttribute("data-voice-live")).toBe("live");
    expect(strip.textContent).toContain("Persona");
    expect(strip.textContent).toMatch(/03:1\d/);
    click('[data-testid="voice-live-mute"]');
    expect(setMuted).toHaveBeenCalledWith(true);
    click('[data-testid="voice-live-back"]');
    expect(nav.to).toEqual([{ name: "session", mid: "macbook", sid: "s1" }]);
    click('[data-testid="voice-live-end"]');
    expect(calls.end).toHaveBeenCalledTimes(1);
  });

  it("is one line over a narrow page and one button on the rail, each opening the conversation", () => {
    state.detached = detached();
    draw("top");
    expect(host.querySelector('[data-testid="voice-live"]')!.textContent).toMatch(/Persona · .*03:1\d/);
    click('[data-testid="voice-live"]');
    draw("rail");
    expect(host.querySelector('[data-testid="voice-live"]')!.getAttribute("aria-label")).toMatch(/Persona · .*03:1\d/);
    click('[data-testid="voice-live"]');
    expect(nav.to).toHaveLength(2);
  });

  it("says a call that ended by itself while away has ended, until dismissed", () => {
    state.detached = detached(true);
    draw("sidebar");
    expect(host.querySelector('[data-testid="voice-live"]')!.getAttribute("data-voice-live")).toBe("ended");
    expect(host.querySelector('[data-testid="voice-live-end"]')).toBeNull();
    expect(host.querySelector('[data-testid="voice-live-mute"]')).toBeNull();
    click('[data-testid="voice-live-dismiss"]');
    expect(calls.dismiss).toHaveBeenCalledTimes(1);
  });

  it("shows a call on another device (#21320) under this browser's own, opening its conversation; quieter once ending", () => {
    const onPhone = (ending = false) => ({ id: "voice-1", kind: "voice", device: { id: "dev_phone", name: "iPhone", kind: "phone" },
      machine_id: "server", session_id: "main1", started_at: new Date(Date.now() - 192_000).toISOString(), ...(ending ? { ending } : {}) }) as unknown as LiveCallWire;
    state.elsewhere = [onPhone()];
    state.detached = detached();
    draw("sidebar");
    const rows = [...host.querySelectorAll("[data-testid]")].map((e) => e.getAttribute("data-testid")).filter((id) => id === "voice-live" || id === "voice-elsewhere");
    expect(rows).toEqual(["voice-live", "voice-elsewhere"]);
    const row = host.querySelector('[data-testid="voice-elsewhere"]')!;
    expect(row.textContent).toMatch(new RegExp("^" + t("voice.elsewhere_on_call", { device: "iPhone", time: "03:1" }) + "\\d$"));
    expect(row.getAttribute("data-voice-elsewhere")).toBe("live");
    click('[data-testid="voice-elsewhere"]');
    expect(nav.to.at(-1)).toEqual({ name: "session", mid: "server", sid: "main1" });

    state.detached = null;
    draw("top");
    expect(host.querySelector('[data-testid="voice-elsewhere"]')!.textContent).toMatch(/iPhone.* · 03:1\d/);
    draw("rail");
    expect(host.querySelector('[data-testid="voice-elsewhere"]')!.getAttribute("aria-label")).toMatch(/iPhone.* · 03:1\d/);

    state.elsewhere = [onPhone(true)];
    draw("sidebar");
    expect(host.querySelector('[data-testid="voice-elsewhere"]')!.textContent).toBe(t("voice.elsewhere_ending", { device: "iPhone" }));
    expect(host.querySelector('[data-testid="voice-elsewhere"]')!.getAttribute("data-voice-elsewhere")).toBe("ending");
  });

  it("counts minutes and seconds, then hours", () => {
    expect(liveClock(0)).toBe("00:00");
    expect(liveClock(192_400)).toBe("03:12");
    expect(liveClock(3_792_000)).toBe("1:03:12");
  });
});
