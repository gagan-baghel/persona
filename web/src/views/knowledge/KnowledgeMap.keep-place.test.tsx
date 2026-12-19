// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { setToken } from "../../lib/api";
import { chooseManager, setRosterDefault } from "../../lib/manager-choice";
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
  chooseManager(null);
});

const rows = [
  { kind: "topics", id: "garden", name: "Garden", relevance: 0, extra: "0" },
  { kind: "topics", id: "beds", name: "Beds", relevance: 0, extra: "1", parent: "garden" },
];
const detail = (id: string, points: unknown[]) => ({ detail: { kind: "topics", id, path: "", meta: { name: id }, points, links: [] } });

const open = async (on = true) => {
  requests = [];
  localStorage.setItem(KB_TOPIC_TREE_KEY, on ? "1" : "0");
  act(() => root.render(<KnowledgeMap key={Math.random()} onToggleSidebar={() => {}} />));
  await answer("/api/v1/kb/topics", { items: rows });
  await answer("/api/v1/assistant", {});
  await answer("/api/v1/kb/topics/garden", detail("garden", []));
  await answer("/api/v1/kb/topics/beds", detail("beds", [{ id: "p1", kind: "fact", text: "Raised beds drain well" }]));
};
const button = (name: string) => [...host.querySelectorAll<SVGGElement | HTMLElement>("[role=button]")].find((g) => g.getAttribute("aria-label") === name);
const panel = () => host.querySelector("aside")!.textContent ?? "";

describe("the topic tree map keeps where it was left", () => {
  it("opens a closed topic again and shows the picked node's panel, per assistant; off, it starts from the root", async () => {
    await open();
    expect(button("Collapse Garden")).toBeTruthy();
    await act(async () => { button("Collapse Garden")!.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
    const beds = [...host.querySelectorAll<SVGGElement>("svg[data-map] g[role=button][tabindex]")].find((g) => g.getAttribute("aria-label")?.startsWith("Garden"));
    await act(async () => { beds!.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
    expect(panel()).toContain("Garden");
    expect(localStorage.getItem("persona.kbmap.place:")).toContain("t:garden");
    act(() => root.unmount());
    root = createRoot(host);
    await open();
    expect(button("Expand Garden")).toBeTruthy(); // still closed
    expect(panel()).toContain("Garden"); // and still picked
    // another assistant's browser state is its own
    chooseManager("other");
    act(() => root.unmount());
    root = createRoot(host);
    await open();
    expect(button("Collapse Garden")).toBeTruthy();
  });

  it("with the switch off, keeps and reads nothing", async () => {
    localStorage.setItem("persona.kbmap.place:", JSON.stringify({ folds: [["t:beds", true]], sel: ["t:beds"] }));
    requests = [];
    localStorage.setItem(KB_TOPIC_TREE_KEY, "0");
    act(() => root.render(<KnowledgeMap onToggleSidebar={() => {}} />));
    await answer("/api/v1/kb/topics", { items: [rows[1]] });
    await answer("/api/v1/assistant", {});
    await answer("/api/v1/kb/topics/beds", detail("beds", [{ id: "p1", kind: "fact", text: "x" }]));
    expect(panel()).toContain("Knowledge");
    expect(localStorage.getItem("persona.kbmap.place:")).toContain("t:beds");
  });
});
