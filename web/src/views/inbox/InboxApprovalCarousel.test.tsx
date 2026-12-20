// @vitest-environment jsdom
// End-to-end regression tests for Inbox "Needs you" -> bottom approval carousel targeting
// (interaction_id carry-over, same-session re-targeting, graceful fallback, no hijacking of
// manual paging or live list pushes) and real session/direction/todo title display.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AssistantInfo, Interaction, Item, Session } from "../../lib/types";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});

const transcript = vi.hoisted(() => ({ items: [] as Item[], loading: false, error: "", hasMore: false, streaming: "" }));
vi.mock("../chat/useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("../../lib/panel", async (orig) => ({ ...(await orig<typeof import("../../lib/panel")>()), usePanel: () => null }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string) => {
    if (path === "/mail/accounts") return Promise.resolve({ accounts: [{ id: "a1", email: "me@example.com" }] });
    if (path.startsWith("/inbox")) return Promise.resolve({ items: [] });
    return Promise.resolve({});
  },
}));

const { InboxList } = await import("./InboxList");
const { ChatView } = await import("../shell/chat/ChatView");
const { AssistantActionBar } = await import("../assistant/Tasks");
const { InteractionCard } = await import("../chat/Interactions");
const { t } = await import("../../i18n");
const { cardState, focusedCard, focusedCardKey } = await import("../../lib/card-focus");
const { navigate } = await import("../../lib/router");
const { getState, reset, upsertSession } = await import("../../lib/store");
const { resetInboxForTests } = await import("../../lib/inbox");
const { resetMailForTests } = await import("../../lib/mail");
const { applyLeadersEvent, resetDirectionNames } = await import("../../lib/direction-names");
const { loadPages } = await import("../../lib/lazy-page");
await loadPages();
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const makeCard = (id: string, command: string, createdAt: string, extra: Partial<Interaction> = {}): Interaction => ({
  id,
  machine_id: "hub",
  session_id: "c1",
  session_title: "Persona",
  kind: "permission",
  tool_name: "Bash",
  tool_input: { command, description: `Run ${command}` },
  created_at: createdAt,
  ...extra,
});

const card1 = makeCard("ix_1", "echo first", "2026-12-01T00:00:00Z");
const card2 = makeCard("ix_2", "echo second", "2026-12-01T00:01:00Z");
const card3 = makeCard("ix_3", "echo third", "2026-12-01T00:02:00Z");

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};

const pager = () => host.querySelector("[data-decision-pager]");
const cardEl = (id: string) => host.querySelector(`[data-card="${id}"]`);
const pagerPos = () => pager()?.querySelector("[data-decision-position]")?.textContent?.trim();
const prevBtn = () => pager()?.querySelector<HTMLButtonElement>(`[aria-label="${t("assistant-tasks.previous_decision")}"]`);
const nextBtn = () => pager()?.querySelector<HTMLButtonElement>(`[aria-label="${t("assistant-tasks.next_decision")}"]`);

beforeEach(() => {
  localStorage.clear();
  reset();
  resetInboxForTests();
  resetMailForTests();
  resetDirectionNames();
  transcript.items = [];
  history.replaceState(null, "", "/inbox");

  const assistant: AssistantInfo = {
    machine_id: "hub",
    main: "main-chat",
    leaders: ["c1"],
    conversations: [
      { machine_id: "hub", session_id: "main-chat", title: "Persona", cwd: "/home/u/.persona/assistant", status: "idle", assistant: true },
      { machine_id: "hub", session_id: "c1", title: "1201 | fix | Approval UX", cwd: "/home/u/.persona/assistant", status: "working", assistant: true },
    ],
  };
  upsertSession({ machine_id: "hub", session_id: "c1", title: "1201 | fix | Approval UX", status: "working", state: "needs_you", assistant: true, agent: "claude" } as Session);
  Object.assign(getState(), { loaded: true, assistant, interactions: [card1, card2, card3], answered: {} });

  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  history.replaceState(null, "", "/");
  reset();
  resetDirectionNames();
});

describe("Inbox Needs you -> approval carousel targeting", () => {
  it("carries target interaction_id when clicking the 2nd or 3rd Inbox Needs you card and selects it in the carousel", async () => {
    act(() => root.render(<InboxList />));
    await flush();

    const links = [...host.querySelectorAll<HTMLAnchorElement>("a[href]")];
    expect(links).toHaveLength(3);

    // Click the 2nd Needs you card
    act(() => links[1].click());
    expect(location.pathname).toBe("/persona/c1");
    expect(focusedCard()).toBe("ix_2");

    // Mount target session ChatView -> carousel selects ix_2 (2 / 3)
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant onToggleSidebar={() => {}} />));
    await flush();
    expect(pager()?.contains(cardEl("ix_2"))).toBe(true);
    expect(cardEl("ix_1")).toBeNull();
    expect(pagerPos()).toBe("2 / 3");

    // Go back to Inbox and click the 3rd Needs you card
    history.replaceState(null, "", "/inbox");
    act(() => root.render(<InboxList />));
    await flush();
    const linksAgain = [...host.querySelectorAll<HTMLAnchorElement>("a[href]")];
    act(() => linksAgain[2].click());
    expect(focusedCard()).toBe("ix_3");

    act(() => root.render(<ChatView mid="hub" sid="c1" assistant onToggleSidebar={() => {}} />));
    await flush();
    expect(pager()?.contains(cardEl("ix_3"))).toBe(true);
    expect(pagerPos()).toBe("3 / 3");
  });

  it("gracefully falls back to index 0 when target interaction_id has already disappeared", async () => {
    history.replaceState(cardState("ix_already_resolved"), "", "/persona/c1");
    Object.assign(getState(), { interactions: [card1, card3] });

    act(() => root.render(<ChatView mid="hub" sid="c1" assistant onToggleSidebar={() => {}} />));
    await flush();
    expect(pager()?.contains(cardEl("ix_1"))).toBe(true);
    expect(pagerPos()).toBe("1 / 2");
  });

  it("never hijacks manual paging or dynamic card arrivals after initial target selection", async () => {
    history.replaceState(cardState("ix_2"), "", "/persona/c1");
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant onToggleSidebar={() => {}} />));
    await flush();
    expect(pager()?.contains(cardEl("ix_2"))).toBe(true);
    expect(pagerPos()).toBe("2 / 3");

    // Manually click Next -> ix_3
    act(() => nextBtn()!.click());
    await flush();
    expect(pager()?.contains(cardEl("ix_3"))).toBe(true);
    expect(pagerPos()).toBe("3 / 3");

    // Manually click Prev -> ix_2, then Prev -> ix_1
    act(() => prevBtn()!.click());
    await flush();
    expect(pager()?.contains(cardEl("ix_2"))).toBe(true);
    act(() => prevBtn()!.click());
    await flush();
    expect(pager()?.contains(cardEl("ix_1"))).toBe(true);
    expect(pagerPos()).toBe("1 / 3");

    // WebSocket/polling pushes a brand-new card at the front (index shift!) and resolves ix_2
    const card0 = makeCard("ix_0", "echo zero", "2026-11-30T23:59:00Z");
    Object.assign(getState(), { interactions: [card0, card1, card3] });
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant onToggleSidebar={() => {}} />));
    await flush();
    // Must stay stably on ix_1 (now at position 2 / 3), never pulled back!
    expect(pager()?.contains(cardEl("ix_1"))).toBe(true);
    expect(pagerPos()).toBe("2 / 3");
  });

  it("re-targets accurately when already on the same session and clicking another (or the same) Needs you card, including rapid clicks", async () => {
    navigate({ name: "persona", sid: "c1" }, false, cardState("ix_2"));
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant onToggleSidebar={() => {}} />));
    await flush();
    expect(pager()?.contains(cardEl("ix_2"))).toBe(true);
    expect(pagerPos()).toBe("2 / 3");

    // Staying on /persona/c1, navigate again targeting ix_3
    act(() => navigate({ name: "persona", sid: "c1" }, false, cardState("ix_3")));
    await flush();
    expect(pager()?.contains(cardEl("ix_3"))).toBe(true);
    expect(pagerPos()).toBe("3 / 3");

    // User manually pages back to ix_1
    act(() => prevBtn()!.click());
    act(() => prevBtn()!.click());
    await flush();
    expect(pager()?.contains(cardEl("ix_1"))).toBe(true);

    // Staying on /persona/c1, user clicks ix_3 AGAIN -> fresh cardSeq still switches back to ix_3!
    const beforeKey = focusedCardKey();
    act(() => navigate({ name: "persona", sid: "c1" }, false, cardState("ix_3")));
    expect(focusedCardKey()).not.toBe(beforeKey);
    await flush();
    expect(pager()?.contains(cardEl("ix_3"))).toBe(true);
    expect(pagerPos()).toBe("3 / 3");

    // Rapid consecutive clicks on two different cards settle cleanly on the last clicked card
    act(() => {
      navigate({ name: "persona", sid: "c1" }, false, cardState("ix_1"));
      navigate({ name: "persona", sid: "c1" }, false, cardState("ix_2"));
    });
    await flush();
    expect(pager()?.contains(cardEl("ix_2"))).toBe(true);
    expect(pagerPos()).toBe("2 / 3");
  });

  it("handles async card arrival after page load and respects reload with preserved history state", async () => {
    history.replaceState(cardState("ix_3"), "", "/persona/c1");
    Object.assign(getState(), { interactions: [] });
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant onToggleSidebar={() => {}} />));
    await flush();
    expect(pager()).toBeNull();

    // Cards arrive asynchronously
    Object.assign(getState(), { interactions: [card1, card2, card3] });
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant onToggleSidebar={() => {}} />));
    await flush();
    expect(pager()?.contains(cardEl("ix_3"))).toBe(true);
    expect(pagerPos()).toBe("3 / 3");

    // Simulate reload (unmount + remount keeping history.state)
    act(() => root.unmount());
    root = createRoot(host);
    act(() => root.render(<ChatView mid="hub" sid="c1" assistant onToggleSidebar={() => {}} />));
    await flush();
    expect(pager()?.contains(cardEl("ix_3"))).toBe(true);
    expect(pagerPos()).toBe("3 / 3");
  });

  it("shows real direction/conversation/todo titles in Inbox Needs you rows instead of generic Persona", async () => {
    applyLeadersEvent([{ id: "c1", name: "Web Approval Direction" }]);
    const mainCard = makeCard("ix_main", "echo main", "2026-12-01T00:03:00Z", {
      session_id: "main-chat",
      session_title: "Persona",
      cwd: "/home/u/.persona/assistant",
    });
    Object.assign(getState(), { interactions: [card1, mainCard] });

    act(() => root.render(<InboxList />));
    await flush();

    const rows = [...host.querySelectorAll<HTMLAnchorElement>("a[href]")];
    expect(rows).toHaveLength(2);
    expect(rows[0].textContent).toContain("Web Approval Direction");
    expect(rows[1].textContent).toContain("Persona");
  });

  it("does not replay an already-consumed routeCardKey after a temporary commandReveal ends", async () => {
    Object.assign(getState(), { interactions: [card1, card2, card3] });
    const routeKey = focusedCardKey(cardState(card2.id));
    act(() => root.render(
      <AssistantActionBar conversation="c1" ownAsks={[]} turnAsks={[card1, card2, card3]} taskDecisions={[]}
        focusDecision={routeKey} openDecisionSource={() => {}} />,
    ));
    await flush();
    expect(pager()?.contains(cardEl("ix_2"))).toBe(true);
    expect(pagerPos()).toBe("2 / 3");

    // Temporary commandReveal jumps to ix_3
    act(() => root.render(
      <AssistantActionBar conversation="c1" ownAsks={[]} turnAsks={[card1, card2, card3]} taskDecisions={[]}
        focusDecision={`${card3.id}\x00c1`} openDecisionSource={() => {}} />,
    ));
    await flush();
    expect(pager()?.contains(cardEl("ix_3"))).toBe(true);
    expect(pagerPos()).toBe("3 / 3");

    // commandReveal finishes and prop falls back to the already-consumed routeKey -> must stay on ix_3
    act(() => root.render(
      <AssistantActionBar conversation="c1" ownAsks={[]} turnAsks={[card1, card2, card3]} taskDecisions={[]}
        focusDecision={routeKey} openDecisionSource={() => {}} />,
    ));
    await flush();
    expect(pager()?.contains(cardEl("ix_3"))).toBe(true);
    expect(pagerPos()).toBe("3 / 3");
  });

  it("keeps action bar DOM, open tray, and capsule identity mounted across cards.length 0 <-> 1 transitions", async () => {
    act(() => root.render(
      <AssistantActionBar conversation="c1" ownAsks={[]} turnAsks={[]} taskDecisions={[]} openDecisionSource={() => {}} />,
    ));
    await flush();
    const barBefore = host.querySelector("[data-assistant-actionbar]");
    const needsBtnBefore = host.querySelector<HTMLButtonElement>("[data-tray-entry='needs']");
    expect(barBefore).not.toBeNull();
    expect(needsBtnBefore).not.toBeNull();

    // Open the Needs you tray before a decision card arrives
    act(() => needsBtnBefore!.click());
    await flush();
    const trayId = needsBtnBefore!.getAttribute("aria-controls");
    expect(trayId).toBeTruthy();
    const trayBefore = document.getElementById(trayId!);
    expect(trayBefore).not.toBeNull();

    // Card arrives (0 -> 1): action bar, open tray, and capsule must stay the exact same DOM nodes
    Object.assign(getState(), { interactions: [card1] });
    act(() => root.render(
      <AssistantActionBar conversation="c1" ownAsks={[]} turnAsks={[card1]} taskDecisions={[]} openDecisionSource={() => {}} />,
    ));
    await flush();
    expect(host.querySelector("[data-assistant-actionbar]")).toBe(barBefore);
    expect(host.querySelector("[data-tray-entry='needs']")).toBe(needsBtnBefore);
    expect(document.getElementById(trayId!)).toBe(trayBefore);
    expect(host.querySelector("[data-decision-entry]")).not.toBeNull();

    // Card resolves (1 -> 0): action bar, open tray, and capsule still remain mounted
    Object.assign(getState(), { interactions: [] });
    act(() => root.render(
      <AssistantActionBar conversation="c1" ownAsks={[]} turnAsks={[]} taskDecisions={[]} openDecisionSource={() => {}} />,
    ));
    await flush();
    expect(host.querySelector("[data-assistant-actionbar]")).toBe(barBefore);
    expect(host.querySelector("[data-tray-entry='needs']")).toBe(needsBtnBefore);
    expect(document.getElementById(trayId!)).toBe(trayBefore);
  });

  it("prevents BashPermissionCard from leaking private, health, or cross-manager titles", async () => {
    upsertSession({
      machine_id: "hub", session_id: "health-s", title: "Private medical lab", cwd: "/home/u/.persona/health",
      status: "working", space: "health",
    });
    upsertSession({
      machine_id: "hub", session_id: "tenant-b", title: "Other tenant secret", cwd: "/work/tenant-b",
      status: "working", manager: "mgr-b",
    });

    const healthCard = makeCard("ix_h", "echo health", "2026-12-01T00:05:00Z", {
      session_id: "health-s", session_title: "Persona", task_title: "Medical task", cwd: "/home/u/.persona/health",
    });
    const privateCard = makeCard("ix_p", "echo priv", "2026-12-01T00:06:00Z", {
      session_id: "c1", session_title: "Persona", private: true, task_title: "Confidential task", cwd: "/work/secret-dir",
    });
    const crossMgrCard = makeCard("ix_xm", "echo tenant", "2026-12-01T00:07:00Z", {
      session_id: "tenant-b", session_title: "Persona", manager: "mgr-a", cwd: "/work/tenant-a",
    });

    Object.assign(getState(), { interactions: [healthCard, privateCard, crossMgrCard] });
    act(() => root.render(
      <>
        <InteractionCard ix={healthCard} />
        <InteractionCard ix={privateCard} />
        <InteractionCard ix={crossMgrCard} />
      </>,
    ));
    await flush();

    const text = host.textContent ?? "";
    expect(text).not.toContain("Private medical lab");
    expect(text).not.toContain("Medical task");
    expect(text).not.toContain("Confidential task");
    expect(text).not.toContain("secret-dir");
    expect(text).not.toContain("Other tenant secret");
    expect(text).not.toContain("tenant-a");
  });
});
