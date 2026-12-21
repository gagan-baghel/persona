/// <reference types="node" />
// Chat thumbnails load with a picture. The image viewer's code and words load when a picture is opened
// (LazyImageViewer.tsx).
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import early from "../../i18n/early-namespaces.json";
import startup from "../../i18n/startup-namespaces.json";

const read = (file: string) => readFileSync(new URL(file, import.meta.url), "utf8");
const staticViewer = /^import\s+(?!type\b)[^;]*from\s+["'](\.\/|\.\.\/chat\/)ImageViewer["']/m;

describe("the image viewer boundary", () => {
  it("keeps the viewer out of the thumbnails' static imports and its namespace out of startup", () => {
    for (const file of ["./TurnImages.tsx", "./AttachedPhotos.tsx", "./InlinePhotos.tsx"]) {
      const source = read(file);
      expect(source, file).not.toMatch(staticViewer);
      expect(source, file).toMatch(/from\s+["']\.\/LazyImageViewer["']/);
    }
    const lazy = read("./LazyImageViewer.tsx");
    expect(lazy).toMatch(/lazyOverlay\(\(\) => import\("\.\/ImageViewer"\)\.then\(\(m\) => m\.ImageViewer\)\)/);
    expect(lazy).toMatch(/lazyOverlay\(\(\) => import\("\.\/ImageViewer"\)\.then\(\(m\) => m\.ChatImageViewer\)\)/);
    expect(startup).not.toContain("chat-imageviewer");
    // the thumbnails' own words left startup too: the photo blocks load as a chunk of their own (LazyPhotos.tsx), and their
    // words with the rest of the catalog (#23435)
    expect(startup).not.toContain("chat-attachedphotos.photo");
    expect(startup).not.toContain("chat-steps");
    expect(startup).not.toContain("chat-steps.view_image");
    expect(early).toContain("chat-steps.view_image");
  });

  it("keeps the viewer out of the idle extension view", () => {
    expect(read("../extensions/ViewBody6.tsx")).not.toMatch(staticViewer);
    expect(read("../extensions/ViewBody6.tsx")).toMatch(/lazyPage\(\(\) => import\("\.\.\/chat\/ImageViewer"\)\.then\(\(m\) => m\.ImageViewer\)\)/);
  });

  it("leaves the image editor's geometry without the viewer's zoom", () => {
    expect(read("../../lib/image-edit.ts")).not.toMatch(/from\s+["']\.\/image-zoom["']/);
    expect(read("../../lib/image-fit.ts")).not.toMatch(/^import\s+(?!type\b)/m);
  });

  it("preloads the editor with an opened viewer and shows progress if the first edit waits", () => {
    const source = read("./ImageViewer.tsx");
    expect(source).toContain('const ImageEditor = lazyPage(() => import("./ImageEditor").then((m) => m.ImageEditor));');
    expect(source).toContain("if (attach) void ImageEditor.preload().catch(() => {});");
    expect(source).toContain("data-editor-loading");
  });

  it("resolves the dynamic imports to the existing components", async () => {
    const m = await import("./ImageViewer");
    expect(typeof m.ImageViewer).toBe("function");
    expect(typeof m.ChatImageViewer).toBe("function");
  });
});
