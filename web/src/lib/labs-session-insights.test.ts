// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { parseDocument } from "./configuration/contract";
import { sessionInsightsLab } from "./session-insights-lab";
import { sessionInsightsLabsSource } from "./labs-session-insights";
import {
  DEFAULT_STATUS_LINE_PREFS, STATUS_LINE_PREFS_KEY, moveStatusLineItem,
  readStatusLinePrefs, resetStatusLinePrefs, subscribeStatusLinePrefs, toggleStatusLineItem, writeStatusLinePrefs,
} from "./status-line-prefs";

afterEach(() => localStorage.clear());

it("leaves the existing footer on by default and restores it when the trial is reset", async () => {
  const source = sessionInsightsLabsSource();
  const { doc } = parseDocument(await source.read());
  expect(doc.values.session_insights).toBe(false);
  expect(doc.groups[0].fields[0]).toMatchObject({ default: false, kind: "toggle" });
  const { doc: enabled } = parseDocument(await source.update({ ...doc, changes: { session_insights: true } }));
  expect(sessionInsightsLab()).toBe(true);
  await source.update({ ...enabled, reset: ["session_insights"] });
  expect(sessionInsightsLab()).toBe(false);
});

it("saves the chosen order and visibility, skipping groups unavailable in the current chat", () => {
  const notify = vi.fn();
  const unsubscribe = subscribeStatusLinePrefs(notify);
  try {
    const original = readStatusLinePrefs();
    expect(original.visible).toMatchObject({ speed: true, quota: false });
    const moved = moveStatusLineItem(original, "speed", "up", ["workspace", "speed"]);
    const next = toggleStatusLineItem(moved, "runtime");
    expect(writeStatusLinePrefs(next)).toBe(true);
    expect(notify).toHaveBeenCalledOnce();
    expect(readStatusLinePrefs().order[0]).toBe("speed");
    expect(readStatusLinePrefs().visible.runtime).toBe(false);
    expect(resetStatusLinePrefs()).toBe(true);
    expect(readStatusLinePrefs()).toEqual(original);
    expect(localStorage.getItem(STATUS_LINE_PREFS_KEY)).toBeNull();
  } finally {
    unsubscribe();
  }
});

it("recovers from corrupt storage and ignores duplicate or unknown items", () => {
  localStorage.setItem(STATUS_LINE_PREFS_KEY, "{");
  expect(readStatusLinePrefs()).toEqual(DEFAULT_STATUS_LINE_PREFS);
  localStorage.setItem(STATUS_LINE_PREFS_KEY, JSON.stringify({ order: ["speed", "unknown", "speed"], visible: { speed: "invalid" } }));
  expect(readStatusLinePrefs()).toEqual({
    ...DEFAULT_STATUS_LINE_PREFS, order: ["speed", "workspace", "context", "runtime", "quota"],
  });
});
