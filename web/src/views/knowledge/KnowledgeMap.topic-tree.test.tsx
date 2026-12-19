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
const listURL = () => requests.map((r) => new URL(r.url, "http://h")).find((u) => u.pathname === "/api/v1/kb/topics")!;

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
const detail = (id: string, points: unknown[]) => ({ detail: { kind: "topics", id, path: "", meta: { name: id }, points, links: [] } });

describe("the knowledge map with the topic tree switch", () => {
  it("off or absent: reads the plain topic list, without groups, and draws the flat map", async () => {
    for (const on of [false, undefined]) {
      requests = [];
      if (on === undefined) localStorage.removeItem(KB_TOPIC_TREE_KEY);
      else localStorage.setItem(KB_TOPIC_TREE_KEY, on ? "1" : "0");
      act(() => root.render(<KnowledgeMap key={String(on)} onToggleSidebar={() => {}} />));
      expect(listURL().search).toBe("");
      await answer("/api/v1/kb/topics", { items: [rows[1]] });
      await answer("/api/v1/assistant", {});
      await answer("/api/v1/kb/topics/beds", detail("beds", [{ id: "p1", kind: "fact", text: "Raised beds drain well" }]));
      expect(host.querySelector("svg[data-map]")!.getAttribute("aria-label")).toBe("Mind map: Knowledge");
      expect(host.textContent).not.toContain("Garden");
    }
  });

  it("on: asks for the groups too and draws topics under them", async () => {
    localStorage.setItem(KB_TOPIC_TREE_KEY, "1");
    act(() => root.render(<KnowledgeMap onToggleSidebar={() => {}} />));
    expect(listURL().searchParams.get("groups")).toBe("1");
    await answer("/api/v1/kb/topics", { items: rows });
    await answer("/api/v1/assistant", {});
    await answer("/api/v1/kb/topics/garden", detail("garden", []));
    await answer("/api/v1/kb/topics/beds", detail("beds", [{ id: "p1", kind: "fact", text: "Raised beds drain well" }]));
    const labels = [...host.querySelectorAll("svg[data-map] g[role=button][tabindex]")].map((g) => g.getAttribute("aria-label"));
    expect(labels).toContain("Garden · 1");
    expect(labels).toContain("Beds · 1");
  });
});
