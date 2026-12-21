#!/usr/bin/env node
// Builds the icon library's generated files. The icons are Hugeicons' free set (@hugeicons/core-free-icons, MIT;
// THIRD_PARTY_NOTICES.md "Hugeicons"), converted here, so the app ships none of Hugeicons' code:
//
//   icons.json (each canonical name, its earlier names, and the Hugeicons icon it draws) + svg/<name>.svg (the few
//   Hugeicons has no icon for: "hugeicons": null)
//     -> nodes.ts       the icons first-screen-icons.json names, every canonical name, the aliases and the fills
//     -> nodes-rest.ts  every other icon (Icon.tsx loads it after the first screen)
//     -> ../../styles.css  every --select-chevron, from chevron-down
//
// Each icon becomes one path (circles, ellipses and rects too; an icon that may be filled keeps a path per shape, so a
// fill follows each one) with only `d` kept: the stroke (2, round caps and joins) is on the <svg> root, as Icon.tsx
// draws it. Coordinates are rounded to one decimal and each path is written as short as it goes (path-data.mjs). A row
// may change its Hugeicons icon a little where no free icon draws the meaning as it is: drop (subpaths left out),
// rotate (degrees about the centre), twin ({ scale, dx }: two copies side by side).
//
//   node src/ui/icon-library/build-icons.mjs           write them
//   node src/ui/icon-library/build-icons.mjs --check   exit 1 when one is out of date (nothing written)
import { readFileSync, readdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { ellipseSegments, parsePath, roundSegments, toPrecision, writePath } from "./path-data.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const SVG_DIR = join(here, "svg");
const NODES = join(here, "nodes.ts");
const REST = join(here, "nodes-rest.ts");
const CSS = join(here, "..", "..", "styles.css");
const round = toPrecision(1);

/** The stroke every icon is drawn with, in grid units (Icon.tsx iconStroke). */
export const STROKE = 2;

/** The root element of a file in svg/, written exactly so. */
export const ROOT =
  '<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">';
const ALLOWED = { path: ["d"], circle: ["cx", "cy", "r"], ellipse: ["cx", "cy", "rx", "ry"], rect: ["x", "y", "width", "height", "rx"], line: ["x1", "y1", "x2", "y2"] };

/** One svg/ file's elements as [tag, attrs], or the reason it breaks the format: the root above, then one self-closing
 *  element per line with only the attributes ALLOWED lists. */
export function parseSvg(text) {
  const lines = text.trimEnd().split("\n");
  if (lines[0].trim() !== ROOT) return { error: "the root element differs from ROOT" };
  if (lines.at(-1).trim() !== "</svg>") return { error: "the file does not end with </svg>" };
  const nodes = [];
  for (const [i, raw] of lines.slice(1, -1).entries()) {
    const m = /^<([a-z]+)((?:\s+[a-zA-Z-]+="[^"]*")*)\s*\/>$/.exec(raw.trim());
    if (!m) return { error: `line ${i + 2} is not one self-closing element` };
    const [, tag, rest] = m;
    if (!(tag in ALLOWED)) return { error: `line ${i + 2}: <${tag}> is not allowed` };
    const attrs = Object.fromEntries([...rest.matchAll(/([a-zA-Z-]+)="([^"]*)"/g)].map((a) => [a[1], a[2]]));
    for (const k of Object.keys(attrs)) if (!ALLOWED[tag].includes(k)) return { error: `line ${i + 2}: <${tag}> may not carry ${k}` };
    nodes.push([tag, attrs]);
  }
  return nodes.length ? { nodes } : { error: "the file draws nothing" };
}

/** One element as absolute path segments. */
function segmentsOf(tag, a) {
  const n = (k) => Number(a[k] ?? 0);
  if (tag === "path") return parsePath(a.d);
  if (tag === "circle") return ellipseSegments(n("cx"), n("cy"), n("r"), n("r"));
  if (tag === "ellipse") return ellipseSegments(n("cx"), n("cy"), n("rx"), n("ry"));
  if (tag === "line") return [["M", n("x1"), n("y1")], ["L", n("x2"), n("y2")]];
  if (tag === "rect") {
    const [x, y, w, h, r] = [n("x"), n("y"), n("width"), n("height"), n("rx")];
    if (!r) return [["M", x, y], ["L", x + w, y], ["L", x + w, y + h], ["L", x, y + h], ["Z"]];
    const arc = (ex, ey) => ["A", r, r, 0, 0, 1, ex, ey];
    return [["M", x + r, y], ["L", x + w - r, y], arc(x + w, y + r), ["L", x + w, y + h - r], arc(x + w - r, y + h), ["L", x + r, y + h], arc(x, y + h - r), ["L", x, y + r], arc(x + r, y), ["Z"]];
  }
  throw new Error(`build-icons: no conversion for <${tag}>`);
}

/** Every point of the segments moved by f(x, y) → [x, y] (arcs are not moved: no changed icon has one). */
function movePoints(segs, f) {
  return segs.map((s) => {
    if (s[0] === "Z") return s;
    if (s[0] === "A") throw new Error("build-icons: a changed icon with an arc");
    const out = [s[0]];
    for (let i = 1; i < s.length; i += 2) out.push(...f(s[i], s[i + 1]));
    return out;
  });
}

/** A row's changes to its Hugeicons icon (drop, rotate, twin), as its parts: twin's two copies are two. */
function change(segs, row) {
  let out = segs;
  if (row.drop) {
    const subs = out.reduce((acc, s) => { if (s[0] === "M") acc.push([]); acc[acc.length - 1].push(s); return acc; }, []);
    out = subs.filter((_, i) => !row.drop.includes(i)).flat();
  }
  if (row.rotate) {
    const r = (row.rotate * Math.PI) / 180, c = Math.cos(r), s = Math.sin(r);
    out = movePoints(out, (x, y) => [12 + (x - 12) * c - (y - 12) * s, 12 + (x - 12) * s + (y - 12) * c]);
  }
  if (row.twin) {
    const { scale, dx } = row.twin;
    const at = (d) => movePoints(out, (x, y) => [12 + (x - 12) * scale + d, 12 + (y - 12) * scale]);
    return [at(-dx), at(dx)];
  }
  return [out];
}

/** An icon's elements ([tag, attrs][], Hugeicons' or an svg/ file's) as the library draws them: [["path", { d }], …]. */
export function convert(elements, { row = {}, name = "?" } = {}) {
  const parts = elements.map(([tag, a]) => {
    if (a.fill && a.fill !== "none" && !a.stroke) throw new Error(`build-icons: ${name}: a filled shape; pick an icon drawn with strokes`);
    if (a.opacity !== undefined) throw new Error(`build-icons: ${name}: a two-tone shape`);
    return segmentsOf(tag, a);
  });
  const path = (segs) => ["path", { d: writePath(roundSegments(segs, round)) }];
  const shapes = row.drop || row.rotate || row.twin ? change(parts.flat(), row) : parts;
  if (row.filled !== undefined && row.filled !== "never") return shapes.map(path);
  return [path(shapes.flat())];
}

/** icons.json, checked, and every icon's nodes. */
export async function library() {
  const H = await import("@hugeicons/core-free-icons");
  const meta = JSON.parse(readFileSync(join(here, "icons.json"), "utf8"));
  const files = readdirSync(SVG_DIR).filter((f) => f.endsWith(".svg")).map((f) => f.slice(0, -4));
  const errors = [];
  const nodes = {};
  const aliases = new Map();
  for (const m of meta) {
    if (!/^[a-z0-9]+(-[a-z0-9]+)*$/.test(m.name)) errors.push(`${m.name}: not kebab-case`);
    if (!["never", "state", "always"].includes(m.filled)) errors.push(`${m.name}: filled is "${m.filled}"`);
    for (const a of m.aliases) {
      if (aliases.has(a)) errors.push(`alias ${a} is claimed by ${aliases.get(a)} and ${m.name}`);
      aliases.set(a, m.name);
    }
    if (m.hugeicons === null) {
      if (!files.includes(m.name)) { errors.push(`${m.name} draws no Hugeicons icon and has no svg/${m.name}.svg`); continue; }
      const r = parseSvg(readFileSync(join(SVG_DIR, `${m.name}.svg`), "utf8"));
      if (r.error) errors.push(`svg/${m.name}.svg: ${r.error}`);
      else nodes[m.name] = convert(r.nodes, { row: m, name: m.name });
      continue;
    }
    const icon = H[`${m.hugeicons}Icon`];
    if (!icon) { errors.push(`${m.name}: @hugeicons/core-free-icons has no ${m.hugeicons}Icon`); continue; }
    try {
      nodes[m.name] = convert(icon, { row: m, name: `${m.name} (${m.hugeicons}Icon)` });
    } catch (e) {
      errors.push(e.message);
    }
  }
  for (const f of files) if (!meta.some((m) => m.name === f && m.hugeicons === null)) errors.push(`svg/${f}.svg is not an icon icons.json draws from svg/`);
  const first = new Set(JSON.parse(readFileSync(join(here, "first-screen-icons.json"), "utf8")).icons);
  for (const n of first) if (!meta.some((m) => m.name === n)) errors.push(`first-screen-icons.json names ${n}, which is not an icon`);
  return { meta, nodes, first, errors };
}

const q = JSON.stringify;
const key = (k) => (/^[a-z][a-z0-9]*$/i.test(k) ? k : q(k));
const nodeText = (nodes) => `[${nodes.map(([t, a]) => `[${q(t)}, { ${Object.entries(a).map(([k, v]) => `${k}: ${q(v)}`).join(", ")} }]`).join(", ")}]`;
const HEADER = [
  "// Generated by build-icons.mjs from icons.json (Hugeicons free, MIT; svg/ where Hugeicons has no icon): do not edit",
  "// by hand. Each icon is Lucide's IconNode shape, [tag, attrs][], on the 24-unit grid; Icon.tsx draws it with the",
  "// stroke on the <svg> root (2, round caps and joins).",
];

/** nodes.ts and nodes-rest.ts. */
export function renderNodes(meta, nodes, first) {
  const canonical = new Set(meta.map((m) => m.name));
  const later = meta.filter((m) => !first.has(m.name));
  const aliases = meta.flatMap((m) => m.aliases.filter((a) => !canonical.has(a)).map((a) => [a, m.name]));
  for (const [a] of aliases) if (!/^[A-Za-z][\w-]*$/.test(a)) throw new Error(`build-icons: alias ${a} cannot be written in the compact table`);
  const ts = [
    ...HEADER,
    "// This file holds the icons the first screen draws (first-screen-icons.json); nodes-rest.ts holds the others.",
    "",
    "export type IconNode = readonly (readonly [tag: string, attrs: Readonly<Record<string, string>>])[];",
    "",
    "export const ICON_NODES = {",
    ...meta.filter((m) => first.has(m.name)).map((m) => `  ${key(m.name)}: ${nodeText(nodes[m.name])},`),
    "} as const satisfies Record<string, IconNode>;",
    "",
    "// The two name tables below are written as one string each and split when the module loads: the same tables in",
    "// fewer first-screen bytes (quotes and commas cost about 2 bytes a name).",
    "",
    "/** The icons nodes-rest.ts draws, loaded after the first screen. */",
    `export type LaterIconName = ${later.map((m) => q(m.name)).join(" | ")};`,
    `export const LATER_ICONS = ${q(later.map((m) => m.name).join(" "))}.split(" ") as LaterIconName[];`,
    "",
    "/** The canonical name of the icon. */",
    "export type CanonicalIconName = keyof typeof ICON_NODES | LaterIconName;",
    "",
    "/** The web's earlier names (ui/icons.tsx, admin/icons.tsx), each for its canonical icon. An earlier name that is also",
    " *  another icon's canonical name (pencil, hand, phone, terminal, shield) is not here: the canonical name wins, and",
    " *  ui/icons.tsx and admin/icons.tsx keep their own earlier meaning for it. */",
    `export type IconAliasName = ${aliases.map(([a]) => q(a)).join(" | ")};`,
    `export const ICON_ALIASES = Object.fromEntries(${q(aliases.map(([a, n]) => `${a}:${n}`).join(" "))}.split(" ").map((p) => p.split(":"))) as Record<IconAliasName, CanonicalIconName>;`,
    "",
    "/** The icons that may be filled: on request (`state`) or always (`always`). */",
    'export const ICON_FILLED: Partial<Record<CanonicalIconName, "state" | "always">> = {',
    ...meta.filter((m) => m.filled !== "never").map((m) => `  ${key(m.name)}: ${q(m.filled)},`),
    "};",
    "",
  ].join("\n");
  const rest = [
    ...HEADER,
    "// The icons the first screen does not draw (nodes.ts LATER_ICONS), loaded after it by Icon.tsx.",
    'import type { IconNode } from "./nodes";',
    "",
    "export const ICON_NODES_LATER: Record<string, IconNode> = {",
    ...meta.filter((m) => !first.has(m.name)).map((m) => `  ${key(m.name)}: ${nodeText(nodes[m.name])},`),
    "};",
    "",
  ].join("\n");
  return { ts, rest };
}

/** A data URI of an icon as styles.css writes it, stroked in `color` as Icon.tsx strokes it. */
export function chevronURI(nodes, color) {
  const body = nodes.map(([t, a]) => `<${t} ${Object.entries(a).map(([k, v]) => `${k}='${v}'`).join(" ")}/>`).join("");
  const svg = `<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='${color}' stroke-width='${STROKE}' stroke-linecap='round' stroke-linejoin='round'>${body}</svg>`;
  return `url("data:image/svg+xml,${svg.replace(/</g, "%3C").replace(/>/g, "%3E").replace(/#/g, "%23")}")`;
}

/** styles.css with every --select-chevron redrawn from chevron-down, each keeping its color. */
export function renderCss(css, nodes) {
  return css.replace(/--select-chevron: url\("data:image\/svg\+xml,([^"]+)"\);/g, (all, uri) => {
    const color = /stroke='(%23[0-9a-fA-F]{3,8}|[a-z]+)'/.exec(uri)?.[1]?.replace("%23", "#");
    if (!color) throw new Error(`a --select-chevron without a stroke color: ${all.slice(0, 80)}`);
    return `--select-chevron: ${chevronURI(nodes, color)};`;
  });
}

/** Every generated file as the sources give it, beside what is on disk. */
export async function generated() {
  const { meta, nodes, first, errors } = await library();
  if (errors.length) return { errors, files: [] };
  const { ts, rest } = renderNodes(meta, nodes, first);
  const css = readFileSync(CSS, "utf8");
  return {
    errors,
    files: [
      { path: NODES, name: "nodes.ts", text: ts, now: readFileSync(NODES, { encoding: "utf8", flag: "a+" }) },
      { path: REST, name: "nodes-rest.ts", text: rest, now: readFileSync(REST, { encoding: "utf8", flag: "a+" }) },
      { path: CSS, name: "styles.css --select-chevron", text: renderCss(css, nodes["chevron-down"]), now: css },
    ],
  };
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const { errors, files } = await generated();
  if (errors.length) {
    for (const e of errors) console.error(`build-icons: ${e}`);
    process.exit(1);
  }
  const stale = files.filter((f) => f.text !== f.now);
  if (process.argv.includes("--check")) {
    if (stale.length) {
      console.error(`build-icons: out of date: ${stale.map((f) => f.name).join(", ")} (run node src/ui/icon-library/build-icons.mjs)`);
      process.exit(1);
    }
    console.log("build-icons: up to date");
  } else {
    for (const f of stale) writeFileSync(f.path, f.text);
    console.log(`build-icons: ${stale.length ? `wrote ${stale.map((f) => f.name).join(", ")}` : "nothing changed"}`);
  }
}
