// An agent's sidebar row is one line, as the phone's Compact List: what it needs from you or what it did (#3195) is in
// its hover card, while the row keeps its state mark, its title's weight and its count.
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { Interaction, Session } from "../lib/types";
import type { RowHoverDetail } from "./SidebarRowHover";

// the sidebar's modules read the colour scheme and this browser's settings when they load
vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  const kept = new Map<string, string>();
  g.localStorage = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v), removeItem: (k: string) => void kept.delete(k) };
});

const fake = vi.hoisted(() => ({ interactions: [] as Interaction[] }));
vi.mock("../lib/store", async (importOriginal) => {
  const real = await importOriginal<typeof import("../lib/store")>();
  return { ...real, useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T) => select({ ...real.getState(), interactions: fake.interactions }) };
});

// the row's hover card, drawn in place (the server renderer has no portals) from what the row hands it on a dwell
vi.mock("react-dom", async (importOriginal) => ({ ...(await importOriginal<typeof import("react-dom")>()), createPortal: (node: ReactNode) => node }));
const hover = vi.hoisted(() => ({ read: undefined as undefined | (() => RowHoverDetail) }));
vi.mock("./SidebarRowHover", async (importOriginal) => {
  const real = await importOriginal<typeof import("./SidebarRowHover")>();
  return { ...real, sidebarRowHover: (read: () => RowHoverDetail) => { hover.read = read; return real.sidebarRowHover(read); } };
});

const { SessionRow } = await import("./shell/navigation/Sidebar");
const { default: SidebarRowHoverCard } = await import("./SidebarRowHoverCard");

const base: Session = { machine_id: "mac", session_id: "s1", title: "补齐网络层的单元测试", cwd: "/code", status: "idle" };
const props = { k: "s:mac/s1", reg: () => () => {}, hover: () => {}, active: false, to: { name: "session", mid: "mac", sid: "s1" } as const, go: () => () => {} };
const render = (s: Session, interactions: Interaction[] = []) => {
  fake.interactions = interactions;
  return renderToStaticMarkup(<SessionRow {...props} s={s} />);
};
const noElement = { querySelector: () => null } as unknown as HTMLElement;
// the hover card of the row drawn last: its plain-text preview. The card names document.body as its portal's place,
// which the server renderer has none of: a stand-in for the call, the mocked portal draws the card in place.
const preview = () => {
  vi.stubGlobal("document", { body: null });
  try {
    const html = renderToStaticMarkup(<SidebarRowHoverCard hover={{ row: noElement, sidebar: noElement, detail: hover.read!() }} onClose={() => {}} />);
    return html.match(/<p data-sidebar-hover-preview[^>]*>(.*?)<\/p>/)?.[1];
  } finally {
    vi.unstubAllGlobals();
  }
};
const mark = (html: string) => html.match(/class="status-mark[^"]*"[^>]*data-state="([^"]+)"/)?.[1];
const titleClass = (html: string) => html.match(/<span class="([^"]*)">补齐网络层的单元测试<\/span>/)?.[1];

describe("an agent's sidebar row (#3195)", () => {
  it("says what its card asks in its hover card, the row keeping its count and its mark", () => {
    const card = { id: "q1", machine_id: "mac", session_id: "s1", kind: "question", questions: [{ question: "网络层的测试用哪个框架？" }] } as Interaction;
    const html = render({ ...base, state: "needs_you", pending_interactions: 1 }, [card]);
    expect(html).not.toContain("data-row-line");
    expect(html).not.toContain("网络层的测试用哪个框架？");
    expect(mark(html)).toBe("needs_you");
    expect(titleClass(html)).toContain("font-medium");
    expect(html).toContain("text-status-needs-ink tabular-nums");
    expect(html).toContain('title="1 个需要你"');
    expect(html).toContain("<span aria-hidden=\"true\">1</span><span class=\"sr-only\">1 个需要你</span>");
    expect(preview()).toBe("向你提问：网络层的测试用哪个框架？");
  });

  it("does not take another agent's card", () => {
    const other = { id: "q2", machine_id: "mac", session_id: "s9", kind: "question", questions: [{ question: "别人的问题" }] } as Interaction;
    const html = render({ ...base, state: "needs_you", attention_reason: "等你在飞书里确认" }, [other]);
    expect(html).not.toContain("别人的问题");
    expect(html).not.toMatch(/tabular-nums[^"]*">\d+<\/span>/);
    expect(preview()).toBe("等你在飞书里确认");
  });

  it("says what it did when it finished unseen, in its hover card, the title in the unread weight", () => {
    const html = render({ ...base, state: "unread", last_text: "发布说明整理好了，按功能分了三段。" });
    expect(html).not.toContain("data-row-line");
    expect(mark(html)).toBe("unread");
    expect(titleClass(html)).toContain("font-medium text-ink");
    expect(preview()).toBe("发布说明整理好了，按功能分了三段。");
  });

  it("stays one line while it works, once seen, and for a Persona conversation", () => {
    expect(render({ ...base, state: "working", last_text: "在跑测试" })).not.toContain("data-row-line");
    expect(render({ ...base, state: "idle", last_text: "好了" })).not.toContain("data-row-line");
    expect(renderToStaticMarkup(<SessionRow {...props} s={{ ...base, state: "unread", last_text: "好了" }} showState={false} />)).not.toContain("data-row-line");
  });

  it("keeps its plan (#5302) off the one-line row while it works", () => {
    const plan = { done: 3, total: 5, current: "Reproducing the crash" };
    const html = render({ ...base, state: "working", plan });
    expect(mark(html)).toBe("working");
    expect(html).not.toContain("data-plan-line");
    expect(html).not.toContain("Reproducing the crash");
    expect(html).not.toContain("flex-col");
  });
});
