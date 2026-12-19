// A parent's sidebar row carries its child sessions (#5120): its mark is the folded state, its count holds the children's
// cards, and its hover card says what a waiting child asks. The row is one line, as the phone's Compact List: no line
// under the title for the subagents (lib/child-sessions.ts childRollup still counts them).
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { Interaction, Session } from "../lib/types";
import type { RowHoverDetail } from "./SidebarRowHover";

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
const { doneOverviewSubagentsAsk, useOverviewSubagentsAsk } = await import("../lib/subagent-link");

const parent: Session = { machine_id: "mac", session_id: "lead", title: "Migrate the tests", cwd: "/code", status: "idle", state: "idle" };
const props = { k: "s:mac/lead", reg: () => () => {}, hover: () => {}, active: false, to: { name: "session", mid: "mac", sid: "lead" } as const, go: () => () => {} };
const render = (s: Session, interactions: Interaction[] = []) => {
  fake.interactions = interactions;
  return renderToStaticMarkup(<SessionRow {...props} s={s} />);
};
const mark = (html: string) => html.match(/class="status-mark[^"]*"[^>]*data-state="([^"]+)"/)?.[1];
const badge = (html: string) => html.match(/text-status-needs-ink tabular-nums[^"]*"[^>]*><span aria-hidden(?:="true")?>(\d+)<\/span>/)?.[1];
const noElement = { querySelector: () => null } as unknown as HTMLElement;
// the hover card of the row drawn last: its plain-text preview and its status. The card names document.body as its
// portal's place, which the server renderer has none of: a stand-in for the call, the mocked portal draws it in place.
const card = () => {
  vi.stubGlobal("document", { body: null });
  try {
    const html = renderToStaticMarkup(<SidebarRowHoverCard hover={{ row: noElement, sidebar: noElement, detail: hover.read!() }} onClose={() => {}} />);
    return { preview: html.match(/<p data-sidebar-hover-preview[^>]*>(.*?)<\/p>/)?.[1], state: mark(html) };
  } finally {
    vi.unstubAllGlobals();
  }
};

describe("a parent's sidebar row (#5120, #14323)", () => {
  it("draws as before without children, and stays quiet when all children have ended", () => {
    const html = render(parent);
    expect(mark(html)).toBe("idle");
    expect(html).not.toContain("data-children-line");
    expect(badge(html)).toBeUndefined();
    const ended = render({ ...parent, children: { total: 3, working: 0, needs_you: 0 } });
    expect(ended).not.toContain("data-children-line");
  });

  it("works while a child works, on one line", () => {
    const html = render({ ...parent, children: { total: 3, working: 2 } });
    expect(mark(html)).toBe("working");
    expect(html).not.toContain("data-children-line");
    expect(html).not.toContain("flex-col");
    expect(badge(html)).toBeUndefined();
  });

  it("works while a Paseo runtime's background agents or embedded + cross-machine children run", () => {
    // a Paseo runtime parent that lists its running children as its own background agents too
    const paseo = render({ ...parent, source_kind: "runtime", waiting: false, running_subagents: 3, children: { total: 3, working: 2 } });
    expect(mark(paseo)).toBe("working");
    expect(paseo).not.toContain("data-children-line");
    // a Claude parent with 1 embedded subagent + 1 cross-machine A2A child
    const mixed = render({ ...parent, agent: "claude", subagents: [{ id: "a1", session_id: "lead@a1", running: true }], children: { total: 1, working: 1 } });
    expect(mark(mixed)).toBe("working");
    expect(mixed).not.toContain("data-children-line");
  });

  it("needs you when a child asks: its hover card says what, and its count holds it", () => {
    const ask = { id: "c1", machine_id: "mac", session_id: "child", folded_under: "lead", kind: "question", questions: [{ question: "Which test runner?" }] } as Interaction;
    const html = render({ ...parent, children: { total: 3, working: 2, needs_you: 1 } }, [ask]);
    expect(mark(html)).toBe("needs_you");
    expect(badge(html)).toBe("1");
    expect(html).not.toContain("data-row-line");
    expect(html).not.toContain("Which test runner?");
    // the child's question takes the card over the running children
    expect(card()).toEqual({ preview: "向你提问：Which test runner?", state: "needs_you" });
  });

  it("counts its own cards and its same-machine + cross-machine children's cards together", () => {
    const own = { id: "o1", machine_id: "mac", session_id: "lead", kind: "permission", tool_name: "Bash", tool_input: { command: "swift test" } } as Interaction;
    const child = { id: "c1", machine_id: "mac", session_id: "child", folded_under: "lead", kind: "question", questions: [{ question: "Which test runner?" }] } as Interaction;
    const crossChild = { id: "x2", machine_id: "box", session_id: "remote-child", folded_under: "lead", folded_under_machine_id: "mac", kind: "question", questions: [{ question: "Deploy to staging?" }] } as Interaction;
    const other = { id: "x1", machine_id: "other", session_id: "child", folded_under: "lead", kind: "question", questions: [{ question: "Not this one" }] } as Interaction;
    const html = render({ ...parent, state: "needs_you", pending_interactions: 1, children: { total: 2, needs_you: 2 } }, [own, child, crossChild, other]);
    expect(badge(html)).toBe("3");
    expect(html).not.toContain("Not this one");
    // its own card comes first in the hover card, not a child's
    const { preview } = card();
    expect(preview).toContain("swift test");
    expect(preview).not.toContain("Which test runner?");
    expect(preview).not.toContain("Not this one");
  });

  it("registers an overview subagents focus ask when clicking the subtitle", () => {
    expect(typeof useOverviewSubagentsAsk).toBe("function");
    doneOverviewSubagentsAsk("mac", "lead");
  });
});

describe("a Working row whose background commands look stuck (#13744)", () => {
  const since = new Date(Date.now() - 3 * 3600_000 - 60_000).toISOString();
  const bg: Session = { ...parent, status: "done", state: "working", background_working: true, background_stalled_since: since };
  it("stays Working and says how long they have been quiet", () => {
    const html = render(bg);
    expect(mark(html)).toBe("working");
    expect(html).toContain("data-bg-stalled");
    expect(html).toContain("后台命令已 3 小时无活动");
  });
  it("shows nothing for a row without the stall, or one that is not Working", () => {
    expect(render({ ...bg, background_stalled_since: undefined })).not.toContain("data-bg-stalled");
    expect(render({ ...bg, state: "idle", status: "idle" })).not.toContain("data-bg-stalled");
  });
});
