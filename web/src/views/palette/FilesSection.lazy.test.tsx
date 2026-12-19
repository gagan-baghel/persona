// @vitest-environment jsdom
/// <reference types="node" />
// The palette is in the idle tier (src/startup-preload.ts IDLE_TIER_BUDGET); the files section's matcher and loader
// (lib/file-find.ts) are not: they load the first time the palette opens somewhere it can search (#20587).
import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { clearIndexes } from "../../lib/file-find";
import type { Route } from "../../lib/router";
import { usePaletteFiles, type PaletteFiles } from "./FilesSection";

const mocks = vi.hoisted(() => {
  // the modules read the colour scheme and this browser's settings when they load
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  return { api: vi.fn() };
});

vi.mock("../../lib/api", async (importOriginal) => ({ ...(await importOriginal<typeof import("../../lib/api")>()), api: mocks.api }));
vi.mock("../../lib/store", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/store")>()),
  getSession: (mid: string, sid: string) => (mid === "m1" && sid === "s1" ? { cwd: "/work/app" } : undefined),
}));

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");
const runtimeImportOf = (spec: string) => new RegExp(`^import\\s+(?!type\\b)[^;]*from\\s+["']${spec}["']`, "m");

let root: Root | undefined;
afterEach(() => {
  act(() => root?.unmount());
  root = undefined;
  document.body.innerHTML = "";
  mocks.api.mockReset();
  clearIndexes();
});

function mount(text: string): { latest: () => PaletteFiles } {
  let files: PaletteFiles | undefined;
  function Probe() {
    files = usePaletteFiles({ open: true, jump: true, text, route: { name: "home" } as Route, pane: { mid: "m1", sid: "s1" }, machinePanes: [] });
    return null;
  }
  const host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root!.render(<Probe />));
  return { latest: () => files! };
}

describe("the palette's files section", () => {
  it("imports the matcher and the loader only when it runs", () => {
    const source = read("./FilesSection.tsx");
    expect(source).not.toMatch(runtimeImportOf("\\.\\./\\.\\./lib/file-find"));
    expect(source).toContain('import("../../lib/file-find")');
    expect(read("../../lib/file-hits.ts")).not.toMatch(runtimeImportOf("\\./file-find"));
  });

  it("lists what was typed once the matcher and the files are in", async () => {
    mocks.api.mockResolvedValue({ files: ["web/src/views/Palette.tsx", "README.md"] });
    const { latest } = mount("pal");
    expect(latest().status).toBe("loading");
    expect(latest().rows).toEqual([]);
    await vi.waitFor(async () => {
      await act(async () => {});
      expect(latest().status).toBe("ready");
    });
    expect(latest().ctx).toEqual({ mid: "m1", cwd: "/work/app" });
    expect(latest().rows.map((row) => row.hit.path)).toEqual(["web/src/views/Palette.tsx"]);
    expect(mocks.api).toHaveBeenCalledWith(expect.stringMatching(/^\/machines\/m1\/fs\/find\?cwd=%2Fwork%2Fapp/), expect.anything());
  });

  it("says the files cannot be read when the list fails", async () => {
    mocks.api.mockRejectedValue(new Error("offline"));
    const { latest } = mount("pal");
    await vi.waitFor(async () => {
      await act(async () => {});
      expect(latest().status).toBe("error");
    });
    expect(latest().rows).toEqual([]);
  });
});
