import assert from "node:assert/strict";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { EntryPreferences, type SavedEntries } from "../src/entry-preferences.js";
import { JSONStore } from "../src/store.js";
import { loadStrings } from "../src/strings.js";

test("only explicit booleans enable local shortcuts, independently of the existing island choice", async () => {
  const store = { update: async () => assert.fail("reading preferences must not write defaults") };
  for (const saved of [undefined, { island: false }, { trayCall: 1, trayMeeting: "true", fileMenu: {}, locateInSidebar: [], island: "on" }]) {
    const entries = new EntryPreferences("darwin", store, saved);
    assert.deepEqual(entries.settings().map(s => [s.key, s.enabled]), [
      ["trayCall", false], ["trayMeeting", false], ["locateInSidebar", false], ["fileMenu", false],
    ]);
    assert.equal(entries.enabled("island"), false);
  }
  const entries = new EntryPreferences("darwin", store, { island: true });
  assert.equal(entries.enabled("island"), true);
  assert.ok(entries.settings().every(s => !s.enabled));
  for (const locale of ["en", "zh-Hans", "ja"] as const) {
    const words = await loadStrings(join(import.meta.dirname, "../../src/locales"), locale);
    for (const { title, hint } of entries.settings()) assert.ok(words[title] && words[hint], locale);
    assert.ok(words.shortcut_save_failed);
  }
});

test("shortcut and island changes survive restart and leave older and unknown fields intact", async t => {
  const dir = await mkdtemp(join(tmpdir(), "desktop-entries-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const store = JSONStore.inUserData(dir);
  const old = { hub: "https://example.com/", zoomFactor: 1.25, island: true, future: { keep: true } };
  await store.update(old);
  const restart = async () => new EntryPreferences("darwin", store, await store.read<SavedEntries>());
  const entries = await restart();
  await Promise.all([entries.setShortcut("trayMeeting", true), entries.setShortcut("fileMenu", true)]);
  const restored = await restart();
  assert.deepEqual(restored.settings().filter(s => s.enabled).map(s => s.key), ["trayMeeting", "fileMenu"]);
  assert.equal(restored.enabled("island"), true);
  await restored.setShortcut("fileMenu", false);
  await restored.setIsland(false);
  assert.equal((await restart()).enabled("fileMenu"), false);
  assert.deepEqual(await store.read(), { ...old, trayMeeting: true, fileMenu: false, island: false });
});

test("unsupported and unknown entries cannot be enabled and a failed save leaves the menu unchanged", async t => {
  const update = t.mock.fn(async () => { throw new Error("write failed"); });
  const entries = new EntryPreferences("win32", { update }, { fileMenu: true, locateInSidebar: true, island: true, trayMeeting: true });
  assert.deepEqual(entries.settings().map(s => s.key), ["trayCall", "trayMeeting"]);
  for (const key of ["fileMenu", "locateInSidebar", "island"] as const) {
    assert.equal(entries.enabled(key), false);
    await assert.rejects(entries.setShortcut(key, true), TypeError);
  }
  await assert.rejects(entries.setShortcut("hub", true), TypeError);
  await assert.rejects(entries.setShortcut("trayCall", "true"), TypeError);
  assert.equal(update.mock.callCount(), 0);
  await assert.rejects(entries.setShortcut("trayMeeting", false), /write failed/);
  assert.equal(entries.enabled("trayMeeting"), true);
});
