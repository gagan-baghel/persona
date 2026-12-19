// @vitest-environment node
// A date on a page is written in the app's language (docs/design/DESIGN_SYSTEM.md "5.8 Times"): a past moment with
// <When> / when() / whenExact(), any other date with formatDate() (i18n/index.ts), never the browser's own
// toLocale*String. A file panel's hover time said "2026/12/5 22:00:00" in Chinese to every reader because it named
// "zh-CN" (#23634); others followed the browser's language instead of the one chosen in Persona.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, sep } from "node:path";
import { describe, expect, it } from "vitest";

const SRC = join(__dirname, "..");

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    if (statSync(p).isDirectory()) return sources(p);
    return /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) ? [p] : [];
  });
}

// Read once, while the file is collected (lib/busy-motion.test.ts says why).
// Named with "/" on every OS, as the list below is written (#32505).
const SOURCES = sources(SRC).map((file) => ({ file: relative(SRC, file).split(sep).join("/"), lines: readFileSync(file, "utf8").split("\n") }));

/** A date-only or time-only browser format; `toLocaleDateString("sv")` is the YYYY-MM-DD day key, not shown text. */
const DATE_ONLY = /\.toLocale(Date|Time)String\((?!\s*["']sv["'])/;
/** A locale named in code instead of the reader's. */
const NAMED_LOCALE = /\.toLocale\w*String\(\s*["'`](?!sv["'`])/;
/** A Date written in the browser's format. */
const DATE_STRING = /new Date\([^)]*\)\.toLocaleString\(/;
const comment = (line: string) => /^\s*(\/\/|\*|\/\*)/.test(line);

/** Numbers in the build's own log, never on a page. */
const BUILD_LOG = "startup-preload.ts";

function hits(rule: RegExp, except: string[] = []): string[] {
  return SOURCES.filter((s) => !except.includes(s.file)).flatMap(({ file, lines }) =>
    lines.flatMap((line, i) => (rule.test(line) && !comment(line) ? [`${file}:${i + 1}`] : [])));
}

describe("dates on a page", () => {
  it("are not formatted date-only or time-only by the browser", () => {
    expect(hits(DATE_ONLY), "use formatDate() from i18n, or <When> for a past moment").toEqual([]);
  });

  it("never name a locale", () => {
    expect(hits(NAMED_LOCALE, [BUILD_LOG]), "use formatDate() from i18n, or <When> for a past moment").toEqual([]);
  });

  it("are not a Date's browser string", () => {
    expect(hits(DATE_STRING), "use formatDate() from i18n, or <When> for a past moment").toEqual([]);
  });

  it("still meet the build log's number format, which is why it is let through", () => {
    const log = SOURCES.find((s) => s.file === BUILD_LOG);
    expect(log?.lines.some((line) => NAMED_LOCALE.test(line))).toBe(true);
  });
});

/** A past moment built by hand from ago() and formatDate(): "Yesterday" or "3 days ago" where the rule says a date, no
 *  exact time on hover, and words that never move on. <When> is that moment by the rule (#24256). */
const HAND_WHEN = /\bago\([^)]*\)\s*\|\|\s*formatDate\(/;

/** Places still building their own, there when this guard came: each goes when it moves to <When>, and the list only
 *  shrinks. They wait on the Tasks and To-dos merge, which may reshape these pages. */
const HAND_WHEN_LEFT: Record<string, number> = {
  "views/tasks/TaskDetailView.tsx": 3,
  "views/tasks/TasksBasicPage.tsx": 1,
};

describe("a past moment on a page", () => {
  const found = new Map<string, number>();
  for (const hit of hits(HAND_WHEN)) {
    const file = hit.slice(0, hit.lastIndexOf(":"));
    found.set(file, (found.get(file) ?? 0) + 1);
  }

  it("is <When>, not ago() || formatDate() built by hand", () => {
    const over = [...found].filter(([file, n]) => n > (HAND_WHEN_LEFT[file] ?? 0)).map(([file, n]) => `${file}: ${n}`);
    expect(over, "draw <When at={…} /> from ui/When.tsx instead").toEqual([]);
  });

  it("lists only the places that still build it, so the list shrinks", () => {
    const stale = Object.entries(HAND_WHEN_LEFT).filter(([file, n]) => (found.get(file) ?? 0) < n).map(([file, n]) => `${file}: ${n}`);
    expect(stale, "lower or remove the entry in HAND_WHEN_LEFT").toEqual([]);
  });
});
