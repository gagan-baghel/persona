// @vitest-environment node
// One fold on every web page (docs/design/DESIGN_SYSTEM.md 3.10.1): Disclosure, or DisclosureSection for a header that
// names its section, never the browser's own <details> / <summary> with its triangle, its own words and no motion. The
// only <details> left is the Markdown a chat export writes on purpose (lib/chat-export.ts), and the word in
// Disclosure.tsx's own comment.
import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

const SRC = join(__dirname, "..");
const EXPORT = join(SRC, "lib", "chat-export.ts");
const OWNER = join(__dirname, "Disclosure.tsx");

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    if (statSync(p).isDirectory()) return sources(p);
    return /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) ? [p] : [];
  });
}

// Read once, while the file is collected (lib/busy-motion.test.ts says why).
const SOURCES = sources(SRC).map((file) => ({ file, lines: readFileSync(file, "utf8").split("\n") }));

const DETAILS = /<details\b|createElement\(\s*["'`]details["'`]/;
const comment = (line: string) => /^\s*(\/\/|\*|\/\*)/.test(line);
const hits = (lines: string[], comments = false) => lines.flatMap((line, i) => (DETAILS.test(line) && (comments || !comment(line)) ? [i + 1] : []));

describe("the browser's <details> fold", () => {
  it("is drawn nowhere on a page", () => {
    const found = SOURCES.filter((s) => s.file !== EXPORT).flatMap(({ file, lines }) =>
      hits(lines, file !== OWNER).map((n) => `${relative(SRC, file)}:${n}`));
    expect(found, "fold with ui/Disclosure.tsx or ui/DisclosureSection.tsx instead").toEqual([]);
  });

  it("is still written by the chat export, which is why it is let through there", () => {
    const exported = SOURCES.find((s) => s.file === EXPORT);
    expect(exported).toBeDefined();
    expect(hits(exported!.lines).length).toBeGreaterThan(0);
  });
});
