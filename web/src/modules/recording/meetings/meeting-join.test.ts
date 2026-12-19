// How the online meetings are written (meeting-join.ts): by day in this computer's time zone, a meeting going on now under
// today; the day headings; the start typed beside a pasted meeting; a provider's label.
import { describe, expect, it } from "vitest";
import { t } from "../../../i18n";
import type { MeetingOccurrence } from "../../../lib/meetings-wire";
import { byDay, dayTitle, hm, providerName, typedStart } from "./meeting-join";

const local = (y: number, m: number, d: number, h: number, min = 0) => new Date(y, m - 1, d, h, min);
const ev = (id: string, start: Date, end: Date): MeetingOccurrence =>
  ({ provider: "feishu", event_id: id, title: id, start: start.toISOString(), end: end.toISOString() }) as MeetingOccurrence;

describe("byDay", () => {
  it("groups by the local day in order, a meeting that started yesterday and goes on now under today", () => {
    const now = local(2030, 3, 10, 9, 30);
    const days = byDay([
      ev("overnight", local(2030, 3, 9, 23), local(2030, 3, 10, 10)),
      ev("later", local(2030, 3, 10, 15), local(2030, 3, 10, 16)),
      ev("next-week", local(2030, 3, 17, 9), local(2030, 3, 17, 10)),
      ev("tomorrow", local(2030, 3, 11, 9), local(2030, 3, 11, 10)),
    ], now);
    expect(days.map((d) => d.events.map((e) => e.event_id))).toEqual([["overnight", "later"], ["tomorrow"], ["next-week"]]);
    expect(days[0].date.getTime()).toBe(local(2030, 3, 10, 0).getTime());
  });
});

describe("dayTitle", () => {
  it("says Today and Tomorrow with the date beside them, and the date alone after", () => {
    const now = local(2030, 3, 10, 9);
    expect(dayTitle(local(2030, 3, 10, 0), now).title).toBe(t("recording.meetings_today"));
    expect(dayTitle(local(2030, 3, 10, 0), now).detail).not.toBe("");
    expect(dayTitle(local(2030, 3, 11, 0), now).title).toBe(t("recording.meetings_tomorrow"));
    const later = dayTitle(local(2030, 3, 14, 0), now);
    expect(later.detail).toBe("");
    expect(later.title).not.toBe(t("recording.meetings_today"));
  });
});

describe("typedStart", () => {
  it("takes a local date and time as the hub's instant, and nothing for none or no time", () => {
    expect(typedStart("2030-01-02T09:30")).toBe(local(2030, 1, 2, 9, 30).toISOString());
    expect(typedStart("")).toBeNull();
    expect(typedStart("  ")).toBeNull();
    expect(typedStart("soon")).toBeNull();
  });
});

describe("labels", () => {
  it("writes times on the app's clock and a known provider by its name, any other as the hub names it", () => {
    expect(hm(local(2030, 1, 2, 9, 5).toISOString())).toBe("09:05");
    expect(hm("not a time")).toBe("");
    expect(providerName("feishu")).toBe(t("recording.meetings_provider_feishu"));
    expect(providerName("example")).toBe("example");
  });
});
