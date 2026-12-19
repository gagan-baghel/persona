// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import references from "../../../../spec/fixtures/web-bundle-references.json";
import { buildVerifiedBundleAssets, detectImageMediaType, normalizeBundleAssetPath, relativeAssets, resolveBundlePath, verifyBundleImageDataUrl, workerResources } from "./bundle-assets";
import { frameMessageFits, guestEvent } from "./host";
import {
  ACTION_BYTES_MOST, BUNDLE_ASSETS_COUNT_MOST, BUNDLE_PAYLOAD_BYTES_MOST, LIMITS_CARD, LIMITS_EXTENSION_WEB,
  QUERY_REQUEST_BYTES_MOST, QUERY_RESPONSE_BYTES_MOST,
} from "./limits";
import { BODY_ID } from "./protocol";
import { drawnAttr, frameCsp, LimitError, safeCss, Sanitizer } from "./sanitize";

// Minimal valid 1x1 PNG, JPEG header, and WebP RIFF header payloads.
const VALID_PNG_DATA_URL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+X2dcAAAAASUVORK5CYII=";
const VALID_JPEG_DATA_URL = "data:image/jpeg;base64,/9j/4AAQSkZJRgABAQEASABIAAD/2wBDAP//////////////////////////////////////////////////////////////////////////////////////wgALCAABAAEBAREA/8QAFBABAAAAAAAAAAAAAAAAAAAAAP/aAAgBAQABPxA=";
const VALID_WEBP_DATA_URL = "data:image/webp;base64,UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA=";

describe("bundle asset path normalization and raster verification", () => {
  it.each(references)("matches the seal for $ref", ({ ref, path }) => {
    expect(normalizeBundleAssetPath(ref)).toBe(path);
    expect(resolveBundlePath("chunks/index.js", ref)).toBe(path && `chunks/${path}`);
  });

  it("normalizes clean relative bundle paths and rejects traversal, schemes, and queries", () => {
    expect(normalizeBundleAssetPath("assets/tiles/5m.png")).toBe("assets/tiles/5m.png");
    expect(normalizeBundleAssetPath("./assets/tiles/5m.png")).toBe("assets/tiles/5m.png");
    expect(normalizeBundleAssetPath("assets/./tiles/5m.webp")).toBe("assets/tiles/5m.webp");

    for (const bad of [
      "",
      "/",
      "/etc/passwd",
      "../secret.png",
      "assets/../../secret.png",
      "assets\\tiles\\5m.png",
      "https://example.com/5m.png",
      "http://127.0.0.1/5m.png",
      "data:image/png;base64,AAAA",
      "javascript:alert(1)",
      "blob:https://example.com/1",
      "assets/tiles/5m.png?v=1",
      "assets/tiles/5m.png#frag",
      "assets/tiles/5m\u0000.png",
    ]) {
      expect(normalizeBundleAssetPath(bad), bad).toBeNull();
    }
  });

  it("verifies PNG, JPEG, and WebP magic bytes and rejects spoofed or active image data URLs", () => {
    expect(verifyBundleImageDataUrl(VALID_PNG_DATA_URL)).toBe(VALID_PNG_DATA_URL);
    expect(verifyBundleImageDataUrl(VALID_JPEG_DATA_URL)).toBe(VALID_JPEG_DATA_URL);
    expect(verifyBundleImageDataUrl(VALID_WEBP_DATA_URL)).toBe(VALID_WEBP_DATA_URL);

    expect(verifyBundleImageDataUrl("data:image/svg+xml;base64,PHN2Zz48c2NyaXB0Pjwvc2NyaXB0Pjwvc3ZnPg==")).toBeNull();
    // Spoofed media type (PNG header claiming JPEG, or HTML claiming PNG)
    expect(verifyBundleImageDataUrl("data:image/jpeg;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAAB")).toBeNull();
    expect(verifyBundleImageDataUrl("data:image/png;base64,PGh0bWw+PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0PjwvaHRtbD4=")).toBeNull();
    // Size cap enforced
    expect(verifyBundleImageDataUrl(VALID_PNG_DATA_URL, 32)).toBeNull();
  });

  it("detects exact image media types from raw byte headers", () => {
    expect(detectImageMediaType(new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]))).toBe("image/png");
    expect(detectImageMediaType(new Uint8Array([0xff, 0xd8, 0xff, 0xe0]))).toBe("image/jpeg");
    expect(detectImageMediaType(new Uint8Array([0x52, 0x49, 0x46, 0x46, 0, 0, 0, 0, 0x57, 0x45, 0x42, 0x50]))).toBe("image/webp");
    expect(detectImageMediaType(new Uint8Array([0x3c, 0x73, 0x76, 0x67]))).toBeNull();
  });

  it("builds a bounded verified map and drops unverified or oversized entries fail-closed", () => {
    const map = buildVerifiedBundleAssets(
      {
        "./assets/tiles/5m.png": VALID_PNG_DATA_URL,
        "assets/tiles/7p.webp": VALID_WEBP_DATA_URL,
        "../escape.png": VALID_PNG_DATA_URL,
        "assets/evil.svg": "data:image/svg+xml;base64," + btoa(`<svg onload="alert(1)"/>`),
        "assets/spoof.png": "data:image/png;base64,PGh0bWw+PC9odG1sPg==",
      },
      { maxImageBytes: 4096, maxTotalBytes: 8192, maxCount: 10 },
    );
    expect([...map.keys()]).toEqual(["assets/tiles/5m.png", "assets/tiles/7p.webp"]);
    expect(map.get("assets/tiles/5m.png")).toBe(VALID_PNG_DATA_URL);
    expect(map.get("assets/tiles/7p.webp")).toBe(VALID_WEBP_DATA_URL);
  });
});

describe("sealed modern build resources", () => {
  const data = (type: string, value: string) => `data:${type};base64,${btoa(value)}`;
  const svg = data("image/svg+xml", `<svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0" fill="url(#sky)"/></svg>`);
  const font = data("font/woff2", "wOF2\0\x01\0\0");
  const chart = data("application/json", `{"points":[1,2]}`);
  const entry = "nested/index.html";
  const assets = buildVerifiedBundleAssets(relativeAssets({
    "nested/assets/sun.svg": svg,
    "nested/assets/ui.woff2": font,
    "nested/assets/ui.woff": data("font/woff", "wOFF\0\x01\0\0"),
    "nested/assets/icon.gif": data("image/gif", "GIF87a"),
    "nested/assets/icon.avif": data("image/avif", "\0\0\0\x18ftypmif1\0\0\0\0mif1avif"),
    "nested/assets/chart.json": chart,
    "other/sun.svg": svg,
  }, entry));

  it("keeps image, font and JSON data in their own sinks and resolves from each file's directory", () => {
    expect(assets.size).toBe(6);
    expect(drawnAttr("img", "", "src", "./assets/sun.svg", { bundleAssets: assets })).toBe(svg);
    for (const path of ["assets/ui.woff", "assets/ui.woff2", "assets/chart.json", "assets/SUN.svg", "other/sun.svg"]) {
      expect(drawnAttr("img", "", "src", path, { bundleAssets: assets })).toBeNull();
    }
    const resources = workerResources(entry, {
      scripts: { "nested/assets/index.js": `import "./chart.mjs"`, "other/sibling.js": "denied", "nested/icon.svg": "denied" },
      styles: { "nested/assets/index.css": `@font-face{font-family:local;src:url('./ui.woff2')}main{background:url(sun.svg)}` },
    }, assets);
    expect(Object.keys(resources.scripts!)).toEqual(["assets/index.js"]);
    expect(resources.json).toEqual({ "assets/chart.json": `{"points":[1,2]}` });
    expect(resolveBundlePath("./assets/index.js", "./chart.mjs")).toBe("assets/chart.mjs");
    for (const name of ["/x.js", "../x.js", "https://example.com/x.js", "//example.com/x.js", "%2e%2e/x.js"]) {
      expect(resolveBundlePath("assets/index.js", name)).toBeNull();
    }
    const css = safeCss(resources.styles!["assets/index.css"], false, assets);
    expect(css).toContain(`@font-face{font-family:local;src:url("${font}")}`);
    expect(css).toContain(`background:url("${svg}")`);
    expect(frameCsp("nonce", "extension_web")).toContain("font-src data:");
    expect(frameCsp("nonce", "extension_web")).toContain("connect-src 'none'");
    expect(frameCsp("nonce")).toContain("font-src 'none'");
    expect(safeCss(`@font-face{src:url(assets/ui.woff2)}main{background:url(assets/sun.svg)}`, false)).toBe("main{background:none}");
    expect(safeCss(`main{background:url(assets/chart.json);mask:url(https://example.com/x)}`, false, assets)).toBe("main{background:none;mask:none}");
  });

  it("rejects mismatched names, signatures, active SVG and invalid JSON", () => {
    expect(buildVerifiedBundleAssets({
      "icon.png": svg, "app.js": VALID_PNG_DATA_URL, "bad.woff": font, "bad.woff2": data("font/woff2", "alert(1)"),
      "bad.avif": data("image/avif", "\0\0\0\x10ftypmp42\0\0\0\0"), "bad.gif": data("image/gif", "GIF"),
      "bad.json": data("application/json", "{};alert(1)"), "bad.svg": data("image/svg+xml", `<svg><use href="https://example.com/icon.svg"/></svg>`),
      "script.svg": data("image/svg+xml", `<svg><script>alert(1)</script></svg>`),
      "event.svg": data("image/svg+xml", `<svg onload="alert(1)"/>`), "object.svg": data("image/svg+xml", `<svg><foreignObject/></svg>`),
      "css.svg": data("image/svg+xml", `<svg><path style="fill:url(//example.com/image)"/></svg>`),
    }).size).toBe(0);
  });

  it("caps the verified table and bounds CSS expansion independently of the encoded page", () => {
    const images = { "a.png": VALID_PNG_DATA_URL, "b.png": VALID_PNG_DATA_URL };
    expect(buildVerifiedBundleAssets(images, { maxCount: 1 }).size).toBe(1);
    expect(buildVerifiedBundleAssets(images, { maxTotalBytes: VALID_PNG_DATA_URL.length }).size).toBe(1);
    const large = data("image/png", "\x89PNG\r\n\x1a\n" + "x".repeat(1700 * 1024));
    const table = buildVerifiedBundleAssets({ "large.png": large });
    expect(table.get("large.png")).toBe(large);
    expect(() => safeCss("main{background:url(large.png),url(large.png)}", false, table)).toThrow(LimitError);
  });
});

describe("Tier 1 extension Web sanitizer enhancements", () => {
  it("maps allowlisted local bundle image paths to verified data URLs while still blocking external URLs", () => {
    const assets = buildVerifiedBundleAssets({ "assets/tiles/5m.png": VALID_PNG_DATA_URL });
    const s = new Sanitizer({ limits: LIMITS_EXTENSION_WEB, bundleAssets: assets });
    const out = s.clean([
      ["t", BODY_ID, 0, [10, "img", [["src", "./assets/tiles/5m.png"], ["alt", "5m"]], [], "", {}]],
      ["t", BODY_ID, 0, [11, "img", [["src", "https://evil.example/5m.png"], ["alt", "evil"]], [], "", {}]],
      ["t", BODY_ID, 0, [12, "img", [["src", "assets/tiles/unlisted.png"], ["alt", "missing"]], [], "", {}]],
    ]);
    expect(out).toEqual([
      ["t", BODY_ID, 0, [10, "img", "", [["src", VALID_PNG_DATA_URL], ["alt", "5m"]], [], {}]],
      ["t", BODY_ID, 0, [11, "img", "", [["alt", "evil"]], [], {}]],
      ["t", BODY_ID, 0, [12, "img", "", [["alt", "missing"]], [], {}]],
    ]);
  });

  it("allows safe popover attributes with validated values while preserving zero-egress rules", () => {
    expect(drawnAttr("div", "", "popover", "auto")).toBe("auto");
    expect(drawnAttr("div", "", "popover", "manual")).toBe("manual");
    expect(drawnAttr("div", "", "popover", "")).toBe("");
    expect(drawnAttr("div", "", "popover", "evil")).toBeNull();
    expect(drawnAttr("button", "", "popovertarget", "tile-tip")).toBe("tile-tip");
    expect(drawnAttr("button", "", "popovertargetaction", "toggle")).toBe("toggle");
    expect(drawnAttr("button", "", "popovertargetaction", "navigate")).toBeNull();
  });

  it("keeps sealed file, encoded load and per-call bridge limits separate from chat cards", () => {
    expect(LIMITS_CARD.htmlBytesMost).toBe(64 * 1024);
    expect(LIMITS_EXTENSION_WEB.htmlBytesMost).toBe(2 * 1024 * 1024);
    expect(BUNDLE_ASSETS_COUNT_MOST).toBe(256);
    expect(BUNDLE_PAYLOAD_BYTES_MOST).toBeGreaterThan(6 * LIMITS_EXTENSION_WEB.htmlBytesMost);
    expect(ACTION_BYTES_MOST).toBe(16 * 1024);
    expect(QUERY_REQUEST_BYTES_MOST).toBe(64 * 1024);
    expect(QUERY_RESPONSE_BYTES_MOST).toBe(512 * 1024);
  });

  it("uses higher resource budgets for extension_web while still enforcing hard caps", () => {
    // Card profile rejects > 4000 nodes; extension_web accepts 4500 nodes and still rejects past 8000.
    const cardSan = new Sanitizer();
    const batch4500 = Array.from({ length: 4500 }, (_, i) => ["t", BODY_ID, 0, [100 + i, "span", [], [], "", {}]]);
    expect(() => cardSan.clean(batch4500)).toThrow(LimitError);

    const extSan = new Sanitizer({ limits: LIMITS_EXTENSION_WEB });
    expect(() => extSan.clean(batch4500)).not.toThrow();
    const overflow = Array.from({ length: LIMITS_EXTENSION_WEB.nodesMost - 4500 + 1 }, (_, i) => [
      "t", BODY_ID, 0, [10_000 + i, "span", [], [], "", {}],
    ]);
    expect(() => extSan.clean(overflow)).toThrow(LimitError);
    expect(LIMITS_EXTENSION_WEB.htmlBytesMost).toBeGreaterThan(LIMITS_CARD.htmlBytesMost);
  });

  it("gates pointer hover & blur events behind allowHover while validating safe click/key metadata", () => {
    const known = { has: (id: number) => id === 10 || id === 20 };
    // Assistant card mode (allowHover omitted/false): hover events are rejected
    expect(guestEvent({ type: "pointerenter", target: 10 }, known)).toBeNull();
    expect(guestEvent({ type: "pointerleave", target: 10 }, known)).toBeNull();
    expect(guestEvent({ type: "blur", target: 10 }, known)).toBeNull();

    // Extension Web mode (allowHover true): hover events and safe relatedTarget/pointerType pass
    expect(guestEvent({ type: "pointerenter", target: 10, relatedTarget: 20, pointerType: "mouse" }, known, { allowHover: true })).toEqual({
      type: "pointerenter",
      target: 10,
      relatedTarget: 20,
      pointerType: "mouse",
    });
    // Unknown relatedTarget is dropped rather than trusted
    expect(guestEvent({ type: "pointerenter", target: 10, relatedTarget: 999, pointerType: "pen" }, known, { allowHover: true })).toEqual({
      type: "pointerenter",
      target: 10,
      pointerType: "pen",
    });
    expect(guestEvent({ type: "keydown", target: 10, key: "ArrowRight", code: "ArrowRight", repeat: true }, known, { allowHover: true })).toEqual({
      type: "keydown",
      target: 10,
      key: "ArrowRight",
      code: "ArrowRight",
      repeat: true,
    });
    expect(guestEvent({ type: "click", target: 10, button: 0, shiftKey: true }, known, { allowHover: true })).toEqual({
      type: "click",
      target: 10,
      button: 0,
      shiftKey: true,
    });
    expect(frameMessageFits({ n: "a", ev: { type: "pointerenter", target: 10, relatedTarget: 20, pointerType: "mouse" } })).toBe(true);
    expect(frameMessageFits({ n: "a", ev: { type: "pointerenter", target: 10, clientX: 120 } })).toBe(false);
  });
});
