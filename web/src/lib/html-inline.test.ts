// @vitest-environment jsdom
import { Blob as NodeBlob } from "node:buffer";
import { describe, expect, it, vi } from "vitest";
import { INLINE_LIMITS, inlineSiblings, type ReadFile } from "./html-inline";

// jsdom's Blob has no text(), which the inliner reads style sheets with: Node's Blob stands in for it.
const files = (entries: Record<string, string>): ReadFile => async (path) => (path in entries ? (new NodeBlob([entries[path]]) as unknown as Blob) : null);

describe("a previewed page's style sheets beside it", () => {
  it("overlaps up to four independent media reads and shares a repeated image", async () => {
    let active = 0;
    let peak = 0;
    const read = vi.fn(async () => {
      peak = Math.max(peak, ++active);
      await Promise.resolve();
      active--;
      return new Blob(["image"], { type: "image/png" });
    });
    const page = [1, 2, 3, 1, 4, 5, 6].map(id => `<img src="${id}.png">`).join("");
    const result = await inlineSiblings(page, "/site/index.html", read);
    expect(peak).toBeGreaterThan(1);
    expect(peak).toBeLessThanOrEqual(4);
    expect(read).toHaveBeenCalledTimes(6);
    expect(result.html.match(/data:image\/png/g)).toHaveLength(7);
  });
  it("aborts a pending image conversion when its preview closes", async () => {
    const closed = new AbortController();
    const abort = vi.spyOn(FileReader.prototype, "abort");
    const convert = FileReader.prototype.readAsDataURL;
    const start = vi.spyOn(FileReader.prototype, "readAsDataURL").mockImplementation(function (this: FileReader, blob) {
      convert.call(this, blob);
      closed.abort();
    });
    try {
      const read = vi.fn(async () => new Blob(["a"], { type: "image/png" }));
      const result = inlineSiblings('<img src="logo.png">', "/site/index.html", read, closed.signal);
      await expect(result).rejects.toMatchObject({ name: "AbortError" });
      expect(abort).toHaveBeenCalledTimes(1);
    } finally { start.mockRestore(); abort.mockRestore(); }
  });

  it("charges the encoded size of every CSS background using a shared image", async () => {
    const original = INLINE_LIMITS.totalBytes;
    try {
      INLINE_LIMITS.totalBytes = "data:image/png;base64,YQ==".length;
      const read = vi.fn(async () => new Blob(["a"], { type: "image/png" }));
      const css = ".a{background:url(a.png)}.b{background:url(a.png)}";
      const result = await inlineSiblings(`<style>${css}</style>`, "/site/index.html", read);
      expect(result.html).toContain('.a{background:url("data:image/png;base64,YQ==")}.b{background:url(a.png)}');
      expect(read).toHaveBeenCalledTimes(1);
      expect(result.missing).toBe(1);
    } finally { INLINE_LIMITS.totalBytes = original; }
  });

  it("charges repeated placements and passes the remaining page budget to each read", async () => {
    const original = INLINE_LIMITS.totalBytes;
    try {
      INLINE_LIMITS.totalBytes = 8;
      const read = vi.fn(files({ "/site/a.js": "aaaa", "/site/b.js": "bb" }));
      const page = ["a", "b", "a"].map(name => `<script src="${name}.js"></script>`).join("");
      const result = await inlineSiblings(page, "/site/index.html", read);
      expect(result.html.match(/aaaa/g)).toHaveLength(1);
      expect(read.mock.calls).toEqual([["/site/a.js", 8], ["/site/b.js", 4]]);
      expect(result.missing).toBe(1);
    } finally { INLINE_LIMITS.totalBytes = original; }
  });

  it("keeps the media a linked style sheet is limited to", async () => {
    const read = files({ "/site/print.css": "body{display:none}", "/site/wide.css": "main{width:80%}", "/site/all.css": "p{margin:0}" });
    const page = `<html><head>
      <link rel="stylesheet" href="print.css" media="print">
      <link rel="stylesheet" href="wide.css" media="(min-width: 900px)">
      <link rel="stylesheet" href="all.css">
    </head><body><p>hi</p></body></html>`;
    const { html } = await inlineSiblings(page, "/site/index.html", read);
    const doc = new DOMParser().parseFromString(html, "text/html");
    const styles = [...doc.querySelectorAll("style")].map((s) => [s.textContent, s.getAttribute("media")]);
    expect(styles).toEqual([
      ["body{display:none}", "print"],
      ["main{width:80%}", "(min-width: 900px)"],
      ["p{margin:0}", null],
    ]);
  });

  it("inlines an imported style sheet exactly as it is", async () => {
    const imported = `.tier::after{content:"$$$"}\n.price::before{content:"$&"}\n.a::after{content:"$'"}\n.b::after{content:"$\`"}`;
    const read = files({ "/site/tier.css": imported });
    const { html } = await inlineSiblings(`<style>@import "tier.css";\np{margin:0}</style><p>x</p>`, "/site/index.html", read);
    const doc = new DOMParser().parseFromString(html, "text/html");
    expect(doc.querySelector("style")?.textContent).toBe(`${imported}\np{margin:0}`);
  });

  it("preserves @import media, supports, and layer conditions and escapes </style> inside inlined sheets", async () => {
    const read = files({
      "/site/print.css": "body{display:none}",
      "/site/dark.css": "html{background:#000}",
      "/site/layered.css": ".btn{color:red}",
      "/site/tricky.css": `.note::after{content:"</style><div id=leaked>x</div>"}`,
    });
    const page = `<html><head>
      <link rel="stylesheet" href="tricky.css">
      <style>
        @import "print.css" print;
        @IMPORT url("dark.css") supports(display: grid) screen and (prefers-color-scheme: dark);
        @import "layered.css" layer(components);
      </style>
    </head><body><p>ok</p></body></html>`;
    const { html } = await inlineSiblings(page, "/site/index.html", read);
    const doc = new DOMParser().parseFromString(html, "text/html");
    expect(doc.getElementById("leaked")).toBeNull();
    const styles = [...doc.querySelectorAll("style")].map((s) => s.textContent ?? "");
    expect(styles[0]).toContain("<\\/style");
    expect(styles[1]).toContain("@media print {\nbody{display:none}\n}");
    expect(styles[1]).toContain("@media screen and (prefers-color-scheme: dark) {\n@supports (display: grid) {\nhtml{background:#000}\n}\n}");
    expect(styles[1]).toContain("@layer components {\n.btn{color:red}\n}");
  });

  it("keeps imported CSS url() resolution scoped to each sheet's folder without falling back to the parent folder", async () => {
    const requested: string[] = [];
    const entries: Record<string, string> = {
      "/site/css/theme.css": ".hero{background:url(logo.png)}.icon{background:url(found.png)}",
      "/site/css/found.png": "sub-png",
      "/site/logo.png": "wrong-parent-png",
    };
    const read: ReadFile = async (path) => {
      requested.push(path);
      return path in entries ? (new NodeBlob([entries[path]]) as unknown as Blob) : null;
    };
    const res = await inlineSiblings(`<style>@import "css/theme.css";</style>`, "/site/index.html", read);
    const doc = new DOMParser().parseFromString(res.html, "text/html");
    const css = doc.querySelector("style")?.textContent ?? "";
    // /site/css/logo.png is missing; it must stay url(logo.png) and never pull /site/logo.png from the parent folder
    expect(requested).toEqual(["/site/css/theme.css", "/site/css/logo.png", "/site/css/found.png"]);
    expect(css).toContain("url(logo.png)");
    expect(css).toContain('url("data:image/png;base64,');
    expect(res.loaded).toBe(2);
    expect(res.missing).toBe(1);
  });

  it("matches mixed-case link rel, input type, and inline style URL() attributes and trims unquoted url() whitespace", async () => {
    const read = files({
      "/site/app.css": ".a{background:url( bg.png )}.b{background:url(bg.png)}",
      "/site/favicon.ico": "ico",
      "/site/bg.png": "png",
      "/site/btn.png": "btn",
    });
    const page = `<html><head>
      <link rel="Stylesheet" href="app.css">
      <link rel="Shortcut ICON" href="favicon.ico">
    </head><body>
      <div style="background-image: URL( bg.png )"></div>
      <input type="IMAGE" src="btn.png">
    </body></html>`;
    const res = await inlineSiblings(page, "/site/index.html", read);
    const doc = new DOMParser().parseFromString(res.html, "text/html");
    expect(doc.querySelector("style")?.textContent).toMatch(/\.a\{background:url\("data:image\/png;base64,[^"]+"\)\}\.b\{background:url\("data:image\/png;base64,[^"]+"\)\}/);
    expect(doc.querySelector('link[rel="Shortcut ICON"]')?.getAttribute("href")).toMatch(/^data:image\/x-icon;base64,/);
    expect(doc.querySelector("div")?.getAttribute("style")).toMatch(/^background-image: url\("data:image\/png;base64,[^"]+"\)$/);
    expect(doc.querySelector("input")?.getAttribute("src")).toMatch(/^data:image\/png;base64,/);
    expect(res.loaded).toBe(4);
    expect(res.missing).toBe(0);
  });
});
