// The html card's runtime stays off the first screen (#4215): QuickJS only in the worker, the worker only from host.ts,
// and the first screen's modules reach the card only through its lazy import (ui/AssistantCard.tsx). The build's
// first-screen budget (src/startup-preload.ts) measures the bytes; this says where they may come from.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, sep } from "node:path";
import { describe, expect, it } from "vitest";

const SRC = join(__dirname, "../..");
const files = (dir: string): string[] =>
  readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    return statSync(p).isDirectory() ? files(p) : /\.(ts|tsx|js)$/.test(f) && !/\.test\.(ts|tsx)$/.test(f) ? [p] : [];
  });
// Named with "/" on every OS, as the expectations below are written (#32505).
const ALL = files(SRC).map((p) => ({ path: relative(SRC, p).split(sep).join("/"), code: readFileSync(p, "utf8") }));
/** A file's static imports (not `import(…)`), as written. */
const staticImports = (code: string) => [...code.matchAll(/^\s*import\s+(?:type\s+)?[^;]*?from\s+"([^"]+)"/gm)].filter((m) => !/^\s*import\s+type\s/.test(m[0])).map((m) => m[1]);

describe("the html card runtime on the first screen", () => {
  it("imports QuickJS only in its worker", () => {
    // QuickJS's code; the page only takes the WebAssembly's URL, to compile it for the worker
    const users = ALL.filter((f) => staticImports(f.code).some((i) => i.includes("quickjs") && !i.endsWith("/wasm?url")) || /import\(\s*["'][^"']*quickjs/.test(f.code)).map((f) => f.path);
    expect(users).toEqual(["lib/html-runtime/html-runtime.worker.ts"]);
    // the WebAssembly's URL, only where the page compiles it
    expect(ALL.filter((f) => f.code.includes("quickjs-wasmfile-release-sync/wasm")).map((f) => f.path)).toEqual(["lib/html-runtime/host.ts"]);
  });

  it("keeps the card worker and the extension DOM bridge in separate lazy hosts", () => {
    expect(ALL.filter((f) => /new Worker\(new URL\("\.\/html-runtime\.worker/.test(f.code)).map((f) => f.path)).toEqual(["lib/html-runtime/host.ts"]);
    const host = ALL.filter((f) => staticImports(f.code).some((i) => /html-runtime\/host$|^\.\/host$/.test(i))).map((f) => f.path).sort();
    expect(host).toEqual(["ui/HtmlCard.tsx", "views/chat/VisualizationCard.tsx"]);
    const bundles = ALL.filter(file => staticImports(file.code).some(path => path.endsWith("/web-bundle-frame")));
    expect(bundles.map(file => file.path)).toEqual(["views/extensions/ExtensionWebBundleHost.tsx"]);
    // ExtensionWebBundleHost must stay off the first screen: nothing in src/ (other than tests/showcase) imports it statically.
    const staticBundleUsers = ALL.filter(
      (f) => !f.path.startsWith("showcase/") && staticImports(f.code).some((i) => /\/ExtensionWebBundleHost$|^\.\/ExtensionWebBundleHost$/.test(i)),
    ).map((f) => f.path);
    expect(staticBundleUsers).toEqual([]);
  });

  it("reaches the card from the first screen only through a lazy import", () => {
    const shell = ALL.find((f) => f.path === "ui/AssistantCard.tsx")!;
    const body = ALL.find((f) => f.path === "ui/AssistantCardBody.tsx")!;
    expect(staticImports(shell.code).filter((i) => /AssistantCardBody|HtmlCard|assistant-html|html-runtime|html-bridge|html-actions/.test(i))).toEqual([]);
    expect(shell.code).toMatch(/lazyPage\(\(\) => import\("\.\/AssistantCardBody"\)/);
    expect(staticImports(body.code).filter((i) => /HtmlCard|html-runtime|html-bridge|html-actions/.test(i))).toEqual([]);
    expect(body.code).toMatch(/lazy\(\(\) => import\("\.\/HtmlCard"\)\)/);
    // nothing but the card itself imports the card, its bridge or its hub calls (type-only imports aside)
    const statics = ALL.filter((f) => f.path !== "ui/HtmlCard.tsx" && staticImports(f.code).some((i) => /\/HtmlCard$|html-bridge$|html-actions$/.test(i))).map((f) => f.path);
    expect(statics).toEqual([]);
  });
});
