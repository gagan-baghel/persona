/// <reference types="node" />
// The first screen does not fetch what it does not draw (#1794). The assistant's cards reach the extension view renderer
// (ViewBody.tsx) only through view-sections-lazy.tsx, which loads it at idle or with the first card (#3614), and App.tsx
// brings ExtensionSlots.tsx; neither ViewBody nor ExtensionSlots may pull in UI version 4's code hosting components
// (CodeViews.tsx, DiffReview.tsx) or the extension page (settings/ExtensionView.tsx) with a static import: those load
// with a dynamic import, under a Suspense of their own.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");
const staticImports = (source: string) => [...source.matchAll(/^import[^;]*from\s+["']([^"']+)["']/gm)].map((m) => m[1]);

describe("the first screen's extension files", () => {
  it("ViewBody loads the code views and the diff on demand", () => {
    const source = read("./ViewBody.tsx");
    expect(staticImports(source)).not.toContain("./CodeViews");
    expect(staticImports(source)).not.toContain("./DiffReview");
    expect(source).toMatch(/import\(\s*["']\.\/CodeViews["']\s*\)/);
    expect(source).toMatch(/import\(\s*["']\.\/DiffReview["']\s*\)/);
  });

  it("ExtensionSlots loads the extension page on demand", () => {
    const source = read("./ExtensionSlots.tsx");
    // the cards and the sections (ExtensionPlaces.tsx, loaded with their pages) draw ExtensionSlots' ExtensionUI
    const places = read("./ExtensionPlaces.tsx");
    expect(staticImports(source)).not.toContain("../settings/ExtensionView");
    expect(staticImports(places)).not.toContain("../settings/ExtensionView");
    expect(source).toMatch(/import\(\s*["']\.\.\/settings\/ExtensionView["']\s*\)/);
    // The page, a card and a section each wait under their own Suspense with the Loading fallback, not App's.
    // The owner boundary used to be an <OwnerScope> directly inside all three blocks. #18681 moved the scope into
    // the shared lazy ExtensionUI wrapper (ExtensionView renders ExtensionOwnerScope partitioned by hub, credential
    // owner and assistant manager); #18702/#18712 then dropped the redundant outer wrappers on the page and the card,
    // while the machine section keeps its explicit OwnerScope.
    const boundaries = [
      ...(source + places).matchAll(
        /<Suspense fallback=\{<Loading \/>\}>\s*(?:<OwnerScope extension=\{[^}]+\}>\s*)?<ExtensionUI\b[\s\S]*?<\/Suspense>/g,
      ),
    ].map((match) => match[0]);
    expect(boundaries).toHaveLength(3);
    // source order: ExtensionNavPage's full page, an Overview card, a MachineSection
    expect(boundaries[0]).toContain("manager={slotManager}");
    expect(boundaries[0]).toContain("setupOwner={active}");
    expect(boundaries[0]).not.toContain("<OwnerScope");
    expect(boundaries[1]).toContain("manager={manager}");
    expect(boundaries[1]).not.toContain("<OwnerScope");
    expect(boundaries[2]).toContain("<OwnerScope extension={place.extension}>");
    expect(boundaries[2]).toContain("manager={manager}");
    // the shared lazy wrapper every surface renders supplies the owner scope itself, partitioned per assistant
    const extensionView = read("../settings/ExtensionView.tsx");
    expect(extensionView).toMatch(
      /export function ExtensionUI\b[\s\S]*?<ExtensionOwnerScope\s+owner=\{props\.extension\}\s+partition=\{partition\}\s*>/,
    );
  });

  it("the assistant's cards load their body on demand and register view-sections-lazy on the first screen (#3614)", () => {
    const card = read("../../ui/AssistantCard.tsx");
    expect(staticImports(card)).not.toContain("../views/extensions/ViewBody");
    expect(staticImports(card)).not.toContain("./AssistantCardBody");
    expect(card).toMatch(/^import\s+["']\.\.\/views\/extensions\/view-sections-lazy["'];/m);
    expect(card).toMatch(/lazyPage\(\(\) => import\("\.\/AssistantCardBody"\)/);
    const body = read("../../ui/AssistantCardBody.tsx");
    expect(staticImports(body)).not.toContain("../views/extensions/ViewBody");
    expect(staticImports(body)).toContain("../views/extensions/view-sections-lazy");
    const lazy = read("./view-sections-lazy.tsx");
    // types only from ViewBody: a value import would put the renderer back on the first screen
    expect(lazy).not.toMatch(/^import\s+(?!type\b)[^;]*from\s+["']\.\/ViewBody["']/m);
    expect(lazy).toMatch(/import\(\s*["']\.\/ViewBody["']\s*\)/);
    // the chart's idle page is registered on the first screen, where the idle preload sees it
    expect(lazy).toMatch(/import\(\s*["']\.\/ExtensionChart["']\s*\)[^;]*\{\s*idle:\s*true\s*\}/);
    expect(read("./ViewBody.tsx")).not.toMatch(/import\(\s*["']\.\/ExtensionChart["']\s*\)/);
  });

  it("ViewBody and the first-screen module share one INERT and draw the same sections", async () => {
    const [body, lazy] = await Promise.all([import("./ViewBody"), import("./view-sections-lazy")]);
    expect(body.INERT).toBe(lazy.INERT);
    expect(typeof body.ViewSections).toBe("function");
  }, 60_000);

  it("the dynamic imports resolve to the components drawn", async () => {
    const [code, diff, page] = await Promise.all([import("./CodeViews"), import("./DiffReview"), import("../settings/ExtensionView")]);
    for (const c of [code.Header, code.Breadcrumb, code.FileTree, code.CodeView, code.CommentThread, code.Composer, diff.DiffView, page.ExtensionUI]) {
      expect(typeof c).toBe("function");
    }
  }, 60_000);
});
