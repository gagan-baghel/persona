import { describe, expect, it } from "vitest";
import { assetsIn, strategy } from "./sw-routes";
import manifestText from "../../public/manifest.webmanifest?raw";
import icon192 from "../../public/app-icon-192.png?inline";
import icon512 from "../../public/app-icon-512.png?inline";
import maskable192 from "../../public/app-icon-maskable-192.png?inline";
import maskable512 from "../../public/app-icon-maskable-512.png?inline";
import touchIcon from "../../public/apple-touch-icon.png?inline";

const origin = "https://hub.example.com";
const at = (path: string, mode = "no-cors", method = "GET", from = origin) => strategy(new URL(path, from), origin, method, mode);

describe("service worker routes", () => {
  it("serves page loads from the shell, whatever the client route", () => {
    for (const p of ["/", "/persona/new", "/s/laptop/abc", "/inbox/1?token=x", "/screen/laptop"]) expect(at(p, "navigate")).toBe("shell");
  });

  it("never touches the API, the admin page or itself", () => {
    for (const p of ["/api/v1/ws", "/api/v1/sessions", "/v1/projects", "/v1/projects/checkout/documents/refund/approved", "/api/v1/files/x.png?token=x", "/api", "/admin", "/admin/assets/a-1.js", "/sw.js"]) {
      expect(at(p)).toBe("pass");
      expect(at(p, "navigate")).toBe("pass");
    }
    expect(at("/assets/a-1.js", "cors", "POST")).toBe("pass");
    expect(at("/assets/a-1.js", "cors", "GET", "https://other.example.com")).toBe("pass");
  });

  it("passes public navigation and every standalone asset through without a shell or cache lookup", () => {
    for (const p of ["/share", "/share/" + "A".repeat(64), "/share-assets", "/share-assets/viewer-hash.js", "/share-assets/viewer-hash.css", "/public-share/index.html", "/api/public/agent-shares/" + "A".repeat(64), "/r", "/r/" + "A".repeat(43), "/review-assets", "/review-assets/main-hash.js", "/public-review/index.html", "/api/public/reviews/" + "A".repeat(43)]) {
      expect(at(p)).toBe("pass"); expect(at(p, "navigate")).toBe("pass");
    }
  });
  it("passes web_shell escape-hatch navigations directly to the hub", () => {
    expect(at("/?shell=builtin", "navigate")).toBe("pass");
    expect(at("/settings?tab=advanced&shell=builtin", "navigate")).toBe("pass");
  });

  it("keeps the diagram renderer from replacing or falling back to the app shell", () => {
    expect(at("/mermaid-frame.js", "cors")).toBe("pass");
  });

  it("passes safe UI navigations through even on deep links and after a shell reset", () => {
    expect(at("/?safe_ui=1", "navigate")).toBe("pass");
    expect(at("/kb/team%2Fmeeting?tab=details&safe_ui=1", "navigate")).toBe("pass");
    expect(at("/login/device?safe_ui=0&safe_ui=1", "navigate")).toBe("pass");
    expect(at("/?safe_ui=0", "navigate")).toBe("shell");
    expect(at("/?safe_ui=", "navigate")).toBe("shell");
    expect(at("/assets/a-1.js?safe_ui=1", "cors")).toBe("asset");
  });

  it("keeps hashed assets and the root's icons and manifest", () => {
    expect(at("/assets/main-NaR2WL1g.js", "cors")).toBe("asset");
    expect(at("/assets/KaTeX_Main-Regular-B22Nviop.woff2", "cors")).toBe("asset");
    expect(at("/manifest.webmanifest", "cors")).toBe("static");
    expect(at("/app-icon-192.png")).toBe("static");
    expect(at("/kb/x.png")).toBe("pass");
  });

  it("finds the assets a built shell loads up front", () => {
    const html = `<script type="module" crossorigin src="/assets/main-1.js"></script>
      <link rel="modulepreload" crossorigin href="/assets/react-2.js">
      <link rel="stylesheet" crossorigin href="/assets/main-3.css">
      <link rel="icon" href="/app-icon-64.png"><link rel="stylesheet" href="/assets/main-3.css">`;
    expect(assetsIn(html)).toEqual(["/assets/main-1.js", "/assets/react-2.js", "/assets/main-3.css"]);
  });

  it("reads them relative to the shell's <base> too, as the build writes them", () => {
    const html = `<base href="/" /><script type="module" crossorigin src="./assets/main-1.js"></script>
      <link rel="modulepreload" crossorigin href="./assets/react-2.js"><link rel="icon" href="app-icon-64.png">`;
    expect(assetsIn(html)).toEqual(["/assets/main-1.js", "/assets/react-2.js"]);
  });

  it("extracts startup-preload dynamic chunks from <head> while skipping deferred <body> imports and non-shell pages", () => {
    const html = `<!doctype html><html><head>
      <script type="module" crossorigin src="./assets/main-1.js"></script>
      <link rel="stylesheet" crossorigin href="./assets/styles-2.css">
      <script>(function(){var s={shared:["assets/client-3.js","assets/pwa-4.js"],app:["assets/App-5.js","assets/back-close-6.js","assets/LazyOverlay-7.css"],standalone:{screen:{module:"screen-share",files:["assets/standalone-8.js"]}},catalogs:{en:"assets/_meta.json-9.js","zh-Hans":"assets/_meta.json-10.js"}};})();</script>
    </head><body>
      <div id="root"></div>
      <script>import("./assets/fonts-99.js");</script>
    </body></html>`;
    expect(assetsIn(html)).toEqual([
      "/assets/main-1.js",
      "/assets/styles-2.css",
      "/assets/client-3.js",
      "/assets/pwa-4.js",
      "/assets/App-5.js",
      "/assets/back-close-6.js",
      "/assets/LazyOverlay-7.css",
      "/assets/standalone-8.js",
      "/assets/_meta.json-9.js",
      "/assets/_meta.json-10.js",
    ]);
    // A proxy sign-in page with no Vite static tags must never be treated as the app shell.
    expect(assetsIn(`<html><head><script>var s=["assets/fake-1.js"];</script></head><body>login</body></html>`)).toEqual([]);
  });
});

// public/manifest.webmanifest: what Chrome needs to install it, and every icon it names is there at its size.
describe("manifest", () => {
  const manifest = JSON.parse(manifestText);
  // relative to the manifest, so they hold under a sub-path too (docs/web/web.md "Subpaths")
  const files: Record<string, string> = {
    "app-icon-192.png": icon192,
    "app-icon-512.png": icon512,
    "app-icon-maskable-192.png": maskable192,
    "app-icon-maskable-512.png": maskable512,
    "apple-touch-icon.png": touchIcon,
  };
  // a PNG's width and height are big-endian at bytes 16 and 20 of its IHDR
  const pngSize = (src: string) => {
    expect(files[src], src).toMatch(/^data:image\/png;base64,/);
    const b = Uint8Array.from(atob(files[src].split(",")[1]), (c) => c.charCodeAt(0));
    const u32 = (i: number) => new DataView(b.buffer).getUint32(i);
    return `${u32(16)}x${u32(20)}`;
  };

  it("is installable", () => {
    expect(manifest).toMatchObject({ name: "Persona", start_url: "./", scope: "./", display: "standalone" });
    const sizes = (purpose: string) => manifest.icons.filter((i: { purpose: string }) => i.purpose === purpose).map((i: { sizes: string }) => i.sizes);
    expect(sizes("any")).toEqual(expect.arrayContaining(["192x192", "512x512"]));
    expect(sizes("maskable")).toEqual(expect.arrayContaining(["192x192", "512x512"]));
  });

  it("names icons that exist at their sizes", () => {
    const icons = [...manifest.icons, ...manifest.shortcuts.flatMap((s: { icons: unknown[] }) => s.icons)] as { src: string; sizes: string }[];
    for (const i of icons) expect(pngSize(i.src), i.src).toBe(i.sizes);
    expect(pngSize("apple-touch-icon.png")).toBe("180x180");
  });

  it("opens shortcuts on the client's routes", () => {
    for (const s of manifest.shortcuts) expect(s.url).toMatch(/^\.\/[a-z]/);
  });
});
