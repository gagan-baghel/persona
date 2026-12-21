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
const detail = (id: string, points: unknown[]) => ({ detail: { kind: "topics", id, path: "", meta: { name: id }, points, links: [] } });

async function show(on: boolean) {
  requests = [];
  localStorage.setItem(KB_TOPIC_TREE_KEY, on ? "1" : "0");
  act(() => root.render(<KnowledgeMap key={`${on}`} onToggleSidebar={() => {}} />));
  await answer("/api/v1/kb/topics", { items: on ? rows : [rows[1]] });
  await answer("/api/v1/assistant", {});
  if (on) await answer("/api/v1/kb/topics/garden", detail("garden", []));
  await answer("/api/v1/kb/topics/beds", detail("beds", [{ id: "p1", kind: "fact", text: "Raised beds drain well" }]));
}

describe("the topic tree map: export", () => {
  it("on: the root panel exports Markdown; off, no buttons", async () => {
    await show(false);
    expect(host.querySelector("[data-export]")).toBeNull();
    await show(true);
    const box = host.querySelector("aside [data-export]")!;
    expect([...box.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Download Markdown", "Copy Markdown"]);
  });
});
