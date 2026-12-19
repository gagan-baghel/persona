// @vitest-environment jsdom
// The review meeting under the presenter (docs/assistant/weekly-review.md "Meeting", #19126): the offered times are one
// tap each, the hub's answer replaces the review, a booked meeting shows its time with Change, and a refused pick
// reads the review again for the times free now.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { WeeklyReview } from "../../lib/weekly-review-wire";

const hub = vi.hoisted(() => ({
  picks: [] as unknown[],
  refuse: false,
  answer: null as unknown,
  pending: null as { resolve: (v: unknown) => void; reject: (e: unknown) => void } | null,
}));
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string, init: { method?: string; json?: unknown } = {}) => {
    if (path.startsWith("/weekly-reviews/") && path.endsWith("/meeting") && init.method === "POST") {
      hub.picks.push(init.json);
      if (hub.pending === undefined) return Promise.reject(new Error("unexpected"));
      if (hub.pending === null && hub.answer === "__DEFER__") {
        return new Promise((resolve, reject) => {
          hub.pending = { resolve, reject };
        });
      }
      return hub.refuse ? Promise.reject(new Error("That time is no longer free. Pick another.")) : Promise.resolve(hub.answer);
    }
    return Promise.reject(new Error(`unexpected ${path}`));
  },
}));

import { t } from "../../i18n";
import { MeetingBar, meetingTime } from "./Meeting";
import samples from "../../../../spec/fixtures/weekly-review/cases.json";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const cases = samples as { cases: { name: string; expected: { definition: string; value: unknown } }[] };
const reviews = cases.cases.filter((c) => c.expected.definition === "WeeklyReview").map((c) => c.expected.value as WeeklyReview);
const offered = reviews.find((r) => r.meeting?.state === "offered")!;
const booked = reviews.find((r) => r.meeting?.state === "booked")!;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const button = (text: string) => [...host.querySelectorAll("button")].find((b) => b.textContent === text);

beforeEach(() => {
  hub.picks = [];
  hub.refuse = false;
  hub.answer = booked;
  hub.pending = null;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("the review meeting", () => {
  it("offers the hub's times, one tap each", async () => {
    const shown: WeeklyReview[] = [];
    act(() => root.render(<MeetingBar review={offered} onReview={(r) => shown.push(r)} onStale={() => {}} />));
    expect(host.textContent).toContain(t("weekly-review.meeting_offer"));
    const times = offered.meeting!.slots!;
    for (const at of times) expect(button(meetingTime(at))).toBeTruthy();
    expect(button(t("weekly-review.meeting_document"))).toBeTruthy();
    expect(button(t("weekly-review.meeting_skip"))).toBeTruthy();
    act(() => button(meetingTime(times[1]!))!.click());
    await flush();
    expect(hub.picks).toEqual([{ choice: "slot", at: times[1] }]);
    expect(shown).toEqual([booked]);
  });

  it("shows a booked meeting's time, and Change offers the others", async () => {
    const withTimes = { ...booked, meeting: { ...booked.meeting!, slots: ["2026-12-05T10:00:00+08:00"] } };
    act(() => root.render(<MeetingBar review={withTimes} onReview={() => {}} onStale={() => {}} />));
    expect(host.textContent).toContain(t("weekly-review.meeting_booked", { time: meetingTime(booked.meeting!.at!) }));
    expect(button(meetingTime("2026-12-05T10:00:00+08:00"))).toBeUndefined();
    act(() => button(t("weekly-review.meeting_change"))!.click());
    expect(button(meetingTime("2026-12-05T10:00:00+08:00"))).toBeTruthy();
    act(() => button(t("weekly-review.meeting_keep"))!.click());
    expect(button(meetingTime("2026-12-05T10:00:00+08:00"))).toBeUndefined();
  });

  it("reads the review again when the hub refuses a time", async () => {
    hub.refuse = true;
    let stale = 0;
    act(() => root.render(<MeetingBar review={offered} onReview={() => {}} onStale={() => stale++} />));
    act(() => button(meetingTime(offered.meeting!.slots![0]!))!.click());
    await flush();
    expect(stale).toBe(1);
    expect(host.querySelector("[role=alert]")?.textContent).toBe("That time is no longer free. Pick another.");
  });

  it("says what came of the booked time's call, with Call Me Now while no call rings or is on", async () => {
    const at = booked.meeting!.at!;
    const withCall = (call: string) => ({ ...booked, meeting: { ...booked.meeting!, call } }) as WeeklyReview;
    act(() => root.render(<MeetingBar review={withCall("missed")} onReview={() => {}} onStale={() => {}} />));
    expect(host.textContent).toContain(t("weekly-review.meeting_call_missed", { time: meetingTime(at) }));
    act(() => button(t("weekly-review.meeting_call_now"))!.click());
    await flush();
    expect(hub.picks).toEqual([{ choice: "call" }]);
    act(() => root.render(<MeetingBar review={withCall("ended")} onReview={() => {}} onStale={() => {}} />));
    expect(host.textContent).toContain(t("weekly-review.meeting_call_ended", { time: meetingTime(at) }));
    expect(button(t("weekly-review.meeting_call_now"))).toBeUndefined(); // held: its to-do is done, the hub refuses
    act(() => root.render(<MeetingBar review={withCall("notified")} onReview={() => {}} onStale={() => {}} />));
    expect(host.textContent).toContain(t("weekly-review.meeting_booked", { time: meetingTime(at) }));
    for (const call of ["ringing", "answered"]) {
      act(() => root.render(<MeetingBar review={withCall(call)} onReview={() => {}} onStale={() => {}} />));
      expect(host.textContent).toContain(t(call === "ringing" ? "weekly-review.meeting_call_ringing" : "weekly-review.meeting_call_answered"));
      expect(button(t("weekly-review.meeting_call_now"))).toBeUndefined();
    }
  });

  it("reads the review again every few seconds while its call rings or is on", () => {
    vi.useFakeTimers();
    try {
      let stale = 0;
      const ringing = { ...booked, meeting: { ...booked.meeting!, call: "ringing" } } as WeeklyReview;
      act(() => root.render(<MeetingBar review={ringing} onReview={() => {}} onStale={() => stale++} />));
      act(() => vi.advanceTimersByTime(5000));
      expect(stale).toBe(1);
      act(() => root.render(<MeetingBar review={{ ...ringing, meeting: { ...ringing.meeting!, call: "ended" } }} onReview={() => {}} onStale={() => stale++} />));
      act(() => vi.advanceTimersByTime(15000));
      expect(stale).toBe(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows nothing for a review without a meeting or a newer state", () => {
    act(() => root.render(<MeetingBar review={{ ...offered, meeting: undefined }} onReview={() => {}} onStale={() => {}} />));
    expect(host.textContent).toBe("");
    act(() => root.render(<MeetingBar review={{ ...offered, meeting: { state: "tentative", minutes: 30 } } as unknown as WeeklyReview} onReview={() => {}} onStale={() => {}} />));
    expect(host.textContent).toBe("");
  });

  it("deduplicates synchronous clicks and ignores stale pick settlements after unmount or review switch", async () => {
    hub.answer = "__DEFER__";
    const shown: WeeklyReview[] = [];
    let stale = 0;
    act(() => root.render(<MeetingBar review={offered} onReview={(r) => shown.push(r)} onStale={() => stale++} />));
    const slotBtn = button(meetingTime(offered.meeting!.slots![0]!))!;
    act(() => {
      slotBtn.click();
      slotBtn.click();
    });
    expect(hub.picks).toHaveLength(1);

    // Switch to another review while the first pick is still in flight.
    const other: WeeklyReview = { ...offered, id: "2026-W50" as WeeklyReview["id"] };
    act(() => root.render(<MeetingBar review={other} onReview={(r) => shown.push(r)} onStale={() => stale++} />));

    // Late resolution for 2026-W49 must NOT overwrite 2026-W50.
    await act(async () => {
      hub.pending!.resolve(booked);
      await Promise.resolve();
    });
    await flush();
    expect(shown).toEqual([]);

    // Now test unmount before rejection: must NOT trigger onStale.
    hub.pending = null;
    const otherSlot = button(meetingTime(other.meeting!.slots![0]!))!;
    act(() => otherSlot.click());
    expect(hub.picks).toHaveLength(2);
    act(() => root.unmount());
    root = createRoot(host);
    await act(async () => {
      hub.pending!.reject(new Error("slot taken"));
      await Promise.resolve();
    });
    await flush();
    expect(stale).toBe(0);
  });
});
