/// <reference types="node" />
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { idleImports } from "../../../startup-preload";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");
const staticImports = (source: string) => [...source.matchAll(/^import[^;]*from\s+["']([^"']+)["']/gm)].map((m) => m[1]);

describe("attention card loading", () => {
  it("keeps the card out of Home's first-screen chunk and ExtensionChart behind OverviewChart", () => {
    const home = read("../../Home.tsx");
    const lazy = read("./AttentionCard.lazy.tsx");
    const card = read("./AttentionCard.tsx");
    expect(staticImports(home)).toContain("./overview/attention/AttentionCard.lazy");
    expect(staticImports(home)).not.toContain("./overview/attention/AttentionCard");
    expect(home).toMatch(/<Suspense fallback=\{null\}>\s*<AttentionCard \/>/);
    // #23881: the card must load on first mount (Home renders it), not at idle. The registration is the bare
    // two-argument-free lazyPage call (loader only, no options object); the idleImports assertion below is the
    // parser-level guard that a future `{ idle: true }` cannot be re-added without failing this file and build.
    expect(lazy).toContain(
      'export const AttentionCard = lazyPage(() => import("./AttentionCard").then((m) => m.AttentionMetricsCard));',
    );
    expect(staticImports(card)).toContain("../charts/OverviewChart");
    expect(staticImports(card).some((path) => path.endsWith("/ExtensionChart"))).toBe(false);
  });

  it("is not counted in the idle preload tier by the same parser the build gate uses (#23881)", () => {
    const lazy = read("./AttentionCard.lazy.tsx");
    expect(idleImports(lazy)).not.toContain("./AttentionCard");
  });

  it("keeps manager routing and hub push reads independent", () => {
    const api = read("./api.ts");
    expect(api).toContain("Promise.allSettled");
    expect(api).toContain("stampedHeaders(chosenManager()");
    expect(api).toContain("fetchPushDailyStats(14");
    expect(api).not.toContain("hub.ln_intercepts");
  });
  it("resolves the deferred component", async () => {
    const loaded = await import("./AttentionCard");
    expect(typeof loaded.AttentionMetricsCard).toBe("function");
  });
});
