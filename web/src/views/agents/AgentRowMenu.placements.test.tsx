// @vitest-environment jsdom
// Focused regression tests for `core/agents.row-menu` (#28869 Phase 5-1):
// - Old Hub and default live recommendation preserve all 16 items in exact legacy order
// - Hiding, pinning, and reordering govern menu rows cleanly without stray leading dividers
// - Host-protected Stop/Interrupt stays reachable at index 0 even if every optional row action is hidden
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { AGENT_ARCHIVES_FEATURE } from "../../lib/agent-archives";
import { resetAgentsDisplay, seedAgentsDisplay } from "../../lib/agents-display";
import type { Session } from "../../lib/types";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementEntry,
} from "../../lib/ui-placements-wire";
import { agentRowMenuItems } from "../AgentRowMenu";
import {
  AGENT_ROW_ARCHIVE,
  AGENT_ROW_DELETE,
  AGENT_ROW_LINK_TODO,
  AGENT_ROW_MENU_DEFAULTS,
  AGENT_ROW_MENU_ENTRY_IDS,
  AGENT_ROW_MENU_REGION,
  AGENT_ROW_MUTE,
  AGENT_ROW_PIN,
  AGENT_ROW_PROMOTE_UNREAD,
  AGENT_ROW_RENAME,
  projectAgentRowMenu,
} from "./agent-row-menu-placements";

function makeSnapshot(overrides: UIPlacementBucket[] = [], includeBaseline = true): PublicPlacements {
  const entries: UIPlacementEntry[] = AGENT_ROW_MENU_ENTRY_IDS.map((id) => ({
    id: uIPlacementID(id),
    visibility: AGENT_ROW_MENU_DEFAULTS[id],
    binding: { hosts: ["web"] },
  }));
  const baseline: UIPlacementBucket[] = includeBaseline
    ? [{ region_id: AGENT_ROW_MENU_REGION, scope: uIPlacementScope("global"), entries }]
    : [];
  return {
    layout: {
      owner: { kind: "hub_public", hub_scope: "hub-test", manager_id: uIPlacementManagerID("m1") },
      revision: uIPlacementRevision("rev-1"),
      baseline,
      overrides,
    },
    recommendation: { digest: "d1", baseline },
  };
}

const sampleSession: Session = {
  machine_id: "m1",
  session_id: "s1",
  title: "Build pipeline",
  cwd: "/repo/app",
  status: "working",
  harness: "claude",
  capabilities: { rename: true, interrupt: true },
} as unknown as Session;

beforeEach(async () => {
  await initI18n("en");
});

describe("core/agents.row-menu live projection", () => {
  it("matches legacy menu items 1:1 on older Hubs and default live recommendations", () => {
    const opts = {
      pinned: false,
      muted: false,
      features: [AGENT_ARCHIVES_FEATURE, "session_delete"],
      onRename: vi.fn(),
      onDelete: vi.fn(),
      onLinkTodo: vi.fn(),
    };
    const legacy = agentRowMenuItems(sampleSession, opts).map((i) => i.key);
    const liveDefault = agentRowMenuItems(sampleSession, { ...opts, placements: makeSnapshot() }).map((i) => i.key);
    expect(liveDefault).toEqual(legacy);
    // a browser's Open in new tab, host navigation, then the host-protected Interrupt
    expect(liveDefault.slice(0, 2)).toEqual(["open-tab", "stop"]);
    expect(liveDefault).toContain("pin");
    expect(liveDefault).toContain("rename");
  });

  it("hides, reorders, and promotes pinned entries while keeping Stop host-protected", () => {
    const snap = makeSnapshot([
      {
        region_id: AGENT_ROW_MENU_REGION,
        scope: uIPlacementScope("web:regular"),
        entries: [
          { id: uIPlacementID(AGENT_ROW_RENAME), visibility: "pinned" },
          { id: uIPlacementID(AGENT_ROW_PIN), visibility: "hidden" },
          { id: uIPlacementID(AGENT_ROW_MUTE), visibility: "hidden" },
          { id: uIPlacementID(AGENT_ROW_DELETE), visibility: "hidden" },
        ],
        order: [uIPlacementID(AGENT_ROW_LINK_TODO), uIPlacementID(AGENT_ROW_ARCHIVE)],
      },
    ]);

    const projected = projectAgentRowMenu(snap, "regular");
    expect(projected.pinned).toEqual([AGENT_ROW_RENAME]);
    expect(projected.visibleOrder[0]).toBe(AGENT_ROW_RENAME);

    const keys = agentRowMenuItems(sampleSession, {
      pinned: false,
      muted: false,
      features: [AGENT_ARCHIVES_FEATURE, "session_delete"],
      onRename: vi.fn(),
      onDelete: vi.fn(),
      onLinkTodo: vi.fn(),
      placements: snap,
      formFactor: "regular",
    }).map((i) => i.key);

    // the host's own (a browser's Open in new tab, Interrupt), then the pinned entry
    expect(keys.slice(0, 3)).toEqual(["open-tab", "stop", "rename"]);
    expect(keys).not.toContain("pin");
    expect(keys).not.toContain("mute");
    expect(keys).not.toContain("delete");
    expect(keys.indexOf("link-todo")).toBeLessThan(keys.indexOf("archive"));
  });

  it("keeps host-protected Interrupt/Stop reachable even when every optional row entry is hidden", () => {
    const hideAll = makeSnapshot([
      {
        region_id: AGENT_ROW_MENU_REGION,
        scope: uIPlacementScope("web:regular"),
        entries: AGENT_ROW_MENU_ENTRY_IDS.map((id) => ({ id: uIPlacementID(id), visibility: "hidden" as const })),
      },
    ]);

    const items = agentRowMenuItems(sampleSession, {
      pinned: false,
      muted: false,
      features: [AGENT_ARCHIVES_FEATURE],
      onRename: vi.fn(),
      onDelete: vi.fn(),
      onLinkTodo: vi.fn(),
      placements: hideAll,
    });
    // host navigation (a browser's Open in new tab) and Interrupt stay when every optional entry is hidden
    expect(items.map((i) => i.key)).toEqual(["open-tab", "stop"]);
    expect(items[0]?.divider).toBeFalsy();
  });

  afterEach(() => {
    resetAgentsDisplay();
  });

  it("keeps core/agents.row-promote-unread hidden by default and reveals it for folded unread rows when enabled", () => {
    seedAgentsDisplay({ show_botmux: false, configured: true, hide_background_unread: true });
    const folded = {
      ...sampleSession,
      status: "done",
      state: "unread",
      background_unread: true,
    } as unknown as Session;
    const baseOpts = {
      pinned: false,
      muted: false,
      features: [AGENT_ARCHIVES_FEATURE],
      onRename: vi.fn(),
      onDelete: vi.fn(),
    };
    // Hidden by default on both older Hubs and default live recommendations.
    expect(agentRowMenuItems(folded, baseOpts).some((i) => i.key === "promote-unread")).toBe(false);
    expect(agentRowMenuItems(folded, { ...baseOpts, placements: makeSnapshot() }).some((i) => i.key === "promote-unread")).toBe(false);

    const enabled = makeSnapshot([
      {
        region_id: AGENT_ROW_MENU_REGION,
        scope: uIPlacementScope("web:regular"),
        entries: [{ id: uIPlacementID(AGENT_ROW_PROMOTE_UNREAD), visibility: "more" }],
      },
    ]);
    const projected = projectAgentRowMenu(enabled, "regular");
    expect(projected.showPromoteUnread).toBe(true);
    const keys = agentRowMenuItems(folded, { ...baseOpts, placements: enabled, formFactor: "regular" }).map((i) => i.key);
    expect(keys).toContain("promote-unread");
    expect(keys.indexOf("promote-unread")).toBe(keys.indexOf("seen") + 1);
  });
});
