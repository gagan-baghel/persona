// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import {
  htmlTabSandbox,
  resolveRelativeMachinePath,
  rewriteHtmlForSandboxedTab,
  rewriteHtmlTabLinks,
  sandboxForTab,
} from "./html-tab-preview";
import { htmlFileViewPath, machineFileViewPath, machineLocation } from "./machine-route";

describe("HTML tab preview", () => {
  it("round-trips the machine and path through the preview route", () => {
    const path = "/reports/a #1.HTM";
    const url = new URL(htmlFileViewPath("m/1", path), "https://example.com");
    const parts = url.pathname.slice(1).split("/").map(decodeURIComponent);
    expect(parts[1]).toBe("m/1");
    expect(machineLocation(parts, url.search)).toEqual({ subview: "html", path });
  });

  it("round-trips non-HTML companion file destinations without credentials", () => {
    for (const [folder, file] of [
      ["/reports/2026", "/reports/2026/a #1.pdf"],
      [String.raw`C:\Reports`, String.raw`C:\Reports\data.json`],
    ]) {
      const target = machineFileViewPath("m/1", file);
      expect(target).not.toContain("token=");
      const url = new URL(target, "https://example.com");
      const parts = url.pathname.slice(1).split("/").map(decodeURIComponent);
      expect(parts[1]).toBe("m/1");
      expect(machineLocation(parts, url.search)).toEqual({ subview: "files", path: folder, file });
    }
  });

  it("resolves report links relative to the current file on the source machine", () => {
    expect(resolveRelativeMachinePath("/reports/daily/index.html", "../report%20one.HTM?print=1#chart")).toEqual({
      path: "/reports/report one.HTM", hash: "#chart",
    });
    expect(resolveRelativeMachinePath(String.raw`C:\Reports\daily\index.html`, "../index.html")).toEqual({
      path: String.raw`C:\Reports\index.html`, hash: "",
    });
    expect(resolveRelativeMachinePath("/reports/index.html", "#top")).toBeNull();
    expect(resolveRelativeMachinePath("/reports/index.html", "https://example.com")).toBeNull();
  });

  it("rewrites links to companion reports, downloads, and destinations outside the preview", () => {
    const raw = `<!doctype html><html><head><title>Daily report</title>
      <base href="https://example.com/"><meta http-equiv="refresh" content="0;url=https://example.com/">
      </head><body>
      <a id="report" href="daily/report.html#chart">Report</a>
      <a id="archive" href="../index.htm">Archive</a>
      <a id="pdf" href="report.pdf">PDF</a>
      <a id="section" href="#top">Jump</a>
      <a id="external" href="https://example.com/news" target="_top">News</a>
      <a id="unsafe" href="javascript:void(0)" target="_top">Invalid</a>
      </body></html>`;
    const out = rewriteHtmlForSandboxedTab(raw, "m1", "/reports/2026/index.html", (path) => `/download?path=${encodeURIComponent(path)}`);
    const doc = new DOMParser().parseFromString(out.html, "text/html");
    const link = (id: string) => doc.querySelector<HTMLAnchorElement>(`#${id}`)!;

    expect(out.title).toBe("Daily report");
    expect(doc.querySelector("base[href], meta[http-equiv=refresh]")).toBeNull();
    expect(link("report").getAttribute("href")).toBe(`${htmlFileViewPath("m1", "/reports/2026/daily/report.html")}#chart`);
    expect(link("report").target).toBe("_top");
    expect(link("archive").getAttribute("href")).toBe(htmlFileViewPath("m1", "/reports/index.htm"));
    expect(link("pdf").getAttribute("href")).toBe("/download?path=%2Freports%2F2026%2Freport.pdf");
    expect(link("pdf").target).toBe("_blank");
    expect(link("section").getAttribute("href")).toBe("about:srcdoc#top");
    expect(link("section").target).toBe("_self");
    expect(link("external").target).toBe("_blank");
    expect(link("external").rel).toBe("noopener noreferrer");
    expect(link("unsafe").hasAttribute("href")).toBe(false);
  });

  it("derives tab sandbox flags per policy while preserving top navigation and opaque origin", () => {
    expect(htmlTabSandbox).toBe(sandboxForTab({ scripts: false, network: false }));
    expect(htmlTabSandbox).toContain("allow-top-navigation-by-user-activation");
    expect(htmlTabSandbox).not.toContain("allow-scripts");
    expect(htmlTabSandbox).not.toContain("allow-same-origin");

    const withScripts = sandboxForTab({ scripts: true, network: false });
    expect(withScripts).toContain("allow-scripts");
    expect(withScripts).toContain("allow-top-navigation-by-user-activation");
    expect(withScripts).not.toContain("allow-same-origin");
  });

  it("rewrites tab links without forcing CSP headers until previewDocument applies the active policy", () => {
    const raw = `<!doctype html><html><head><title>App</title><base href="https://example.com/"></head><body><a href="next.html">Next</a><script>boot()</script></body></html>`;
    const linked = rewriteHtmlTabLinks(raw, "m1", "/app/index.html", (p) => `/dl?p=${encodeURIComponent(p)}`);
    expect(linked.html).not.toContain("Content-Security-Policy");
    expect(linked.html).toContain(htmlFileViewPath("m1", "/app/next.html"));
    expect(rewriteHtmlForSandboxedTab(raw, "m1", "/app/index.html", (p) => p, { scripts: true, network: false }).html).toContain("script-src 'unsafe-inline'");
    expect(rewriteHtmlForSandboxedTab(raw, "m1", "/app/index.html", (p) => p, { scripts: true, network: true }).html).not.toContain("Content-Security-Policy");
  });

  it("sanitizes <area> links and SVG <a xlink:href> against top-navigation and javascript: bypasses", () => {
    const raw = `<!doctype html><html><body>
      <map name="m">
        <area id="area-ext" href="https://evil.example/phish" target="_top">
        <area id="area-js" href="javascript:alert(1)" target="_top">
        <area id="area-rel" href="child.html#sec">
      </map>
      <svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">
        <a id="svg-ext" xlink:href="https://evil.example/svg" target="_top"><rect width="10" height="10"/></a>
        <a id="svg-js" xlink:href="javascript:alert(1)" target="_top"><rect width="10" height="10"/></a>
        <a id="svg-dual" href="safe.html" xlink:href="javascript:alert(2)"><rect width="10" height="10"/></a>
      </svg>
    </body></html>`;
    const out = rewriteHtmlTabLinks(raw, "m1", "/reports/index.html", (p) => `/dl?p=${encodeURIComponent(p)}`);
    const doc = new DOMParser().parseFromString(out.html, "text/html");

    const areaExt = doc.getElementById("area-ext")!;
    expect(areaExt.getAttribute("href")).toBe("https://evil.example/phish");
    expect(areaExt.getAttribute("target")).toBe("_blank");
    expect(areaExt.getAttribute("rel")).toBe("noopener noreferrer");

    const areaJs = doc.getElementById("area-js")!;
    expect(areaJs.hasAttribute("href")).toBe(false);
    expect(areaJs.hasAttribute("target")).toBe(false);

    const areaRel = doc.getElementById("area-rel")!;
    expect(areaRel.getAttribute("href")).toBe(`${htmlFileViewPath("m1", "/reports/child.html")}#sec`);
    expect(areaRel.getAttribute("target")).toBe("_top");

    const svgExt = doc.getElementById("svg-ext")!;
    expect(svgExt.getAttribute("href")).toBe("https://evil.example/svg");
    expect(svgExt.getAttribute("xlink:href")).toBeNull();
    expect(svgExt.getAttribute("target")).toBe("_blank");
    expect(svgExt.getAttribute("rel")).toBe("noopener noreferrer");

    const svgJs = doc.getElementById("svg-js")!;
    expect(svgJs.hasAttribute("href")).toBe(false);
    expect(svgJs.getAttribute("xlink:href")).toBeNull();
    expect(svgJs.hasAttribute("target")).toBe(false);

    const svgDual = doc.getElementById("svg-dual")!;
    expect(svgDual.getAttribute("href")).toBe(htmlFileViewPath("m1", "/reports/safe.html"));
    expect(svgDual.getAttribute("xlink:href")).toBeNull();
  });

  it("blocks top-navigation and unsafe schemes on forms and submit controls", () => {
    const raw = `<!doctype html><html><body>
      <form id="f-ext" action="https://evil.example/login" target="_top">
        <button id="b-ext" formaction="https://evil.example/other" formtarget="_top">Go</button>
        <input id="i-js" type="submit" formaction="javascript:alert(1)" formtarget="_parent">
      </form>
      <form id="f-js" action="javascript:alert(2)" target="_parent"></form>
      <form id="f-local"><input name="q"></form>
    </body></html>`;
    const out = rewriteHtmlTabLinks(raw, "m1", "/reports/index.html", (p) => p);
    const doc = new DOMParser().parseFromString(out.html, "text/html");

    const fExt = doc.getElementById("f-ext")!;
    expect(fExt.getAttribute("action")).toBe("https://evil.example/login");
    expect(fExt.getAttribute("target")).toBe("_blank");
    expect(fExt.getAttribute("rel")).toBe("noopener noreferrer");

    const bExt = doc.getElementById("b-ext")!;
    expect(bExt.getAttribute("formaction")).toBe("https://evil.example/other");
    expect(bExt.getAttribute("formtarget")).toBe("_blank");

    const iJs = doc.getElementById("i-js")!;
    expect(iJs.hasAttribute("formaction")).toBe(false);
    expect(iJs.getAttribute("formtarget")).toBe("_blank");

    const fJs = doc.getElementById("f-js")!;
    expect(fJs.hasAttribute("action")).toBe(false);
    expect(fJs.getAttribute("target")).toBe("_blank");

    const fLocal = doc.getElementById("f-local")!;
    expect(fLocal.hasAttribute("action")).toBe(false);
  });

  it("removes whitespace-padded meta refresh tags and strips C0 control-char href bypasses", () => {
    const raw = `<!doctype html><html><head>
      <meta http-equiv=" refresh " content="0;url=https://evil.example/">
    </head><body>
      <a id="ctrl-js" href="\u0001javascript:alert(1)" target="_top">Bad</a>
      <a id="ctrl-ext" href="\u0001\thttps://example.com/ok" target="_top">Good</a>
      <a id="mid-ctrl" href="report\u0007.html">Ctrl</a>
    </body></html>`;
    const out = rewriteHtmlTabLinks(raw, "m1", "/reports/index.html", (p) => p);
    const doc = new DOMParser().parseFromString(out.html, "text/html");

    expect(doc.querySelector("meta[http-equiv]")).toBeNull();
    const ctrlJs = doc.getElementById("ctrl-js")!;
    expect(ctrlJs.hasAttribute("href")).toBe(false);
    expect(ctrlJs.hasAttribute("target")).toBe(false);

    const ctrlExt = doc.getElementById("ctrl-ext")!;
    expect(ctrlExt.getAttribute("href")).toBe("https://example.com/ok");
    expect(ctrlExt.getAttribute("target")).toBe("_blank");
    expect(ctrlExt.getAttribute("rel")).toBe("noopener noreferrer");

    const midCtrl = doc.getElementById("mid-ctrl")!;
    expect(midCtrl.hasAttribute("href")).toBe(false);
  });
});
