import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import type { Input } from "electron";
import { JSONStore } from "../src/store.js";
import { WindowZoom } from "../src/window-zoom.js";

class Contents extends EventEmitter {
  factor = 1;
  mode = "default";

  getZoomFactor(): number { return this.factor; }
  setZoomFactor(factor: number): void { this.factor = factor; }
  setZoomMode(mode: string): void { this.mode = mode; }

  press(key: string, overrides: Partial<Input> = {}): boolean {
    let prevented = false;
    this.emit("before-input-event", { preventDefault: () => { prevented = true; } }, {
      type: "keyDown", key, control: true, ...overrides,
    });
    return prevented;
  }
}

for (const platform of ["win32", "linux"] as const) {
  test(`${platform} handles each zoom shortcut without a menu`, () => {
    const saved: number[] = [];
    const zoom = new WindowZoom(platform, async factor => { saved.push(factor); });
    const window = new Contents();
    zoom.attach(window);
    assert.equal(window.mode, "default");

    assert.equal(window.press("="), true);
    assert.equal(window.factor, 1.1);
    assert.equal(window.mode, "isolated");
    assert.equal(window.press("+", { shift: true }), true);
    assert.equal(window.factor, 1.25);
    assert.equal(window.press("-"), true);
    assert.equal(window.factor, 1.1);
    assert.equal(window.press("0"), true);
    assert.equal(window.factor, 1);
    assert.deepEqual(saved, [1.1, 1.25, 1.1, 1]);
  });
}

test("unrelated shortcuts, composing text and key-up events reach the page", () => {
  const window = new Contents();
  new WindowZoom("win32", async () => {}).attach(window);
  for (const modifier of [
    { control: false }, { alt: true }, { meta: true }, { isComposing: true }, { type: "keyUp" },
  ] as const) {
    assert.equal(window.press("=", modifier), false);
  }
  assert.equal(window.press("0", { shift: true }), false);
  assert.equal(window.press("-", { shift: true }), false);
  assert.equal(window.press("v"), false);
  assert.equal(window.factor, 1);
});

test("macOS retains Electron's own zoom mode and shortcut handling", () => {
  const window = new Contents();
  const zoom = new WindowZoom("darwin", async () => {});
  zoom.restore(2);
  zoom.attach(window);
  assert.equal(window.mode, "default");
  assert.equal(window.press("="), false);
  assert.equal(window.factor, 1);
});

test("invalid saved values fall back to actual size and repeated shortcuts stop at Chromium limits", async () => {
  for (const invalid of [undefined, "2", NaN, Infinity, 0.1, 6]) {
    const window = new Contents();
    const zoom = new WindowZoom("linux", async () => {});
    zoom.restore(invalid);
    zoom.attach(window);
    assert.equal(window.factor, 1);
  }
  const window = new Contents();
  let saves = 0;
  const zoom = new WindowZoom("win32", async () => { saves++; throw new Error("synthetic write failure"); });
  zoom.restore(4);
  zoom.attach(window);
  assert.equal(window.press("=", { isAutoRepeat: true }), true);
  assert.equal(window.press("=", { isAutoRepeat: true }), true);
  assert.equal(window.factor, 5);
  assert.equal(saves, 1);

  const minimum = new Contents();
  const otherZoom = new WindowZoom("win32", async () => { saves++; });
  otherZoom.restore(0.25);
  otherZoom.attach(minimum);
  assert.equal(minimum.press("-", { isAutoRepeat: true }), true);
  assert.equal(minimum.factor, 0.25);
  assert.equal(saves, 1);

  await Promise.resolve();
  assert.equal(window.press("0"), true);
  assert.equal(window.factor, 1);
  assert.equal(saves, 2);
});

test("a profile without the desktop preference keeps its Electron zoom until the first change", () => {
  const saved: number[] = [];
  const window = new Contents();
  window.factor = Math.sqrt(1.2);
  const zoom = new WindowZoom("win32", async factor => { saved.push(factor); });
  zoom.restore(undefined);
  zoom.attach(window);
  window.emit("did-navigate");
  assert.equal(window.factor, Math.sqrt(1.2));
  assert.equal(window.mode, "default");
  assert.deepEqual(saved, []);
  window.press("=");
  assert.equal(window.factor, 1.25);
  assert.equal(window.mode, "isolated");
  assert.deepEqual(saved, [1.25]);
});

test("a window created before state restoration receives the saved zoom unless it was already changed", () => {
  const window = new Contents();
  const zoom = new WindowZoom("win32", async () => {});
  zoom.attach(window);
  zoom.restore(1.5);
  assert.equal(window.mode, "isolated");
  assert.equal(window.factor, 1.5);

  const earlyWindow = new Contents();
  const earlyZoom = new WindowZoom("win32", async () => {});
  earlyZoom.attach(earlyWindow);
  earlyWindow.press("=");
  earlyZoom.restore(1.5);
  assert.equal(earlyWindow.mode, "isolated");
  assert.equal(earlyWindow.factor, 1.1);
});

test("zoom survives navigation, replacement windows and reopening the same state", async t => {
  const directory = await mkdtemp(join(tmpdir(), "persona-window-zoom-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const store = JSONStore.inUserData(directory);
  const hub = "https://example.com/";
  await store.update({ hub });
  let writes = 0;
  const zoom = new WindowZoom("win32", factor => {
    writes++;
    return store.update({ zoomFactor: factor });
  });
  const main = new Contents();
  const setup = new Contents();
  zoom.attach(main);
  zoom.attach(setup);
  main.press("=");
  setup.press("+");
  assert.equal(main.factor, 1.25);
  assert.equal(setup.factor, 1.25);

  main.factor = 1;
  main.emit("did-navigate");
  assert.equal(main.factor, 1.25);
  main.emit("destroyed");
  const replacement = new Contents();
  zoom.attach(replacement);
  assert.equal(replacement.factor, 1.25);
  replacement.press("-");
  assert.equal(main.factor, 1.25);
  assert.equal(setup.factor, 1.1);

  const saving = zoom.pendingSave();
  assert.ok(saving, "the last zoom write must remain available to the quit handler");
  await saving;
  assert.equal(zoom.pendingSave(), undefined);
  assert.equal(writes, 3);
  const saved = await store.read<{ hub: string; zoomFactor: number }>();
  assert.deepEqual(saved, { hub, zoomFactor: 1.1 });
  const restarted = new WindowZoom("win32", async () => {});
  restarted.restore(saved?.zoomFactor);
  const reopened = new Contents();
  restarted.attach(reopened);
  assert.equal(reopened.factor, 1.1);
});
