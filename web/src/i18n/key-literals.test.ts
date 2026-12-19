// @vitest-environment node
// Client keys begin with a literal namespace (#23435). The build reads the first screen's compiled code for key
// literals ("ns.name…") to decide which words ship with it (src/startup-preload.ts startupGaps and startupSurplus):
// a key whose namespace is computed at run time (t(`${ns}.title`), t(prefix + "_x")) would be invisible to both, so
// the first screen could show it as a raw key, or carry words it never reads. A whole key in a variable is fine: its
// literal is somewhere in the code. The admin UI is outside this: its catalog is its own.
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

const SRC = join(__dirname, "..");

function sources(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const path = join(dir, e.name);
    if (e.isDirectory()) return e.name === "admin" || e.name === "node_modules" ? [] : sources(path);
    return /\.(ts|tsx)$/.test(e.name) && !/\.test\.tsx?$|\.d\.ts$/.test(e.name) ? [path] : [];
  });
}

/** Calls of t() or hasKey() whose key starts with something other than a literal: an interpolation or a variable. */
const COMPUTED = /\b(t|hasKey)\(\s*(`\$\{|[A-Za-z_$][\w$.]*\s*\+)/g;

describe("client i18n keys", () => {
  it("begin with a literal namespace, so the build can see which ones the first screen reads", () => {
    const found: string[] = [];
    for (const file of sources(SRC)) {
      const text = readFileSync(file, "utf8");
      for (const m of text.matchAll(COMPUTED)) {
        const line = text.slice(0, m.index).split("\n").length;
        found.push(`${relative(SRC, file)}:${line}`);
      }
    }
    expect(found, "write the namespace first, t(`ns.${name}`), or pass a whole key from a literal").toEqual([]);
  });

  it("catches a computed namespace and lets literal ones through", () => {
    const hits = (code: string) => [...code.matchAll(COMPUTED)].length;
    expect(hits("t(`${ns}.title`); hasKey(prefix + '_x'); t(base + \".ok\")")).toBe(3);
    expect(hits("t(`page.${name}`); t(\"page.ok\"); t(key); t(key, { count }); hasKey(`page.${k}_other`)")).toBe(0);
  });
});
