import { describe, expect, it } from "vitest";
import { closure, groupOf, type ChunkPlan, type ModuleGraph } from "./chunk-groups";

// Main shares static dependencies with admin and the worker. App also loads at startup and shares its store with
// pages that load later.
const edges: Record<string, string[]> = {
  "main": ["lib/boot", "modules/standalone"],
  "lib/boot": ["lib/shared", "lib/sw-shared"],
  "lib/shared": [],
  "lib/sw-shared": [],
  "admin": ["lib/api"],
  "sw": ["lib/worker"],
  "lib/worker": ["lib/sw-shared"],
  "fonts": [],
  "theme": ["ui/tokens"],
  "ui/tokens": [],
  "App": ["lib/store", "lib/api", "lib/boot", "views/Home"],
  "lib/store": [],
  "lib/api": ["lib/shared"],
  "views/Home": ["lib/store"],
  "views/Palette": ["views/palette-list", "lib/store"],
  "views/palette-list": [],
  "views/Settings": ["lib/store", "views/settings-form"],
  "views/settings-form": [],
  "modules/standalone": [],
};
const graph: ModuleGraph = { getModuleInfo: (id) => (id in edges ? { importedIds: edges[id] } : null) };
const plan: ChunkPlan = {
  entries: { main: "main", admin: "admin", sw: "sw", fonts: "fonts" },
  app: ["theme", "App"],
  idle: new Set(["views/Palette"]),
  standalone: new Set(["modules/standalone"]),
};

describe("chunk groups", () => {
  it("follow static imports from their roots and stop where told", () => {
    expect([...closure(graph, ["App"])].sort()).toEqual(["App", "lib/api", "lib/boot", "lib/shared", "lib/store", "lib/sw-shared", "views/Home"]);
    expect([...closure(graph, ["App"], new Set(["lib/api", "lib/boot"]))].sort()).toEqual(["App", "lib/store", "views/Home"]);
  });

  it("split main's static dependencies by admin use and skip service worker dependencies", () => {
    const groups = groupOf(plan, graph);
    expect(groups.get("lib/boot")).toBe("entry-first");
    expect(groups.get("lib/shared")).toBe("entry-shared");
    expect(groups.has("lib/sw-shared")).toBe(false);
    expect(groups.has("main")).toBe(false);
  });

  it("put what App loads at start in one chunk, but nothing an entry already loads", () => {
    const groups = groupOf(plan, graph);
    const app = [...groups].filter(([, g]) => g === "app-first").map(([id]) => id).sort();
    expect(app).toEqual(["App", "lib/store", "theme", "ui/tokens", "views/Home"]);
    // The admin dependency shared with App is outside main's static imports.
    expect(groups.has("lib/api")).toBe(false);
  });

  it("give an idle page a chunk of what it loads beyond the first screen, and leave other lazy pages alone", () => {
    const groups = groupOf(plan, graph);
    expect(groups.get("views/Palette")).toBe("idle-0");
    expect(groups.get("views/palette-list")).toBe("idle-0");
    expect(groups.get("lib/store")).toBe("app-first"); // already in the first screen
    expect(groups.has("views/Settings")).toBe(false);
    expect(groups.has("views/settings-form")).toBe(false);
  });

  it("coalesces only deferred Mermaid internals without grouping the API facade or diagram types", () => {
    const mermaid = "/node_modules/mermaid/dist/mermaid.core.mjs";
    const core = "/node_modules/mermaid/dist/chunks/core.mjs";
    const idleShared = "/node_modules/mermaid/dist/chunks/idle-shared.mjs";
    const flow = "/node_modules/mermaid/dist/chunks/flowDiagram.mjs";
    const extended = {
      ...edges,
      "views/Palette": [...edges["views/Palette"], idleShared],
      [mermaid]: [core, idleShared, "lib/vendor"],
      [core]: [],
      [idleShared]: [],
      [flow]: [core],
      "lib/vendor": [],
    };
    const extendedGraph: ModuleGraph = {
      getModuleInfo: (id) => id in extended ? { importedIds: extended[id as keyof typeof extended] } : null,
    };
    const groups = groupOf({ ...plan, mermaid }, extendedGraph);
    expect(groups.get(core)).toBe("mermaid-runtime");
    expect(groups.get(idleShared)).toBe("idle-0");
    expect(groups.has(mermaid)).toBe(false);
    expect(groups.has(flow)).toBe(false);
    expect(groups.has("lib/vendor")).toBe(false);
  });

  it("names a shared module group explicitly, so its chunk name does not follow import order", () => {
    const shared: ModuleGraph = { getModuleInfo: (id) => (id === "lib/shared-agent" ? { importedIds: [] } : graph.getModuleInfo(id)) };
    const named = groupOf({ ...plan, named: { "agent-embed": ["lib/shared-agent", "missing"] } }, shared);
    expect(named.get("lib/shared-agent")).toBe("agent-embed");
    expect(named.has("missing")).toBe(false);
    // a module already assigned to a startup group keeps that group
    expect(groupOf({ ...plan, named: { "agent-embed": ["lib/store"] } }, shared).get("lib/store")).toBe("app-first");
  });

  it("keep the modules-standalone chunk as it was", () => {
    expect(groupOf(plan, graph).get("modules/standalone")).toBe("modules-standalone");
  });

  it("stop at a root the graph does not hold, rather than group nothing (#25293)", () => {
    // On Windows a path from fileURLToPath has backslashes, while the bundler's module ids have forward slashes: App's
    // group matched nothing, and the idle page's group took App's code onto the first screen.
    const entries = { main: "C:/web/src/main.tsx", admin: "C:/web/src/admin/main.tsx", sw: "C:/web/src/sw.ts", fonts: "C:/web/src/ui/font-startup.ts" };
    const ids: Record<string, string[]> = {
      [entries.main]: [],
      [entries.admin]: [],
      [entries.sw]: [],
      [entries.fonts]: [],
      "C:/web/src/App.tsx": ["C:/web/src/lib/store.ts"],
      "C:/web/src/lib/store.ts": [],
      "C:/web/src/views/Palette.tsx": ["C:/web/src/lib/store.ts"],
    };
    const windows: ModuleGraph = { getModuleInfo: (id) => (id in ids ? { importedIds: ids[id] } : null) };
    const windowsPlan: ChunkPlan = { entries, app: ["C:/web/src/App.tsx"], idle: new Set(["C:/web/src/views/Palette.tsx"]), standalone: new Set() };
    expect(() => groupOf({ ...windowsPlan, app: ["C:\\web\\src\\App.tsx"] }, windows)).toThrow(/C:\\web\\src\\App\.tsx is not a module of this build/);
    expect(groupOf(windowsPlan, windows).get("C:/web/src/lib/store.ts")).toBe("app-first");
  });
});
