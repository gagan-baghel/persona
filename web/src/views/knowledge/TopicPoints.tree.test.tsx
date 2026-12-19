// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { initI18n } from "../../i18n";
import type { KBDetail } from "../../lib/kb";
import { KB_TOPIC_TREE_KEY } from "../../lib/labs-kb-topic-tree-store";
import { getContexts } from "../../lib/links";
import { TopicPoints } from "./TopicPoints";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;

const detail: KBDetail = {
  kind: "topics", id: "garden", path: "", meta: { name: "Garden" }, links: [],
  points: [
    { id: "p1", path: ["Sowing"], kind: "fact", text: "Sow after the last frost" },
    { id: "p2", path: ["Sowing", "Spring"], kind: "fact", text: "Peas go in first" },
    { id: "p3", path: ["Sowing", "Spring", "Early"], kind: "fact", text: "Cover them at night" },
    { id: "p4", path: ["Sowing", "Spring", "Early", "Indoors"], kind: "fact", text: "Tomatoes start on the sill" },
  ],
};

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  localStorage.clear();
});

const render = (on: boolean | undefined) => {
  if (on === undefined) localStorage.removeItem(KB_TOPIC_TREE_KEY);
  else localStorage.setItem(KB_TOPIC_TREE_KEY, on ? "1" : "0");
  act(() => root.render(<TopicPoints detail={detail} onOpen={() => {}} />));
};
const headings = () => [...host.querySelectorAll("h4")].map((h) => h.firstChild?.textContent);

describe("a topic's page with the topic tree", () => {
  it("off or absent: folds the third level and below into the second, as before", () => {
    for (const on of [false, undefined]) {
      render(on);
      expect(headings()).toEqual(["Spring"]);
      expect(host.textContent).toContain("Tomatoes start on the sill");
      expect(host.querySelector("[data-subtopic-depth]")).toBeNull();
    }
  });

  it("on: shows every subtopic level, and past three the way down and a hint", () => {
    render(true);
    expect(headings()).toEqual(["Spring", "Early", "Indoors"]);
    const deep = host.querySelector('[data-subtopic-depth="4"]')!;
    expect(deep.textContent).toContain("In Sowing › Spring › Early");
    expect(deep.textContent).toContain("4 levels deep");
    expect(deep.textContent).toContain("Tomatoes start on the sill");
    expect(host.querySelector('[data-subtopic-depth="3"]')!.firstElementChild!.textContent).not.toContain("levels deep");
  });

  it("on: a subtopic's section has an Ask button that hands its points to Persona's chat as context; off, none", () => {
    render(false);
    expect([...host.querySelectorAll("button")].some((b) => b.textContent === "Ask about this")).toBe(false);
    render(true);
    const ask = [...host.querySelectorAll("button")].find((b) => b.textContent === "Ask about this")!;
    act(() => ask.dispatchEvent(new MouseEvent("click", { bubbles: true })));
    const cards = getContexts("persona-new");
    expect(cards).toHaveLength(1);
    expect(cards[0]!.title).toBe("Topic: Sowing");
    expect(cards[0]!.text).toContain("Peas go in first");
    expect(cards[0]!.text).toContain("Tomatoes start on the sill");
  });

  it("on: a subtopic says how many points and sources it stands on; off, nothing", () => {
    const withSources: KBDetail = {
      ...detail,
      links: [{ kind: "chats", id: "c1", name: "Seed swap chat", relevance: 0 }, { kind: "chats", id: "c2", name: "Planting plan", relevance: 0 }],
      points: detail.points!.map((p, i) => ({ ...p, sources: [{ kind: "chats", id: i % 2 ? "c2" : "c1" }] })),
    };
    for (const on of [true, false]) {
      localStorage.setItem(KB_TOPIC_TREE_KEY, on ? "1" : "0");
      act(() => root.render(<TopicPoints detail={withSources} onOpen={() => {}} />));
      expect(host.querySelector("[data-support]")?.textContent ?? "").toBe(on ? "4 points from 2 sources" : "");
    }
  });
});
