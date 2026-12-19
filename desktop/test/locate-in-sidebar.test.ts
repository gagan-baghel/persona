import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { runInNewContext } from "node:vm";
import ts from "typescript";
import type { DesktopBridge } from "../../spec/desktop-bridge.js";

test("the preload forwards the View action without exposing the IPC event and unsubscribes", async (t) => {
  const source = await readFile(new URL("../../src/preload.cts", import.meta.url), "utf8");
  const { outputText } = ts.transpileModule(source, {
    fileName: "preload.cts",
    compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2023 },
  });
  const ipcRenderer = Object.assign(new EventEmitter(), { send() {}, sendSync() {} });
  let bridge: DesktopBridge | undefined;
  runInNewContext(outputText, {
    exports: {},
    process: { platform: "darwin", isMainFrame: true },
    require(name: string) {
      assert.equal(name, "electron");
      return {
        contextBridge: { exposeInMainWorld(key: string, value: DesktopBridge) {
          assert.equal(key, "personaDesktop");
          bridge = value;
        } },
        ipcRenderer,
      };
    },
  });
  assert.equal(bridge?.version, 1);
  assert.ok(bridge.onLocateInSidebar);
  const callback = t.mock.fn();
  const channel = "desktop:locate-in-sidebar";
  const unsubscribe = bridge.onLocateInSidebar(callback);
  ipcRenderer.emit(channel, { sender: ipcRenderer }, "ignored");
  assert.equal(callback.mock.callCount(), 1);
  assert.equal(callback.mock.calls[0]?.arguments.length, 0);
  unsubscribe();
  assert.equal(ipcRenderer.listenerCount(channel), 0);
  ipcRenderer.emit(channel);
  assert.equal(callback.mock.callCount(), 1);
});
