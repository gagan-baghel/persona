// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { agentIntroducedUnreadCount, applyFilter, filterCounts, isAgentIntroduced, isAgentOrigin, matchesFilter, shownFilters } from "./agent-filter";
import { resetAgentsDisplay, seedAgentsDisplay } from "./agents-display";
import { canPromoteUnread, promoteUnreadSession } from "./agent-actions";
import { runtimeIdentity } from "./runtime-list";
import { heldCounts } from "./seen-outbox";
import { boundedCounts } from "./sessions";
import type { Session } from "./types";
import { AgentIntroducedUnreadControl, resetAgentIntroducedUnreadHintDismissed } from "../views/agents/AgentIntroducedUnreadControl";
import { agentRowMenuItems } from "../views/AgentRowMenu";
import {
  AGENT_ROW_MENU_DEFAULTS,
  AGENT_ROW_MENU_ENTRY_IDS,
  AGENT_ROW_MENU_REGION,
  AGENT_ROW_PROMOTE_UNREAD,
} from "../views/agents/agent-row-menu-placements";
import type { PublicPlacements } from "./ui-placements-client";
import { uIPlacementID, uIPlacementManagerID, uIPlacementRevision, uIPlacementScope } from "./ui-placements-wire";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const NO_MUTES = { spaces: [], sessions: [], allowed: [] };
const mk = (id: string, state: Session["state"], extra: Partial<Session> = {}): Session => ({ machine_id: "m1", session_id: id, title: id, cwd: "/repo", status: state === "unread" ? "done" : state, state, updated_at: "2026-12-01T10:00:00Z", ...extra } as Session);

describe("quiet agent-introduced Unread (#19545)", () => {
  let host: HTMLDivElement | null = null;
  afterEach(() => { host?.remove(); host = null; resetAgentsDisplay(); resetAgentIntroducedUnreadHintDismissed(); });

  it("uses the selective projection for the hidden count without rewriting origin", () => {
    const run = mk("r", "unread", { background_unread: true });
    const handoff = mk("h", "unread", { agent_introduced: true, background_unread: false });
    const rows = [run, handoff];
    expect([isAgentOrigin(run), isAgentOrigin(handoff)]).toEqual([false, true]);
    expect(filterCounts(rows, NO_MUTES, true)).toMatchObject({ unread: 1, agent_introduced_unread: 1 });
    expect(applyFilter(rows, "unread", NO_MUTES, new Set(), true)).toEqual([handoff]);
    expect(applyFilter(rows, "unread", NO_MUTES, new Set(), false)).toEqual(rows);
    expect(applyFilter(rows, "all", NO_MUTES, new Set(), true)).toEqual(rows);
  });

  it("keeps paged held and locate decisions in sync with Unread on canonical rows", () => {
    const kept = mk("held", "unread", { agent_introduced: true, background_unread: false });
    const run = mk("run", "unread", { background_unread: true });
    const legacy = mk("child", "unread", { is_subagent: true });
    for (const row of [kept, run, legacy]) {
      expect(isAgentIntroduced(row)).toBe(!matchesFilter(row, "unread", NO_MUTES, true));
    }
  });

  it("filters, counts, and renders tip/toggle for agent-introduced Unread", () => {
    const u = mk("u1", "unread"), a = mk("a1", "unread", { agent_introduced: true }), n = mk("n1", "needs_you", { agent_introduced: true });
    expect([isAgentIntroduced(u), isAgentIntroduced(a), matchesFilter(a, "unread", NO_MUTES, false), matchesFilter(a, "unread", NO_MUTES, true), matchesFilter(n, "needs", NO_MUTES, true)]).toEqual([false, true, true, false, true]);
    expect(filterCounts([u, a, n], NO_MUTES, false)).toMatchObject({ unread: 2, needs: 1, agent_introduced_unread: 1 });
    expect(filterCounts([u, a, n], NO_MUTES, true)).toMatchObject({ unread: 1, needs: 1, agent_introduced_unread: 1 });
    expect([agentIntroducedUnreadCount([u, a, n], NO_MUTES), applyFilter([u, a, n], "unread", NO_MUTES, new Set(), true).map((s) => s.session_id)]).toEqual([1, ["u1"]]);
    const counts = { total: 3, revision: "1", state: { unread: 2, needs_you: 1 }, machine: {}, project: {}, group: {}, agent_introduced_unread: 1 };
    const now = Date.parse("2026-12-01T10:05:00Z");
    const held = heldCounts(counts, [a], { [runtimeIdentity(a)]: { seenBefore: 0, updatedBefore: Date.parse(a.updated_at!), markedAt: now, sentAt: now, route: "http", answered: false } }, now);
    expect([boundedCounts(counts, false, false).unread, boundedCounts(counts, false, true).unread, held.state.unread, held.agent_introduced_unread]).toEqual([2, 1, 1, 0]);
    host = document.createElement("div"); document.body.appendChild(host);
    const root = createRoot(host); let showing = false;
    const render = () => act(() => { root.render(<AgentIntroducedUnreadControl count={2} showing={showing} onToggleShowing={() => { showing = !showing; }} />); });
    seedAgentsDisplay({ show_botmux: false, configured: true, hide_agent_introduced_unread: false }); render();
    expect(host.querySelector('[data-testid="unread-agent-introduced-hint"]')).not.toBeNull();
    act(() => { host!.querySelector<HTMLButtonElement>('[data-testid="unread-agent-introduced-dismiss"]')?.click(); }); render();
    expect(host.querySelector('[data-testid="unread-agent-introduced-hint"]')).toBeNull();
    act(() => { seedAgentsDisplay({ show_botmux: false, configured: true, hide_agent_introduced_unread: true }); }); render();
    act(() => { host!.querySelector<HTMLButtonElement>('[data-testid="unread-agent-introduced-filter"] button')?.click(); });
    expect(showing).toBe(true); act(() => { root.unmount(); });
  });

  it("offers Keep in Unread only when enabled on folded unread rows and posts to unread-promote", async () => {
    const folded = mk("f1", "unread", { background_unread: true });
    const visible = mk("v1", "unread", { background_unread: false });
    const working = mk("w1", "working", { background_unread: true });
    const baseline = [{
      region_id: AGENT_ROW_MENU_REGION,
      scope: uIPlacementScope("global"),
      entries: AGENT_ROW_MENU_ENTRY_IDS.map((id) => ({
        id: uIPlacementID(id),
        visibility: AGENT_ROW_MENU_DEFAULTS[id],
        binding: { hosts: ["web"] },
      })),
    }];
    const enabledPlacements: PublicPlacements = {
      layout: {
        owner: { kind: "hub_public", hub_scope: "hub-test", manager_id: uIPlacementManagerID("m1") },
        revision: uIPlacementRevision("rev-1"),
        baseline,
        overrides: [{
          region_id: AGENT_ROW_MENU_REGION,
          scope: uIPlacementScope("web:regular"),
          entries: [{ id: uIPlacementID(AGENT_ROW_PROMOTE_UNREAD), visibility: "more" }],
        }],
      },
      recommendation: { digest: "d1", baseline },
    };
    const opts = { muted: false, pinned: false, features: [], onRename: vi.fn(), onDelete: vi.fn() };

    expect(agentRowMenuItems(folded, opts).some((item) => item.key === "promote-unread")).toBe(false);
    const enabledOpts = { ...opts, placements: enabledPlacements, formFactor: "regular" as const };
    // With all quiet rules off, even a row carrying stale background_unread=true is not effectively folded.
    seedAgentsDisplay({ show_botmux: false, configured: true, hide_agent_introduced_unread: false, hide_background_unread: false });
    expect(agentRowMenuItems(folded, enabledOpts).some((item) => item.key === "promote-unread")).toBe(false);
    // With selective quiet rules enabled (broad off), explicit background_unread=true is promotable, while missing background_unread stays visible and non-promotable.
    seedAgentsDisplay({ show_botmux: false, configured: true, hide_agent_introduced_unread: false, unread_settle_hours: 24 });
    const foldedItems = agentRowMenuItems(folded, enabledOpts);
    expect(foldedItems.some((item) => item.key === "promote-unread")).toBe(true);
    expect(agentRowMenuItems(visible, enabledOpts).some((item) => item.key === "promote-unread")).toBe(false);
    expect(agentRowMenuItems(working, enabledOpts).some((item) => item.key === "promote-unread")).toBe(false);
    expect(agentRowMenuItems(folded, { ...enabledOpts, muted: true }).some((item) => item.key === "promote-unread")).toBe(false);

    const introOnly = mk("i1", "unread", { agent_introduced: true });
    expect(matchesFilter(introOnly, "unread", NO_MUTES, true)).toBe(true);
    expect(canPromoteUnread(introOnly)).toBe(false);
    expect(agentRowMenuItems(introOnly, enabledOpts).some((item) => item.key === "promote-unread")).toBe(false);
    // All-folded Unread queue still keeps the "unread" filter tab reachable so Show N remains accessible.
    const allFoldedCounts = filterCounts([folded], NO_MUTES, true);
    expect(allFoldedCounts).toMatchObject({ unread: 0, agent_introduced_unread: 1 });
    expect(shownFilters("all", allFoldedCounts)).toContain("unread");
    expect(boundedCounts({ state: { unread: 2 }, agent_introduced_unread: 2, background_unread: 1 }, false, true, true).unread).toBe(1);

    // Broad hiding off -> non-promotable; broad hiding on -> introOnly without explicit projection is promotable.
    seedAgentsDisplay({ show_botmux: false, configured: true, hide_agent_introduced_unread: false });
    expect(agentRowMenuItems(introOnly, enabledOpts).some((item) => item.key === "promote-unread")).toBe(false);
    seedAgentsDisplay({ show_botmux: false, configured: true, hide_agent_introduced_unread: true });
    expect(agentRowMenuItems(introOnly, enabledOpts).some((item) => item.key === "promote-unread")).toBe(true);

    // Clicking Keep in Unread rechecks readSource() eligibility and passes the freshly resolved row to onPromoteUnread.
    const onPromote = vi.fn();
    let liveRow = folded;
    const promoteItem = agentRowMenuItems(folded, { ...enabledOpts, readSource: () => liveRow, onPromoteUnread: onPromote }).find((i) => i.key === "promote-unread")!;
    liveRow = visible;
    promoteItem.onSelect();
    expect(onPromote).not.toHaveBeenCalled();
    liveRow = folded;
    promoteItem.onSelect();
    expect(onPromote).toHaveBeenCalledWith(folded);

    const calls: { url: string; method?: string; body?: string }[] = [];
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({ url, method: init?.method, body: init?.body as string | undefined });
      return new Response(JSON.stringify({ ok: true, promoted: true }), { status: 200, headers: { "Content-Type": "application/json" } });
    }));
    await promoteUnreadSession("m1", "f1", true);
    expect(calls[0]?.url).toContain("/sessions/m1/f1/unread-promote");
    expect(calls[0]?.method).toBe("POST");
    expect(JSON.parse(calls[0]!.body!)).toEqual({ promoted: true });
    vi.unstubAllGlobals();
  });
});
