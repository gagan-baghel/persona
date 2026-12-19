// @vitest-environment jsdom
// The shared renderer inside a conversation's pinned card (#23000, pinned-look.ts) and everywhere else: the progress
// card as the hub draws it (server/internal/assistant/ownerwords/progress/testdata/cards/progress_card.en.golden).
/// <reference types="node" />
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { readView } from "../../lib/extension-ui";
import { COLORS } from "../../lib/extension-ui-v6";
import { contrast } from "../../ui/extension-theme";
import { INERT } from "./ViewBody";
import { Sections8 } from "./ViewBody8";
import { PinnedCardLook, pinnedInk } from "./pinned-look";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
});

const PROGRESS = {
  title: "How your matters stand",
  sections: [
    { key: "decide", title: "Waiting for your decision", icon: "bell", icon_color: "blue",
      items: [{ type: "row", title: "Merge the login fix (PR #1234) now?", subtitle: "Options: Merge now / Wait for review", action: { id: "a1", open: "persona://session/mac-hub/progress-1" } }] },
    { key: "working", title: "In progress", icon: "clock", icon_color: "gray",
      items: [
        { type: "row", title: "Write the release notes for 2.3", subtitle: "New; no Agent has started it.", action: { id: "a2", open: "persona://task/todo_notes" } },
        { type: "row", title: "Make CI green again", subtitle: "quarantine TestExportRetry or rewrite it", badge: { text: "Stuck", tone: "caution" }, action: { id: "a4", open: "persona://task/todo_ci" } },
      ] },
    { key: "confirm", title: "New tasks and unsure sorting", icon: "tag", icon_color: "purple",
      items: [
        { type: "row", title: "Write the release notes for 2.3", badge: { text: "New task", color: "purple" }, action: { id: "a5", open: "persona://task/todo_notes" } },
        { type: "button", title: "Review and confirm", action: { id: "a7", push: { page: "confirm", title: "Confirm" } } },
      ] },
  ],
};

const doc = (html: string) => new DOMParser().parseFromString(`<body>${html}</body>`, "text/html");
const draw = (pinned?: boolean) => {
  const sections = <Sections8 view={readView(PROGRESS)} compact={pinned} {...INERT} />;
  return doc(renderToStaticMarkup(pinned === undefined ? sections : <PinnedCardLook.Provider value={pinned}>{sections}</PinnedCardLook.Provider>));
};
// the last button with these words: the card names a task twice, in progress and to sort
const rowOf = (d: Document, title: string) => [...d.querySelectorAll("button")].findLast((b) => b.textContent?.includes(title))!;

describe("the pinned card's look (#23000)", () => {
  it("is drawn only inside the pinned card: elsewhere the renderer draws as it always has", () => {
    expect(renderToStaticMarkup(<PinnedCardLook.Provider value={false}><Sections8 view={readView(PROGRESS)} {...INERT} /></PinnedCardLook.Provider>))
      .toBe(renderToStaticMarkup(<Sections8 view={readView(PROGRESS)} {...INERT} />));
    const d = draw();
    expect(d.querySelector("[data-pinned-break]")).toBeNull();
    // the section's title in the quiet ink (the icon alone takes its color), the badge a chip at the row's end
    const head = d.querySelector("h3")!;
    expect(head.className).toContain("text-ink-3");
    expect(head.parentElement?.getAttribute("style") ?? "").toBe("");
    const stuck = rowOf(d, "Make CI green again");
    expect(stuck.textContent).toContain("quarantine TestExportRetry or rewrite it");
    expect(stuck.querySelector(".line-clamp-2")?.textContent).toBe("quarantine TestExportRetry or rewrite it");
    expect([...stuck.children].at(-2)?.textContent).toBe("Stuck");
    // rows in a list with hairlines, the button the card's own
    expect(d.querySelectorAll(".border-t.border-line").length).toBeGreaterThan(0);
    expect(rowOf(d, "Review and confirm").className).not.toMatch(/(^|\s)w-full\b/);
  });

  it("colors a section's title as its icon, the gray one in the secondary ink", () => {
    const d = draw(true);
    const heads = [...d.querySelectorAll("h3")];
    expect(heads.map((h) => h.textContent)).toEqual(["Waiting for your decision", "In progress", "New tasks and unsure sorting"]);
    for (const h of heads) expect(h.className).toContain("font-semibold");
    expect(heads[0].parentElement?.getAttribute("style")).toContain("var(--hue-blue)");
    expect(heads[1].parentElement?.getAttribute("style")).toContain("var(--ink-2)");
    expect(heads[2].parentElement?.getAttribute("style")).toContain("var(--hue-purple)");
  });

  it("leads a row's subtitle with its badge, or its title when it has none, and draws no chip after it", () => {
    const d = draw(true);
    // Stuck: the caution text's orange words, then " · " and what it is stuck on, two lines at most
    const stuck = rowOf(d, "Make CI green again");
    const second = stuck.querySelector(".line-clamp-2")!;
    expect(second.textContent).toBe("Stuck · quarantine TestExportRetry or rewrite it");
    expect(second.firstElementChild?.textContent).toBe("Stuck");
    expect(second.firstElementChild?.getAttribute("style")).toContain("var(--orange)");
    expect(second.firstElementChild?.className).toContain("font-semibold");
    expect(stuck.querySelector(".truncate")?.textContent).toBe("Make CI green again");
    // New task, without a subtitle: a tag before the title, in purple on its 14% wash
    const fresh = rowOf(d, "Write the release notes for 2.3");
    const tag = fresh.querySelector("span.rounded-chip")!;
    expect(tag.textContent).toBe("New task");
    expect(tag.nextElementSibling?.textContent).toBe("Write the release notes for 2.3");
    expect(tag.getAttribute("style")).toContain("var(--hue-purple) 14%");
    // no chip at the end of either row, and a smaller row than elsewhere
    for (const row of [stuck, fresh]) {
      expect([...row.querySelectorAll("span")].filter((s) => s.textContent === "Stuck" || s.textContent === "New task")).toHaveLength(1);
      expect(row.className).toContain("py-1.5");
    }
  });

  it("draws the button as a tinted capsule the card's width, rows without hairlines, and a break under each block", () => {
    const d = draw(true);
    const button = rowOf(d, "Review and confirm");
    expect(button.className).toMatch(/(^|\s)w-full\b/);
    expect(button.className).toContain("rounded-full");
    expect(button.className).toContain("text-accent-ink");
    expect(button.getAttribute("style")).toContain("var(--accent) 14%");
    expect(d.querySelectorAll(".border-t.border-line")).toHaveLength(0);
    // one break under each block: four rows and the button's
    expect(d.querySelectorAll("[data-pinned-break]")).toHaveLength(5);
  });

  it("keeps every named color's words at 4.5:1 on the card's gray, light and dark, in each theme", () => {
    // `color-mix(in srgb, hue 70%, ink)` as the browser paints it, on every theme's bubble gray with that theme's ink
    const css = readFileSync(join(process.cwd(), "src/styles.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
    const hex = (block: string, token: string) => new RegExp(`--${token}:\\s*(#[0-9a-f]{6})\\b`, "i").exec(block)?.[1];
    const hues = (block: string) => Object.fromEntries(COLORS.map((c) => [c, hex(block, `hue-${c}`)!]));
    const light = hues(/:root\s*\{(\s*--hue-red[^}]+)\}/.exec(css)?.[1] ?? "");
    const dark = hues(/\.dark\s*\{(\s*--hue-red[^}]+)\}/.exec(css)?.[1] ?? "");
    const base = { light: /:root\s*\{([^}]*--ink:[^}]+)\}/.exec(css)?.[1] ?? "", dark: /\.dark\s*\{([^}]*--ink:[^}]+)\}/.exec(css)?.[1] ?? "" };
    const channels = (h: string) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16));
    const mix = (a: string, b: string, p: number) => `#${channels(a).map((v, i) => Math.round(v * p + channels(b)[i] * (1 - p)).toString(16).padStart(2, "0")).join("")}`;
    const blocks = [...css.matchAll(/([^{}]+)\{([^{}]*--neutral-bubble:\s*#[0-9a-f]{6}[^{}]*)\}/gi)];
    expect(blocks.length).toBeGreaterThanOrEqual(10);
    const short: string[] = [];
    for (const [, selector, block] of blocks) {
      const scheme = /data-dark-theme|scheme="dark"|(^|,)\s*\.dark\b/.test(selector.trim()) ? "dark" : "light";
      const bubble = hex(block, "neutral-bubble")!;
      const ink = hex(block, "ink") ?? hex(base[scheme], "ink")!;
      const ink2 = hex(block, "ink-2") ?? hex(base[scheme], "ink-2")!;
      for (const c of COLORS) {
        const words = c === "gray" ? ink2 : mix((scheme === "dark" ? dark : light)[c], ink, 0.7);
        const ratio = contrast(words, bubble);
        if (ratio < 4.5) short.push(`${selector.trim()} ${c} on ${bubble}: ${ratio.toFixed(2)}`);
      }
    }
    expect(short).toEqual([]);
    expect(pinnedInk("blue")).toBe("color-mix(in srgb, var(--hue-blue) 70%, var(--ink))");
    expect(pinnedInk("gray")).toBe("var(--ink-2)");
    expect(pinnedInk("chartreuse")).toBe("var(--ink-2)");
  });
});
