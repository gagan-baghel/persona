import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const SETTINGS_V2_DIR = resolve(__dirname, "..");
const STYLES_DIR = resolve(__dirname, "styles");

describe("interface-layout modular CSS & Restore All hover specificity (PR #30112 P3)", () => {
  it("loads all six modular workbench stylesheets in strict cascade order", () => {
    const manifest = readFileSync(resolve(SETTINGS_V2_DIR, "interface-layout.css"), "utf-8");
    const imports = [...manifest.matchAll(/@import\s+"([^"]+)";/g)].map((m) => m[1]);
    expect(imports).toEqual([
      "./layout-workbench/styles/shell.css",
      "./layout-workbench/styles/toolbar.css",
      "./layout-workbench/styles/canvas-shell.css",
      "./layout-workbench/styles/canvas-scenes.css",
      "./layout-workbench/styles/inspector-feed.css",
      "./layout-workbench/styles/overlays.css",
    ]);
    for (const rel of imports) {
      const content = readFileSync(resolve(SETTINGS_V2_DIR, rel), "utf-8");
      expect(content.trim().length).toBeGreaterThan(0);
    }
  });

  it("gives Restore All hover red text higher specificity than generic toolbar subtle-btn hover", () => {
    const toolbarCss = readFileSync(resolve(STYLES_DIR, "toolbar.css"), "utf-8");
    expect(toolbarCss).toMatch(
      /\.uil-topbar-actions-group\s+\.uil-subtle-btn\.uil-restore-all-btn:hover:not\(:disabled\)[^{]*\{[^}]*color:\s*var\(--red\);/s,
    );
  });
});
