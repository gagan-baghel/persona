// @vitest-environment jsdom
import { webcrypto } from "node:crypto";
import { IDBFactory } from "fake-indexeddb";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const source = "flowchart TD; A --> B";
const diagram = '<svg xmlns="http://www.w3.org/2000/svg" id="diagram"><style>#diagram text{fill:currentColor}</style><g><foreignObject width="40" height="24"><div xmlns="http://www.w3.org/1999/xhtml">Start</div></foreignObject></g></svg>';

beforeEach(() => {
  vi.resetModules();
  vi.stubGlobal("indexedDB", new IDBFactory());
  vi.stubGlobal("crypto", webcrypto);
});

afterEach(() => {
  vi.doUnmock("mermaid/package.json");
  vi.unstubAllGlobals();
});

describe("persistent Mermaid SVG cache", () => {
  it("restores strict Mermaid markup across fresh module instances and separates sources and themes", async () => {
    const initial = await import("./mermaid-cache");
    const darkDiagram = diagram.replace("Start", "Dark start");
    await initial.writeMermaidSvg(source, false, diagram);
    await initial.writeMermaidSvg(source, true, darkDiagram);

    vi.resetModules();
    const fresh = await import("./mermaid-cache");
    await expect(fresh.readMermaidSvg(source, false)).resolves.toBe(diagram);
    await expect(fresh.readMermaidSvg(source, true)).resolves.toBe(darkDiagram);
    await expect(fresh.readMermaidSvg("flowchart TD; A --> C", false)).resolves.toBeUndefined();
  });

  it("drops entries that no longer pass Mermaid's strict SVG sanitization", async () => {
    const cache = await import("./mermaid-cache");
    const unsafe = diagram.replace("<g>", '<g onclick="void 0"><script>void 0</script>');
    await cache.writeMermaidSvg(source, false, unsafe);
    await expect(cache.readMermaidSvg(source, false)).resolves.toBeUndefined();
    await cache.writeMermaidSvg(source, false, diagram);
    await expect(cache.readMermaidSvg(source, false)).resolves.toBe(diagram);
  });

  it("does not reuse SVGs from a different Mermaid version", async () => {
    const initial = await import("./mermaid-cache");
    await initial.writeMermaidSvg(source, false, diagram);
    vi.resetModules();
    vi.doMock("mermaid/package.json", () => ({ version: "0.0.0-test" }));
    const fresh = await import("./mermaid-cache");
    await expect(fresh.readMermaidSvg(source, false)).resolves.toBeUndefined();
  });

  it("touches a hit and evicts the oldest remaining entry when the cache reaches its cap", async () => {
    const initial = await import("./mermaid-cache");
    const keys = Array.from({ length: 80 }, (_, i) => `flowchart TD; A --> N${i}`);
    for (const code of keys) await initial.writeMermaidSvg(code, false, diagram);
    vi.resetModules();
    const cache = await import("./mermaid-cache");
    await expect(cache.readMermaidSvg(keys[0], false)).resolves.toBe(diagram);
    await cache.writeMermaidSvg(source, false, diagram);
    await expect(cache.readMermaidSvg(keys[1], false)).resolves.toBeUndefined();
    await expect(cache.readMermaidSvg(keys[0], false)).resolves.toBe(diagram);
    await expect(cache.readMermaidSvg(source, false)).resolves.toBe(diagram);
  });

  it("skips entries over the per-diagram size cap", async () => {
    const cache = await import("./mermaid-cache");
    await cache.writeMermaidSvg(source, false, diagram.replace("Start", "x".repeat(128 * 1024)));
    await expect(cache.readMermaidSvg(source, false)).resolves.toBeUndefined();
  });

  it.each([
    ["unavailable", undefined],
    ["denied", { open() { throw new DOMException("Storage unavailable", "SecurityError"); } }],
    ["blocked", { open() {
      const request = { onblocked: () => {} };
      queueMicrotask(() => request.onblocked());
      return request;
    } }],
  ])("treats %s browser storage as a cache miss", async (_scenario, storage) => {
    vi.stubGlobal("indexedDB", storage);
    const cache = await import("./mermaid-cache");
    await expect(cache.writeMermaidSvg(source, false, diagram)).resolves.toBeUndefined();
    await expect(cache.readMermaidSvg(source, false)).resolves.toBeUndefined();
  });
});
