// The Markdown worker's boundaries: spawned only by ui/markdown-worker.ts through the Vite worker URL, never imported
// as a module by the page (so it stays lazily fetched off the first screen and idle tier), and its compile/highlight
// path carries no React and no Mermaid (Mermaid needs layout/DOM and stays in its isolated iframe, lib/mermaid-frame.ts).
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, sep } from "node:path";
import { describe, expect, it } from "vitest";

const SRC = join(__dirname, "..");
const files = (dir: string): string[] =>
  readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    return statSync(p).isDirectory() ? files(p) : /\.(ts|tsx)$/.test(f) && !/\.test\.tsx?$/.test(f) ? [p] : [];
  });
const ALL = files(SRC).map((p) => ({ path: relative(SRC, p).split(sep).join("/"), code: readFileSync(p, "utf8") }));
const read = (path: string) => ALL.find((f) => f.path === path)!.code;

describe("the Markdown worker's lazy boundary", () => {
  it("is spawned only by ui/markdown-worker.ts, through a Vite worker URL", () => {
    const spawners = ALL.filter((f) => /new Worker\(new URL\("\.\/markdown\.worker\.ts", import\.meta\.url\)/.test(f.code)).map((f) => f.path);
    expect(spawners).toEqual(["ui/markdown-worker.ts"]);
    // nothing imports the worker entry as a module
    const importers = ALL.filter((f) => /from\s+["'][^"']*\/markdown\.worker["']|import\(\s*["'][^"']*\/markdown\.worker["']\s*\)/.test(f.code)).map((f) => f.path);
    expect(importers).toEqual([]);
  });

  it("moves the Markdown parse and syntax highlighting off the main thread without React or Mermaid in its path", () => {
    const workerFiles = [
      "ui/markdown.worker.ts",
      "ui/markdown-worker-service.ts",
      "ui/markdown-compile.ts",
      "ui/markdown-rehype.ts",
      "ui/markdown-syntax.ts",
      "lib/markdown-highlight.ts",
    ];
    for (const path of workerFiles) {
      const source = read(path);
      expect(source, `${path} must not import React`).not.toMatch(/from\s+["']react(?:\/[^"']*)?["']/);
      expect(source, `${path} must not import Mermaid`).not.toMatch(/from\s+["'][^"']*mermaid[^"']*["']/);
    }
    // The page's Markdown and highlighting modules do not import lowlight's grammars or rehype-highlight statically:
    // the grammars load dynamically inside the worker (or the fallback, only when there is no Worker).
    expect(read("ui/stream/highlight.ts")).not.toMatch(/from\s+["']lowlight["']|from\s+["']rehype-highlight["']/);
    expect(read("ui/Markdown.tsx")).not.toMatch(/from\s+["']lowlight["']|from\s+["']rehype-highlight["']/);
    // Mermaid's isolated frame stays too (never a DOM-less worker)
    expect(read("lib/mermaid-frame.ts")).toMatch(/createElement\("iframe"\)/);
    expect(read("lib/mermaid-cache.ts")).toMatch(/indexedDB\?\.open/);
  });
});
