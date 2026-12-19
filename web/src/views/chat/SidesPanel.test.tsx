// @vitest-environment jsdom
// Saved side conversations are opened as tabs and remain available after their tabs close.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;
});
vi.mock("../shell/chat/ChatView", () => ({
  ChatView: ({ sid, landAt }: { sid: string; landAt?: string }) => <div data-side-chat={sid} data-land={landAt} />,
}));
import { t } from "../../i18n";
import { applyCompleteSessions, reset } from "../../lib/store";
import { getPanel, openPanel, usePanel } from "../../lib/panel";
import { setSideFold } from "../../lib/side-fold";
import { closeSideQuestion, sideQuestionTabs } from "../../lib/side-question-tabs";
import type { Session } from "../../lib/types";
import { sideHint } from "./TeamPanel";
import { SidesPanel } from "./SideQuestionPanel";
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const row = (id: string, extra: Partial<Session> = {}): Session => ({ machine_id: "mac", session_id: id, title: id, cwd: "/code", status: "idle", state: "idle", ...extra }) as Session;
const parent = () => row("review", { title: "Review example", children: { total: 3, sides: 3 } });
const side = (id: string, extra: Partial<Session> = {}) => row(id, { folded_under: "review", folded_as: "side", ...extra });
function Harness() {
  const panel = usePanel();
  return <SidesPanel mid="mac" sid="review" side={panel?.kind === "sides" ? panel.side : undefined} at={panel?.kind === "sides" ? panel.at : undefined} onClose={() => openPanel(null)} />;
}
let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  setSideFold(true);
  for (const tab of sideQuestionTabs("mac", "review")) closeSideQuestion("mac", "review", tab.id);
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
  openPanel(null);
  act(() => applyCompleteSessions([parent(), side("chat", { title: "Side chat" }), side("btw", { title: "Why was this chosen?", state: "needs_you", status: "blocked" }), side("deep", { title: "Deeper", state: "working", status: "working" })]));
});
afterEach(() => { act(() => root.unmount()); host.remove(); reset(); setSideFold(false); vi.unstubAllGlobals(); });
const tabs = () => [...host.querySelectorAll<HTMLButtonElement>("[role=tab]")];
const button = (name: string) => host.querySelector<HTMLButtonElement>('button[aria-label="'+name+'"]')!;
const byText = (text: string) => [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === text)!;
describe("Side question tabs", () => {
  it("starts on the side that needs attention and opens several saved sides from the list", () => {
    act(() => root.render(<Harness />));
    expect(tabs().map((p) => p.textContent)).toEqual(["Why was this chosen?"]);
    expect(host.querySelector("[data-side-chat]")?.getAttribute("data-side-chat")).toBe("btw");
    act(() => button(t("side-question.history")).click());
    expect(byText("Deeper")).toBeDefined();
    act(() => byText("Side chat").click());
    expect(tabs().map((p) => p.textContent)).toEqual(["Why was this chosen?", "Side chat"]);
    expect(getPanel()).toMatchObject({ kind: "sides", side: "chat" });
    expect(host.querySelector("[data-side-chat]")?.getAttribute("data-side-chat")).toBe("chat");
    act(() => tabs()[0]!.dispatchEvent(new KeyboardEvent("keydown", { key: "End", bubbles: true })));
    expect(document.activeElement).toBe(tabs()[1]);
  });
  it("closes the focused tab with Delete and puts the focus on the side shown next (ui/Tabs, #25791)", () => {
    act(() => root.render(<Harness />));
    act(() => button(t("side-question.history")).click());
    act(() => byText("Side chat").click());
    expect(tabs().map((p) => p.textContent)).toEqual(["Why was this chosen?", "Side chat"]);
    act(() => tabs()[1]!.focus());
    act(() => tabs()[1]!.dispatchEvent(new KeyboardEvent("keydown", { key: "Delete", bubbles: true })));
    expect(tabs().map((p) => p.textContent)).toEqual(["Why was this chosen?"]);
    expect(getPanel()).toMatchObject({ kind: "sides", side: "btw" });
    expect(document.activeElement).toBe(tabs()[0]);
    expect(host.querySelector('[role="tabpanel"]')?.getAttribute("aria-labelledby")).toBe(tabs()[0]!.id);
  });
  it("lands at a linked message and can reopen a closed tab without deleting its conversation", () => {
    act(() => { openPanel({ kind: "sides", mid: "mac", sid: "review", side: "chat", at: "reply-7" }); root.render(<Harness />); });
    expect(host.querySelector("[data-side-chat]")?.getAttribute("data-land")).toBe("reply-7");
    act(() => button(t("side-question.close_tab")).click());
    expect(tabs()).toHaveLength(0);
    expect(host.textContent).toContain(t("side-question.empty"));
    act(() => button(t("side-question.history")).click());
    act(() => byText("Side chat").click());
    expect(tabs()).toHaveLength(1);
    expect(host.querySelector("[data-side-chat]")?.getAttribute("data-side-chat")).toBe("chat");
  });
  it("finds saved questions after a fresh open when the parent omits child totals", async () => {
    const requests: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      requests.push(url);
      return new Response(JSON.stringify({ sessions: [side("closed", { title: "Saved question" })], remove: [], has_more: false, total: 1, revision: "r1" }), { headers: { "Content-Type": "application/json" } });
    }));
    act(() => applyCompleteSessions([row("review")], [], { loaded: true, features: ["sessions_list", "sessions_hierarchy"] }));
    act(() => { openPanel({ kind: "sides", mid: "mac", sid: "review", side: "empty" }); root.render(<Harness />); });
    for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
    act(() => button(t("side-question.history")).click());
    expect(byText("Saved question")).toBeDefined();
    expect(requests.some((url) => new URL(url, "http://test").searchParams.get("parent_session_id") === "review")).toBe(true);
    act(() => byText("Saved question").click());
    expect(host.querySelector("[data-side-chat]")?.getAttribute("data-side-chat")).toBe("closed");
  });
  it("continues to name a side's state without exposing its engine", () => {
    expect(sideHint(side("r", { agent: "codex", title: "Review", state: "unread" }), false)).toBe("Review · 完成未看");
  });
});
