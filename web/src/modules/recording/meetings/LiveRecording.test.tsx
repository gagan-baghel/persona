// @vitest-environment jsdom
// The shell's live panel for a meeting recorded in this browser (#22594): Back to Meeting while the recording module is
// on; once it turned off under the meeting (the shell keeps drawing the panel, core/module-host.ts ShellSlot) there is
// no page to go back to, so it offers End, with the page's own question.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Recording } from "./recorder";

const state = vi.hoisted(() => ({ on: true, stops: 0, keeps: 0, to: [] as string[] }));
vi.mock("../../../core/module-host", async (orig) => ({
  ...(await orig<typeof import("../../../core/module-host")>()),
  moduleOn: () => state.on,
  useModuleStates: () => "",
}));
vi.mock("../../../lib/router", async (orig) => ({
  ...(await orig<typeof import("../../../lib/router")>()),
  navigate: (to: string) => void state.to.push(to),
  useRoute: () => ({ name: "session" }),
}));
vi.mock("./recorder", () => ({ finishKeptMeetings: async () => {}, pauseRecording: () => {}, stopRecording: async () => void state.stops++, keepRecording: () => void state.keeps++ }));
const rec: Recording = {
  phase: "recording", id: "rec-1", title: "Design review", source: "mic", shared: false, screen: false, startedAt: 0, seconds: 754,
  lines: [], interim: null, link: "live", problem: null, error: null, bookmarks: [],
};
vi.mock("./MeetingsPage", () => ({ useRecording: () => rec }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  state.on = true;
  state.stops = 0;
  state.keeps = 0;
  rec.reminder = null;
  state.to = [];
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

async function draw(place: "sidebar" | "top" | "rail") {
  const { LiveRecording } = await import("./LiveRecording");
  await act(async () => root.render(<LiveRecording place={place} />));
}

describe("the live panel", () => {
  it("goes back to the meeting while the recording module is on", async () => {
    await draw("sidebar");
    expect(host.querySelector('[data-testid="meeting-live-end"]')).toBeNull();
    const back = [...host.querySelectorAll("button")].at(-1)!;
    act(() => back.click());
    expect(state.to).toEqual(["/meetings"]);
  });

  it("offers End, asked first, once the module turned off under the meeting", async () => {
    state.on = false;
    await draw("sidebar");
    act(() => (host.querySelector('[data-testid="meeting-live-end"]') as HTMLElement).click());
    expect(state.to).toEqual([]);
    expect(state.stops).toBe(0);
    await act(async () => (document.querySelector('[data-testid="meeting-live-end-confirm"]') as HTMLElement).click());
    expect(state.stops).toBe(1);
  });

  it("shows the hub's reminder with End (asked first) and Keep Recording (#22603)", async () => {
    rec.reminder = { reason: "quiet", minutes: 20 };
    await draw("sidebar");
    const prompt = host.querySelector('[data-testid="meeting-reminder"]');
    expect(prompt?.textContent).toContain("20");
    act(() => (host.querySelector('[data-testid="meeting-reminder-keep"]') as HTMLElement).click());
    expect(state.keeps).toBe(1);
    act(() => (host.querySelector('[data-testid="meeting-reminder-end"]') as HTMLElement).click());
    expect(state.stops).toBe(0);
    await act(async () => (document.querySelector('[data-testid="meeting-live-end-confirm"]') as HTMLElement).click());
    expect(state.stops).toBe(1);
  });

  it("asks first on the folded rail and the narrow strip too", async () => {
    state.on = false;
    for (const place of ["rail", "top"] as const) {
      await draw(place);
      act(() => (host.querySelector('[data-testid="meeting-live"]') as HTMLElement).click());
      expect(document.querySelector('[data-testid="meeting-live-end-confirm"]')).not.toBeNull();
    }
    expect(state.to).toEqual([]);
  });
});

describe("the reminder's duration (#22603)", () => {
  it("is said in hours once it is an hour or more", async () => {
    const { reminderDuration } = await import("./MeetingReminder");
    expect([45, 60, 180, 150].map(reminderDuration)).toEqual(["45 分钟", "1 小时", "3 小时", "2 小时 30 分钟"]);
  });
});
