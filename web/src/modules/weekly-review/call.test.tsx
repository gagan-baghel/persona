// @vitest-environment jsdom
// A review meeting call answered in the browser (#19127; docs/assistant/weekly-review.md "On the web"): the module takes
// on a call naming its review and opens its call page (else leaves it to the shell's voice); the page walks the review
// on a voice, and Hang Up tells the hub the call ended, with its length and what was said, and shows the review again.
// The voice's own parts: sentences short enough to speak, and the conversation's answer after the question.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item } from "../../lib/types";
import type { WeeklyReview } from "../../lib/weekly-review-wire";

const hub = vi.hoisted(() => ({ posts: [] as { path: string; body: unknown }[], nav: [] as string[] }));
const voice = vi.hoisted(() => ({
  said: [] as string[],
  closed: 0,
  onSay: null as ((text: string) => Promise<void> | void) | null,
}));
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: vi.fn(async (path: string, init: { json?: unknown } = {}) => {
    hub.posts.push({ path, body: init.json });
    return {};
  }),
}));
vi.mock("../../lib/router", async (orig) => ({ ...(await orig<typeof import("../../lib/router")>()), navigate: (p: string) => void hub.nav.push(p) }));
const told = vi.hoisted(() => new Map<string, Set<(m: Record<string, unknown>) => void>>());
vi.mock("../../lib/store", async (orig) => ({
  ...(await orig<typeof import("../../lib/store")>()),
  onHubEvent: (type: string, l: (m: Record<string, unknown>) => void) => {
    if (!told.has(type)) told.set(type, new Set());
    told.get(type)!.add(l);
    return () => void told.get(type)?.delete(l);
  },
}));
vi.mock("./call-voice", async (orig) => ({
  ...(await orig<typeof import("./call-voice")>()),
  browserVoice: () => {
    let cancelHear: (() => void) | null = null;
    return {
      say: async (text: string) => {
        voice.said.push(text);
        if (voice.onSay) await voice.onSay(text);
      },
      hear: () =>
        new Promise<string | null>((resolve) => {
          cancelHear = () => {
            cancelHear = null;
            resolve(null);
          };
        }),
      ask: async () => null,
      cut: () => {
        cancelHear?.();
      },
      close: () => {
        voice.closed++;
        cancelHear?.();
      },
    };
  },
}));

import { t } from "../../i18n";
import { forgetReviewCall, reviewCall, takeReviewCall } from "./call";
import { replyText, sentences } from "./call-voice";
import { ReviewCall } from "./ReviewCall";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const review = {
  id: "2026-W49", state: "ready", title: "Week 49 review", from: "2026-11-28T00:00:00+08:00", to: "2026-12-04T17:00:00+08:00", version: 1, updated_at: "",
  pages: [{ kind: "summary", title: "The week in numbers", script: "Twelve to-dos got done." }, { kind: "next", title: "Next week", script: "The beta." }],
} as unknown as WeeklyReview;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  hub.posts = [];
  hub.nav = [];
  voice.said = [];
  voice.closed = 0;
  voice.onSay = null;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("a review meeting call answered here", () => {
  it("is taken on with its review, opening its call page; without one it is left to the shell", () => {
    const call = { id: "call_9", kind: "review", machineId: "m1", conversationId: "c1", info: { review: "2026-W49", max_seconds: 600 } };
    expect(takeReviewCall({ ...call, info: {} })).toBe(false);
    expect(takeReviewCall(call, 1000)).toBe(true);
    expect(hub.nav).toEqual(["/reviews/2026-W49/call/call_9"]);
    expect(reviewCall("call_9")).toEqual({ id: "call_9", review: "2026-W49", machineId: "m1", conversationId: "c1", maxSeconds: 600, answeredAt: 1000 });
    takeReviewCall({ ...call, id: "call_10", info: { review: "2026-W49" } });
    expect(reviewCall("call_10")?.maxSeconds).toBe(600); // the owner's ten minutes when the hub does not say
    forgetReviewCall("call_9");
    expect(reviewCall("call_9")).toBeUndefined();
  });

  it("walks the review on its page, and Hang Up tells the hub how it went", async () => {
    const call = { id: "call_9", review: "2026-W49", machineId: "m1", conversationId: "c1", maxSeconds: 600, answeredAt: Date.now() - 65_000 };
    act(() => root.render(<ReviewCall review={review} call={call} />));
    await flush();
    expect(voice.said.slice(0, 2)).toEqual([t("weekly-review.call_open", { title: "Week 49 review" }), "Twelve to-dos got done."]);
    expect(host.querySelector('[data-testid="weekly-review-call"]')?.textContent).toContain("01:05");
    expect(host.querySelector('[data-testid="weekly-review-call-said"]')?.textContent).toBe("Twelve to-dos got done.");
    act(() => (host.querySelector('[data-testid="weekly-review-call-hang-up"]') as HTMLElement).click());
    await flush();
    const ended = hub.posts.find((p) => p.path === "/assistant/calls/call_9/state");
    expect(ended?.body).toMatchObject({ state: "ended", seconds: 65 });
    expect((ended?.body as { transcript: string }).transcript.split("\n")[1]).toBe("Persona: Twelve to-dos got done.");
    expect(voice.closed).toBe(1);
    expect(hub.nav.at(-1)).toBe("/reviews/2026-W49");
  });

  it("hangs up when another of the owner's devices ends it (#21320), not for another call", async () => {
    const call = { id: "call_9", review: "2026-W49", machineId: "m1", conversationId: "c1", maxSeconds: 600, answeredAt: Date.now() - 30_000 };
    act(() => root.render(<ReviewCall review={review} call={call} />));
    await flush();
    const tell = (m: Record<string, unknown>) => act(() => told.get("live_calls")?.forEach((l) => l({ type: "live_calls", ...m })));
    tell({ end: ["voice-elsewhere"] });
    tell({});
    await flush();
    expect(hub.posts.some((p) => p.path === "/assistant/calls/call_9/state")).toBe(false);
    tell({ end: ["call_9"] });
    await flush();
    expect(hub.posts.find((p) => p.path === "/assistant/calls/call_9/state")?.body).toMatchObject({ state: "ended", seconds: 30 });
    expect(voice.closed).toBe(1);
    expect(hub.nav.at(-1)).toBe("/reviews/2026-W49");
  });

  it("finishes speaking the time-up announcement before closing voice and navigating back", async () => {
    let finishTimeUp!: () => void;
    const timeUpPromise = new Promise<void>((resolve) => {
      finishTimeUp = resolve;
    });
    voice.onSay = (text) => (text === t("weekly-review.call_time_up") ? timeUpPromise : undefined);

    const call = { id: "call_9", review: "2026-W49", machineId: "m1", conversationId: "c1", maxSeconds: 60, answeredAt: Date.now() - 65_000 };
    act(() => root.render(<ReviewCall review={review} call={call} />));
    await flush();

    // Must wait for call_time_up to finish speaking before closing voice, posting ended, or navigating.
    expect(voice.said).toContain(t("weekly-review.call_time_up"));
    expect(voice.closed).toBe(0);
    expect(hub.posts.some((p) => p.path === "/assistant/calls/call_9/state")).toBe(false);
    expect(hub.nav).toEqual([]);

    finishTimeUp();
    await flush();
    expect(voice.closed).toBe(1);
    expect(hub.posts.find((p) => p.path === "/assistant/calls/call_9/state")?.body).toMatchObject({ state: "ended" });
    expect(hub.nav.at(-1)).toBe("/reviews/2026-W49");
  });
});

describe("the call's voice", () => {
  it("speaks a sentence at a time", () => {
    expect(sentences("Twelve done. Next week: the beta! 还有三件。好吗？")).toEqual(["Twelve done.", "Next week: the beta!", "还有三件。", "好吗？"]);
  });

  it("reads the assistant's words after the question", () => {
    const items = [
      { id: "1", seq: 5, role: "user", kind: "text", text: "When is the beta?" },
      { id: "2", seq: 6, role: "assistant", kind: "text", text: "Thinking", narration: true },
      { id: "3", seq: 7, role: "assistant", kind: "tool_use" },
      { id: "4", seq: 8, role: "assistant", kind: "text", text: " Week 2. " },
    ] as Item[];
    expect(replyText(items)).toBe("Week 2.");
  });
});
