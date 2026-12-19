// Regression for #28556 round 2: the inverted-selection treatment must not leak into the light panels wrapped by
// translucent black scrims. Instead of a hand-written DOM, this checks the real Dialog / Palette / Mermaid sources
// so re-adding a broad bg-black selector or marking a scrim/panel fails the test.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const root = new URL("../../", import.meta.url);
const read = (p: string) => readFileSync(new URL(p, root), "utf8");

const css = read("src/styles.css");
const atoms = read("src/ui/atoms.tsx");
const palette = read("src/views/shell/overlays/Palette.tsx");
const mermaid = read("src/ui/MermaidViewer.tsx");

/** Every static className="…" attribute value in a source file (the reviewed scrims/panels use plain strings). */
function staticClassNames(src: string): string[] {
  return [...src.matchAll(/className="([^"]*)"/g)].map((m) => m[1]);
}

describe("scrims keep normal selection scope (real sources)", () => {
  it("styles.css has no substring wildcard over bg-black classes", () => {
    expect(css).not.toContain('[class*="bg-black"]');
    // The inverted rule is limited to the two explicit surfaces.
    expect(css).toMatch(/\.selection-inverted::selection/);
    expect(css).toMatch(/\.bg-tooltip-bg::selection/);
  });

  it("the Dialog bg-black/25 backdrop is not marked inverted", () => {
    const scrims = staticClassNames(atoms).filter((c) => c.includes("bg-black/25"));
    expect(scrims.length).toBeGreaterThan(0);
    for (const c of scrims) expect(c).not.toContain("selection-inverted");
  });

  it("the Palette bg-black/20 backdrop is not marked inverted", () => {
    const scrims = staticClassNames(palette).filter((c) => c.includes("bg-black/20"));
    expect(scrims.length).toBeGreaterThan(0);
    for (const c of scrims) expect(c).not.toContain("selection-inverted");
  });

  it("the Mermaid bg-black/55 viewer is not marked inverted", () => {
    const scrims = staticClassNames(mermaid).filter((c) => c.includes("bg-black/55"));
    expect(scrims.length).toBeGreaterThan(0);
    for (const c of scrims) expect(c).not.toContain("selection-inverted");
  });

  it("no bg-surface panel in these three overlays is itself marked inverted", () => {
    for (const src of [atoms, palette, mermaid]) {
      const panels = staticClassNames(src).filter((c) => c.includes("bg-surface"));
      expect(panels.length).toBeGreaterThan(0);
      for (const c of panels) expect(c).not.toContain("selection-inverted");
    }
  });
});
