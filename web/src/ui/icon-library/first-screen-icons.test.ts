/// <reference types="node" />
// The first screen's icons (first-screen-icons.json "icons") are in nodes.ts; every other icon loads after it
// (nodes-rest.ts). An icon the first screen draws that is not in the list is an empty frame for a moment. This walks
// the first screen's modules as startup-preload counts them (main.tsx's static imports, the App page, the standalone
// pages and the two startup helpers), following static imports only, and collects the icon names their code writes as
// string literals. A name found there and not in "icons" must be in "later", the names known to load after the first
// screen. "later" only shrinks: a new name goes into "icons"; a name the code no longer writes leaves "later"; and its
// length may not grow past LATER_MOST, which goes down with it.
import { existsSync, readFileSync } from "node:fs";
import { dirname, join, relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import ts from "typescript";
import { describe, expect, it } from "vitest";
import { standalonePages } from "../../startup-preload";

/** The most names "later" may hold: lower it when the list shrinks, never raise it. */
const LATER_MOST = 70;

const SRC = fileURLToPath(new URL("../../", import.meta.url));
const ROOTS = [
  "main.tsx", "App.tsx", "ui/extension-theme-provider.tsx", "lib/pwa.ts", "lib/back-close.ts", "lib/error-reports-start.ts", "modules/standalone.ts",
  ...standalonePages().map(({ module }) => `modules/${module}/standalone.tsx`),
];
/** Files whose strings are not drawn icons: the library's own tables, the extension vocabularies (every word an
 *  extension may use), and route and shortcut names that happen to spell an icon's name. Their imports are walked. */
const NOT_DRAWN = [
  "ui/icon-library/", "ui/icons.tsx", "admin/icons.tsx",
  "views/extensions/icon-map.ts", "lib/extension-ui-slots.ts", "lib/extension-wire.ts", "lib/extension-ui.ts",
  "lib/router.ts", "lib/shortcuts.ts", "lib/tracks.ts",
];

type Meta = { name: string; aliases: string[] };
const meta = JSON.parse(readFileSync(new URL("./icons.json", import.meta.url), "utf8")) as Meta[];
const list = JSON.parse(readFileSync(new URL("./first-screen-icons.json", import.meta.url), "utf8")) as { icons: string[]; later: string[] };
const names = new Map<string, string[]>();
for (const m of meta) for (const n of [m.name, ...m.aliases]) names.set(n, [...(names.get(n) ?? []), m.name]);

function resolveImport(from: string, spec: string): string | undefined {
  if (!spec.startsWith(".")) return undefined;
  const base = resolve(dirname(from), spec);
  return [base, `${base}.ts`, `${base}.tsx`, join(base, "index.ts"), join(base, "index.tsx")].find((p) => /\.tsx?$/.test(p) && existsSync(p));
}

/** Each first-screen module's path and the icon names its code writes. */
function firstScreenNames(): Map<string, Set<string>> {
  const found = new Map<string, Set<string>>();
  const seen = new Set<string>();
  const queue = ROOTS.map((r) => join(SRC, r));
  while (queue.length) {
    const file = queue.pop()!;
    if (seen.has(file)) continue;
    seen.add(file);
    const text = readFileSync(file, "utf8");
    const source = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, false, file.endsWith(".tsx") ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
    const rel = relative(SRC, file).split(sep).join("/"); // with "/" on every OS, as NOT_DRAWN is written (#32505)
    const scan = !NOT_DRAWN.some((p) => rel.startsWith(p));
    const here = new Set<string>();
    const visit = (node: ts.Node) => {
      if (ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) {
        const typeOnly = ts.isImportDeclaration(node) ? node.importClause?.isTypeOnly : node.isTypeOnly;
        const spec = node.moduleSpecifier && ts.isStringLiteral(node.moduleSpecifier) ? node.moduleSpecifier.text : undefined;
        const target = spec && !typeOnly ? resolveImport(file, spec) : undefined;
        if (target) queue.push(target);
        return;
      }
      if (ts.isLiteralTypeNode(node) || ts.isImportTypeNode(node)) return;
      if (scan && (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node))) for (const n of names.get(node.text) ?? []) here.add(n);
      ts.forEachChild(node, visit);
    };
    visit(source);
    if (here.size) found.set(rel, here);
  }
  return found;
}

describe("the first screen's icons", () => {
  const found = firstScreenNames();
  const named = new Set([...found.values()].flatMap((s) => [...s]));
  const where = (n: string) => [...found].filter(([, s]) => s.has(n)).map(([f]) => f).slice(0, 3).join(", ");

  it("are in first-screen-icons.json, or among the names known to load later", () => {
    const icons = new Set(list.icons);
    const later = new Set(list.later);
    const missing = [...named].filter((n) => !icons.has(n) && !later.has(n)).sort();
    expect(missing.map((n) => `${n} (${where(n)})`), "add these to first-screen-icons.json \"icons\"").toEqual([]);
  });

  it("only shrink the names known to load later", () => {
    const stale = list.later.filter((n) => !named.has(n) || list.icons.includes(n));
    expect(stale, "the first screen no longer writes these, or loads them with it: take them out of \"later\"").toEqual([]);
    expect(list.later.length, `"later" may not grow past LATER_MOST (${LATER_MOST}); lower LATER_MOST when it shrinks`).toBeLessThanOrEqual(LATER_MOST);
  });
});
