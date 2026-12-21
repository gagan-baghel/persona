import { EntryPreferences } from "../src/entry-preferences.js";
import { test } from "node:test";
import assert from "node:assert/strict";
import { join } from "node:path";
import { DesktopLiveState, busy, liveMenu, parseLive } from "../src/live.js";
import type { LiveLabels } from "../src/live.js";
import { updateMenu } from "../src/update-state.js";
import { trayTemplate } from "../src/tray-menu.js";
import { loadStrings } from "../src/strings.js";

// Calls and meetings in the desktop app (#21379): what the page sends is kept to the bridge's shape, the tray's section
// follows it, and the computer is kept awake only while a call or a recording is live.

const locales = join(import.meta.dirname, "..", "..", "src", "locales");

async function labels(locale: "en" | "zh-Hans" | "ja"): Promise<LiveLabels> {
  const s = await loadStrings(locales, locale);
  return {
    call: s.tray_call!, startMeeting: s.tray_start_meeting!, onCall: s.tray_on_call!, mute: s.tray_mute!, unmute: s.tray_unmute!,
    hangUp: s.tray_hang_up!, recording: s.tray_recording!, stopRecording: s.tray_stop_recording!,
  };
}

test("what the page sends is kept to the bridge's shape", () => {
  assert.deepEqual(parseLive(undefined), { offers: { call: false, meeting: false } });
  assert.deepEqual(parseLive({ call: { name: "  Persona\n ", muted: 1 }, recording: { name: "" }, offers: { call: true, meeting: "yes" }, extra: 1 }),
    { offers: { call: true, meeting: false }, call: { name: "Persona", muted: false } });
  assert.equal(parseLive({ recording: { name: "x".repeat(200), paused: true }, offers: {} }).recording?.name.length, 80);
  // the call's start, for the island's clock (#21418): a positive number of milliseconds, else left out
  assert.equal(parseLive({ call: { name: "Persona", muted: false, since: 1_764_000_000_123.7 }, offers: {} }).call?.since, 1_764_000_000_123);
  assert.equal("since" in (parseLive({ call: { name: "Persona", muted: false, since: "soon" }, offers: {} }).call ?? {}), false);
  assert.equal("since" in (parseLive({ call: { name: "Persona", muted: false, since: -5 }, offers: {} }).call ?? {}), false);
  assert.equal(busy(parseLive({ offers: { call: true, meeting: true } })), false);
  assert.equal(busy(parseLive({ recording: { name: "Weekly sync" }, offers: {} })), true);
});

test("the tray's section: the call, the recording, then what the page can start", async () => {
  const en = await labels("en");
  const entries = new EntryPreferences("darwin", { update: async () => {} }, { trayCall: true, trayMeeting: true });
  const words = (live: unknown) => liveMenu(parseLive(live), en, entries).map(i => i.action ? `${i.label} [${i.action}]` : i.label);
  assert.deepEqual(words({ offers: { call: true, meeting: true } }), ["Call Persona [call]", "Start Meeting [start-meeting]"]);
  assert.deepEqual(words({ call: { name: "Persona", muted: false }, offers: { call: true, meeting: true } }),
    ["On a call with Persona", "Mute [mute]", "Hang Up [hang-up]", "Start Meeting [start-meeting]"]);
  assert.deepEqual(words({ call: { name: "Persona", muted: true }, recording: { name: "Weekly sync", paused: false }, offers: { call: true, meeting: true } }),
    ["On a call with Persona", "Unmute [unmute]", "Hang Up [hang-up]", "Recording “Weekly sync”", "Stop Recording [stop-recording]"]);
  assert.deepEqual(words({ offers: { call: false, meeting: false } }), []);
  for (const locale of ["zh-Hans", "ja"] as const) {
    const l = await labels(locale);
    for (const key of Object.keys(l) as (keyof LiveLabels)[]) assert.notEqual(l[key], en[key], `${locale} ${key} is translated`);
    assert.ok(l.onCall.includes("{name}") && l.recording.includes("{name}"), `${locale} keeps {name}`);
  }
});

test("the tray menu puts the section after Open, its status lines disabled, its entries acting", async () => {
  const picked: string[] = [];
  const entries = new EntryPreferences("win32", { update: async () => {} }, { trayMeeting: true });
  const items = liveMenu(parseLive({ call: { name: "Persona", muted: false }, offers: { call: true, meeting: true } }), await labels("en"), entries);
  const menu = trayTemplate({ open: "Open Persona", quit: "Quit Persona" }, [], { open: () => {}, quit: () => {}, update: () => {}, live: a => void picked.push(a) }, items);
  assert.deepEqual(menu.map(i => i.label ?? i.type), ["Open Persona", "separator", "On a call with Persona", "Mute", "Hang Up", "Start Meeting", "separator", "Quit Persona"]);
  assert.equal(menu[2]?.enabled, false);
  (menu[4]?.click as () => void)();
  (menu[5]?.click as () => void)();
  assert.deepEqual(picked, ["hang-up", "start-meeting"]);
  // nothing live and nothing offered: the tray as before
  assert.deepEqual(trayTemplate({ open: "Open Persona", quit: "Quit Persona" }, [], { open: () => {}, quit: () => {}, update: () => {} }).map(i => i.label ?? i.type), ["Open Persona", "separator", "Quit Persona"]);
});

test("the computer is kept awake while a call or a recording is live, and the tray is told only of changes", () => {
  const power: string[] = [];
  let next = 1;
  const changes: unknown[] = [];
  const state = new DesktopLiveState({ start: kind => { power.push(`start ${kind}`); return next++; }, stop: id => void power.push(`stop ${id}`) }, l => void changes.push(l));
  state.set({ offers: { call: true, meeting: true } });
  assert.deepEqual(power, []);
  state.set({ call: { name: "Persona", muted: false }, offers: { call: true, meeting: true } });
  state.set({ call: { name: "Persona", muted: false }, offers: { call: true, meeting: true } }); // the same: no change
  state.set({ call: { name: "Persona", muted: false }, recording: { name: "Weekly sync", paused: false }, offers: { call: true, meeting: true } });
  assert.deepEqual(power, ["start prevent-app-suspension"]);
  assert.equal(state.busy(), true);
  state.clear();
  assert.deepEqual(power, ["start prevent-app-suspension", "stop 1"]);
  assert.equal(state.busy(), false);
  assert.equal(changes.length, 4);
});

test("offers need independent opt-ins, while active calls, recordings and updates stay reachable", async () => {
  const entries = new EntryPreferences("win32", { update: async () => {} });
  const en = await labels("en");
  const offers = { call: true, meeting: true };
  const idle = parseLive({ offers });
  const starts = () => liveMenu(idle, en, entries).map(i => i.action);
  assert.deepEqual(starts(), []);
  await entries.setShortcut("trayCall", true);
  assert.deepEqual(starts(), ["call"]);
  assert.deepEqual(liveMenu(parseLive({}), en, entries), []);
  await entries.setShortcut("trayMeeting", true);
  await entries.setShortcut("trayCall", false);
  assert.deepEqual(starts(), ["start-meeting"]);
  await entries.setShortcut("trayMeeting", false);
  assert.deepEqual(starts(), []);

  const picked: string[] = [];
  const run = { open: () => picked.push("open"), quit: () => picked.push("quit"),
    live: (a: string) => picked.push(a), update: (a: string) => picked.push(a) };
  const words = await loadStrings(locales, "en");
  const active = parseLive({ offers, call: { name: "Persona", muted: true }, recording: { name: "Planning" } });
  const tray = (ready: boolean) => trayTemplate({ open: "Open", quit: "Quit" },
    updateMenu({ phase: ready ? "ready" : "idle", manual: false }, words), run, liveMenu(active, en, entries));
  assert.deepEqual(tray(false).map(item => item.label ?? item.type), [
    "Open", "separator", "On a call with Persona", "Unmute", "Hang Up", "Recording “Planning”",
    "Stop Recording", "separator", words.update_check, "separator", "Quit",
  ]);
  for (const item of tray(true)) if (item.click) Reflect.apply(item.click, undefined, []);
  assert.deepEqual(picked, ["open", "unmute", "hang-up", "stop-recording", "restart", "quit"]);
});
