// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { setToken } from "../../lib/api";
import { setRosterDefault } from "../../lib/manager-choice";
import { KB_TOPIC_TREE_KEY } from "../../lib/labs-kb-topic-tree-store";
import { KnowledgeMap } from "./KnowledgeMap";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
type Request = { url: string; resolve: (value: Response) => void; done?: boolean };
let requests: Request[];
let host: HTMLDivElement;
let root: Root;
const answer = async (path: string, value: unknown) => {
  const r = requests.find((x) => !x.done && new URL(x.url, "http://h").pathname === path)!;
  r.done = true;
  await act(async () => {
    r.resolve(new Response(JSON.stringify(value), { status: 200, headers: { "Content-Type": "application/json" } }));
  });
};

beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  setToken("synthetic-owner-a");
  setRosterDefault("assistant");
  requests = [];
  vi.stubGlobal("fetch", vi.fn((url: string) => new Promise<Response>((resolve) => requests.push({ url, resolve }))));
  Element.prototype.scrollTo = vi.fn() as unknown as Element["scrollTo"];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  localStorage.clear();
});

const rows = [
  { kind: "topics", id: "garden", name: "Garden", relevance: 0, extra: "0" },
  { kind: "topics", id: "beds", name: "Beds", relevance: 0, extra: "1", parent: "garden" },
];

describe("the topic tree map's sources", () => {
  it("on: a topic's panel says what it stands on and each source opens its page; off, nothing", async () => {
    const link = (id: string, name: string) => ({ kind: "chats", id, name, relevance: 0 });
    for (const on of [true, false]) {
      requests = [];
      localStorage.setItem(KB_TOPIC_TREE_KEY, on ? "1" : "0");
      act(() => root.render(<KnowledgeMap key={String(on)} onToggleSidebar={() => {}} />));
      await answer("/api/v1/kb/topics", { items: on ? rows : [rows[1]] });
      await answer("/api/v1/assistant", {});
      if (on) await answer("/api/v1/kb/topics/garden", { detail: { kind: "topics", id: "garden", path: "", meta: { name: "garden" }, points: [], links: [] } });
      await answer("/api/v1/kb/topics/beds", { detail: { kind: "topics", id: "beds", path: "", meta: { name: "beds" }, links: [link("c1", "Seed swap chat"), link("c2", "Planting plan")],
        points: [{ id: "p1", kind: "fact", text: "Raised beds drain well", sources: [{ kind: "chats", id: "c1" }, { kind: "chats", id: "c2" }] }, { id: "p2", kind: "fact", text: "Mulch in May", sources: [{ kind: "chats", id: "c2" }] }] } });
      const node = [...host.querySelectorAll<SVGGElement>("svg[data-map] g[role=button][tabindex]")].find((g) => g.getAttribute("aria-label")?.startsWith(on ? "Garden" : "Beds"));
      await act(async () => { node!.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
      const sec = host.querySelector("aside [data-support]");
      expect(Boolean(sec)).toBe(on);
      if (!sec) continue;
      expect(sec.textContent).toContain("2 points · 2 sources"); // the group counts what is under it
      const names = [...sec.querySelectorAll("button")].map((b) => b.textContent);
      expect(names[0]).toContain("Planting plan");
      expect(names[0]).toContain("2 points");
      expect(names[1]).toContain("Seed swap chat");
      await act(async () => { sec.querySelectorAll("button")[0]!.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
      expect(location.pathname).toMatch(/\/kb\/chats\/c2$/);
    }
  });
});
