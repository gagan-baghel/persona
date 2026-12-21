// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import type { WebBundlePayload } from "../extension-web-bundle";
import { buildWebBundleDocument } from "./web-bundle-document";

const payload: WebBundlePayload = {
  digest: "sealed", revision: "1", entry: "ui/index.html",
  html: `<head lang="en"><link rel="stylesheet" href="styles/main.css"></head><body><main id="plot"></main>
    <script type="module" src="./scripts/chart.js"></script><script src="classic.js"></script></body>`,
  assets: {
    "ui/styles/fonts/chart.woff2": "data:font/woff2;base64,d09GMgAAAAA=",
    "ui/scripts/data.json": `data:application/json;base64,${btoa('{"label":"</script>"}')}`,
  },
  resources: {
    scripts: {
      "ui/scripts/chart.js": `import data from './data.json'; export { draw } from './plot.mjs';`,
      "ui/scripts/plot.mjs": `import './chart.js'; export const draw = () => import('./chart.js');`,
      "ui/classic.js": `document.querySelector('main').textContent = "</script>";`,
    },
    styles: {
      "ui/styles/main.css": `@import "./fonts/font.css"; main { filter:url(#shadow) }`,
      "ui/styles/fonts/font.css": "@font-face{font-family:Chart;src:url(./chart.woff2)}",
    },
  },
};

function build(html: string, desktop = true) {
  return buildWebBundleDocument({ ...payload, html }, "test-instance", { dark: true, vars: { "--p-ink": "white" } }, desktop);
}

function parse(html: string) {
  return new DOMParser().parseFromString(html, "text/html");
}

describe("extension DOM documents", () => {
  it.each([false, true])("bootstraps the sealed graph before page scripts with the same policy (Desktop: %s)", desktop => {
    const outer = parse(build(payload.html, desktop));
    const inner = outer.querySelector("iframe");
    if (!desktop) {
      expect(inner?.getAttribute("sandbox")).toBe("allow-scripts");
      expect(inner?.name).toMatch(/^persona-html-sandbox:/);
      expect(outer.head.querySelector("meta")?.content).toContain("frame-src 'none'");
    }
    const guest = desktop ? outer : parse(inner!.srcdoc);
    const csp = guest.head.querySelector("meta")!.content;
    for (const directive of ["default", "connect", "frame", "child", "worker", "object", "media"]) {
      expect(csp.split("; ")).toContain(`${directive}-src 'none'`);
    }
    expect(csp).toContain("base-uri 'none'; form-action 'none'");
    expect(csp.split("; ")).toContain("script-src 'unsafe-inline' blob:");
    expect(csp).not.toMatch(/unsafe-eval|https?:/);
    expect(guest.scripts).toHaveLength(3);
    const bootstrap = guest.scripts[0].textContent!;
    expect(bootstrap).toContain("module:ui/scripts/plot.mjs");
    expect(bootstrap).toContain("module:ui/scripts/data.json");
    expect(bootstrap).toContain("import 'module:ui/scripts/chart.js'");
    expect(bootstrap).not.toContain("import './chart.js'");
    expect(bootstrap).not.toMatch(/persona\.(reply|open)|jsonrpc|mcpAppsReady/);
    expect(guest.scripts[1].textContent).toBe('import "module:ui/scripts/chart.js"');
    expect(guest.scripts[2].textContent).toContain("document.querySelector");
    expect(guest.head.textContent).toContain("data:font/woff2;base64,d09GMgAAAAA=");
    expect(guest.head.textContent).toContain("url(#shadow)");
    expect(guest.head.textContent).toContain("--p-ink:white");
    expect(guest.querySelector("[src], [href]")).toBeNull();
  });

  it.each([
    `<script src="missing.js"></script>`, `<img src="https://example.com/icon.png">`,
    `<script type="module">import "//example.com/app.js"</script>`, `<style>@import "https://example.com/app.css";</style>`,
    `<style>body{background:url(ws://example.com/asset)}</style>`, `<img src="../icon.png">`,
    `<script>import(variable)</script>`, `<script>import("data:text/javascript,1")</script>`,
    `<script type="module" src="blob:null/f0d92244-68be-4700-9b0e-ac37dc06d8cc"></script>`,
    `<script type="module">import "blob:https://hub.example/script"</script>`,
  ])("rejects unsealed references in %s", html => {
    expect(() => build(html)).toThrow();
  });

  it("drops navigation, prefetch and replacement policy before parsing in the live document", () => {
    const doc = parse(build(`<base href="https://example.com"><meta http-equiv="refresh" content="0;url=https://example.com">
      <iframe srcdoc="other"></iframe><a href="//example.com" ping="//example.com">Link</a><link rel="preconnect" href="//example.com">`));
    expect(doc.querySelector("[href], [ping], iframe, base, link, meta[http-equiv=refresh]")).toBeNull();
  });
});
