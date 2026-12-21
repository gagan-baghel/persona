/// <reference types="node" />
// The card of an answer the assistant gave for the user ("Change answer", #544) shows only after such an answer, so
// neither its code nor the words only it reads are on the first screen.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import early from "../../i18n/early-namespaces.json";
import startup from "../../i18n/startup-namespaces.json";
import { startupMatcher } from "../../i18n/startup-keys";

const read = (path: string) => readFileSync(new URL(path, import.meta.url), "utf8");
const keys = (source: string) => [...new Set(source.match(/chat-delegate\.[a-z_]+/g) ?? [])];

describe("the delegated-answer card", () => {
  it("loads from its own chunk on first render", () => {
    const interactions = read("./Interactions.tsx");
    expect(interactions).not.toMatch(/^import[^;]*from\s+["']\.\/Delegated["']/m);
    expect(interactions).toMatch(/lazyPage\(\(\) => import\("\.\/Delegated"\)\.then\(\(m\) => m\.DelegatedCard\)\)/);
    // Every one is drawn inside DelegatedCardFrame, which keeps a failed load in its slot (Interactions.lazy-delegated.test.tsx).
    expect(interactions).toContain("delegated.map((d) => <DelegatedCardFrame key={d.ix.id} d={d} />)");
    expect(interactions.match(/<DelegatedCard\b/g)).toHaveLength(1);
  });

  it("loads the chat-delegate words its readers need before they run, and only those", () => {
    // Interactions.tsx is an early entry (#23535): its import waits for the early catalog, so the words it reads are
    // eager through either list. The card's own words are in neither: its chunk waits for the whole catalog. Since
    // #31985 the early entry reads the question card's lines from lib/delegate-lines.ts; the rest of lib/delegate.ts
    // (the answer-again form and its error words) loads only with the card, so its words are the card's own.
    const eager = startupMatcher([...startup, ...early]);
    expect(startup).not.toContain("chat-delegate");
    expect(early).not.toContain("chat-delegate");
    const readers = ["./Interactions.tsx", "../../lib/delegate-lines.ts", "../../lib/card-answer.ts", "../../ui/RecommendedTag.tsx"].flatMap((f) => keys(read(f)));
    expect(readers.length).toBeGreaterThan(10);
    for (const k of readers) expect(eager(k), k).toBe(true);
    const own = ["./Delegated.tsx", "../../lib/delegate.ts"].flatMap((f) => keys(read(f))).filter((k) => !readers.includes(k));
    expect(own.length).toBeGreaterThan(5);
    for (const k of own) expect(eager(k), k).toBe(false);
  });
});
