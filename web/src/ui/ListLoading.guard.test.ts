// @vitest-environment node
// One "Loading…" line for a list still being read (docs/design/DESIGN_SYSTEM.md 3.10): ListLoading in ui/ListError.tsx,
// next to ListError. Nine lists once wrote their own, each with its own padding and size (#23791); none may again.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

const SRC = join(__dirname, "..");
const OWNER = join(__dirname, "ListError.tsx");
const LINE = /\{t\(\s*["']sidebar\.loading["']\s*\)\}/;

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    if (statSync(p).isDirectory()) return sources(p);
    return /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) ? [p] : [];
  });
}

// Read once, while the file is collected (lib/busy-motion.test.ts says why).
const SOURCES = sources(SRC).map((file) => ({ file, lines: readFileSync(file, "utf8").split("\n") }));

describe("a list's loading line", () => {
  it("is ListLoading, not written by the list", () => {
    const found = SOURCES.filter((s) => s.file !== OWNER).flatMap(({ file, lines }) =>
      lines.flatMap((line, i) => (LINE.test(line) ? [`${relative(SRC, file)}:${i + 1}`] : [])));
    expect(found, "draw ListLoading from ui/ListError.tsx instead").toEqual([]);
  });

  it("is still drawn by ListLoading itself", () => {
    expect(SOURCES.find((s) => s.file === OWNER)?.lines.some((line) => LINE.test(line))).toBe(true);
  });
});
