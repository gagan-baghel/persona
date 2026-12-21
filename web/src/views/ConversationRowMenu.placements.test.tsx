// @vitest-environment jsdom
// Focused regression tests for `core/navigation.sidebar-conversation-menu` runtime projection (#28869 Phase 4-C2):
// - Legacy Hub (undefined snapshot), unadopted baseline, and default recommendation preserve 100% identical items & dividers
// - Hide, show (pinned), tuck (more), and reorder across web:regular / web:compact scopes
// - Group block visibility and divider hygiene (no orphan leading dividers)
// - Empty menu safety (built-in supervisor with copy hidden closes cleanly without rendering an empty popup)
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { COMPACT_FEATURE, NEW_MAIN_FEATURE } from "../lib/compaction";
import { CONVERSATION_DELETE_FEATURE } from "../lib/conversation-delete";
import { CLEAR_MAIN_FEATURE } from "../lib/main-clear";
import { setManualReadLocal } from "../lib/manual-read";
import { getState, reset as resetStore } from "../lib/store";
import type { ConversationGroup, Session } from "../lib/types";
import type { PublicPlacements } from "../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementEntry,
  type UIPlacementOwnerRef,
  type UIPlacementVisibility,
} from "../lib/ui-placements-wire";
import {
  applySidebarConversationMenuPlacements,
  resolveSidebarConversationMenuPlacements,
  SIDEBAR_CONVERSATION_MENU_ENTRY_IDS,
  SIDEBAR_CONVERSATION_MENU_REGION,
  type SidebarConversationMenuEntryID,
} from "./sidebar-conversation-menu-placements";

const placementState = vi.hoisted(() => ({
  value: undefined as PublicPlacements | undefined,
  narrow: false,
}));

vi.mock("../lib/ui-placements-client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/ui-placements-client")>();
  return {
    ...actual,
    usePublicUIPlacements: () => placementState.value,
  };
});

vi.mock("../lib/viewport", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/viewport")>();
  return {
    ...actual,
    useMedia: () => placementState.narrow,
  };
});

import { ConversationRowMenu, type ConversationRowMenuViewProps } from "./ConversationRowMenu";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const OWNER: UIPlacementOwnerRef = {
  kind: "hub_public",
  hub_scope: "hub-test",
  manager_id: uIPlacementManagerID("m-owner"),
};

function makeRecommendedEntries(): UIPlacementEntry[] {
  return SIDEBAR_CONVERSATION_MENU_ENTRY_IDS.map((id) => ({
    id: uIPlacementID(id),
    visibility: "more" as const,
    binding: { hosts: ["web"] as ("web")[] },
  }));
}

function makeSnapshot(opts?: {
  adopted?: boolean;
  overrides?: UIPlacementBucket[];
}): PublicPlacements {
  const recEntries = makeRecommendedEntries();
  return {
    layout: {
      owner: OWNER,
      revision: uIPlacementRevision("rev-1"),
      baseline: opts?.adopted === false
        ? []
        : [
            {
              region_id: SIDEBAR_CONVERSATION_MENU_REGION,
              scope: uIPlacementScope("global"),
              entries: recEntries,
            },
          ],
      overrides: opts?.overrides ?? [],
    },
    recommendation: {
      digest: "digest-menu-1",
      baseline: [
        {
          region_id: SIDEBAR_CONVERSATION_MENU_REGION,
          scope: uIPlacementScope("global"),
          entries: recEntries,
        },
      ],
    },
  };
}

function makeSession(patch: Partial<Session> = {}): Session {
  return {
    machine_id: "hub",
    session_id: "conv-1",
    manager: "mgr-1",
    status: "idle",
    title: "Weekly Plan",
    cwd: "",
    assistant: true,
    updated_at: "2026-12-11T00:00:00Z",
    ...patch,
  };
}

let host: HTMLDivElement;
let anchor: HTMLButtonElement;
let root: Root;

beforeEach(() => {
  Object.assign(globalThis, {
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
  });
  placementState.value = undefined;
  placementState.narrow = false;
  resetStore();
  setManualReadLocal(false);
  getState().features = [COMPACT_FEATURE, CLEAR_MAIN_FEATURE, NEW_MAIN_FEATURE, CONVERSATION_DELETE_FEATURE];
  host = document.createElement("div");
  anchor = document.createElement("button");
  document.body.append(host, anchor);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  anchor.remove();
  setManualReadLocal(false);
  resetStore();
  vi.restoreAllMocks();
});

function captureItems(props: {
  s: Session;
  main: boolean;
  leader?: boolean;
  builtIn?: boolean;
  canDelete?: boolean;
  canMoveToDirection?: boolean;
  groups?: readonly ConversationGroup[];
  group?: string;
  order?: readonly Session[];
}) {
  let captured: ConversationRowMenuViewProps | null = null;
  act(() => {
    root.render(
      <ConversationRowMenu
        s={props.s}
        main={props.main}
        leader={props.leader}
        builtIn={props.builtIn}
        anchor={anchor}
        onClose={vi.fn()}
        order={props.order}
        groups={props.groups}
        group={props.group}
        onGroup={props.groups ? vi.fn() : undefined}
        deps={{
          canDelete: props.canDelete ?? true,
          canMoveToDirection: props.canMoveToDirection ?? false,
          mainCapabilities: props.main
            ? { canCompact: true, canClearMain: true, canNewMain: true, clearingMain: false }
            : undefined,
          renderView: (view) => {
            captured = view;
            return null;
          },
        }}
      />,
    );
  });
  return captured!.items.map((item) => ({ key: item.key, divider: Boolean(item.divider) }));
}

describe("core/navigation.sidebar-conversation-menu projection", () => {
  it("preserves 100% identical items and dividers for legacy Hub, unadopted baseline, and default recommendation", () => {
    setManualReadLocal(true);
    const s = makeSession({ state: "unread", status: "idle" });
    const other = makeSession({ session_id: "conv-2" });
    const groups: ConversationGroup[] = [{ tag: "Work", color: "blue" }];

    // 1. Legacy Hub (no snapshot)
    placementState.value = undefined;
    const legacyOrdinary = captureItems({
      s,
      main: false,
      canDelete: true,
      canMoveToDirection: true,
      groups,
      group: "Work",
      order: [s, other],
    });
    const legacyMain = captureItems({ s, main: true });

    // a browser's Open in new tab heads every row's menu: host navigation, not a placement entry (2026-12-11)
    expect(legacyOrdinary.map((i) => i.key)).toEqual([
      "open-tab",
      "group-new",
      "group-move",
      "group-out",
      "mark-read",
      "leader",
      "move-to-direction",
      "rename",
      "archive",
      "copy",
      "move-up",
      "move-down",
      "delete",
      "end",
    ]);
    expect(legacyMain.map((i) => i.key)).toEqual(["open-tab", "mark-read", "compact", "clear", "newmain", "copy", "end"]);

    // 2. Unadopted baseline (Hub recommends region, layout hasn't adopted it yet)
    placementState.value = makeSnapshot({ adopted: false });
    expect(resolveSidebarConversationMenuPlacements(placementState.value, "regular").live).toBe(false);
    expect(
      captureItems({ s, main: false, canDelete: true, canMoveToDirection: true, groups, group: "Work", order: [s, other] }),
    ).toEqual(legacyOrdinary);
    expect(captureItems({ s, main: true })).toEqual(legacyMain);

    // 3. Adopted default recommendation (all 10 entries at `more` in canonical order)
    placementState.value = makeSnapshot({ adopted: true });
    const resolved = resolveSidebarConversationMenuPlacements(placementState.value, "regular");
    expect(resolved.live).toBe(true);
    expect(resolved.isDefault).toBe(true);
    expect(
      captureItems({ s, main: false, canDelete: true, canMoveToDirection: true, groups, group: "Work", order: [s, other] }),
    ).toEqual(legacyOrdinary);
    expect(captureItems({ s, main: true })).toEqual(legacyMain);
  });

  it("hides entries cleanly, keeps host-owned rows intact, and avoids orphan leading dividers", () => {
    const s = makeSession({ status: "idle" });
    const other = makeSession({ session_id: "conv-2" });
    const groups: ConversationGroup[] = [{ tag: "Work", color: "blue" }];

    placementState.value = makeSnapshot({
      overrides: [
        {
          region_id: SIDEBAR_CONVERSATION_MENU_REGION,
          scope: uIPlacementScope("web:regular"),
          entries: [
            { id: uIPlacementID("core/navigation.conversation-group"), visibility: "hidden" },
            { id: uIPlacementID("core/navigation.conversation-archive"), visibility: "hidden" },
            { id: uIPlacementID("core/navigation.conversation-delete"), visibility: "hidden" },
          ],
        },
      ],
    });

    const items = captureItems({
      s,
      main: false,
      canDelete: true,
      canMoveToDirection: true,
      groups,
      group: "Work",
      order: [s, other],
    });
    expect(items.map((i) => i.key)).toEqual([
      "open-tab",
      "leader",
      "move-to-direction",
      "rename",
      "copy",
      "move-up",
      "move-down",
      "end",
    ]);
    // Hiding the group block must never leave an orphan divider on the first row; the host's Open in new tab keeps its
    // hairline under it
    expect(items[0]).toEqual({ key: "open-tab", divider: false });
    expect(items[1]).toEqual({ key: "leader", divider: true });
  });

  it("supports pinned promotion, reordered more entries, and separate web:regular / web:compact scopes", () => {
    const s = makeSession({ status: "offline" });
    const orderOverride: SidebarConversationMenuEntryID[] = [
      "core/navigation.conversation-group",
      "core/navigation.conversation-mark-read",
      "core/navigation.conversation-compact",
      "core/navigation.conversation-clear",
      "core/navigation.conversation-new-main",
      "core/navigation.conversation-move-direction",
      "core/navigation.conversation-copy-id",
      "core/navigation.conversation-archive",
      "core/navigation.conversation-rename",
      "core/navigation.conversation-delete",
    ];
    placementState.value = makeSnapshot({
      overrides: [
        {
          region_id: SIDEBAR_CONVERSATION_MENU_REGION,
          scope: uIPlacementScope("web:regular"),
          entries: [{ id: uIPlacementID("core/navigation.conversation-archive"), visibility: "pinned" }],
          order: orderOverride.map(uIPlacementID),
        },
        {
          region_id: SIDEBAR_CONVERSATION_MENU_REGION,
          scope: uIPlacementScope("web:compact"),
          entries: [{ id: uIPlacementID("core/navigation.conversation-rename"), visibility: "hidden" }],
        },
      ],
    });

    // Desktop (`web:regular`): archive pinned to top, copy-id reordered before rename
    placementState.narrow = false;
    const regular = captureItems({ s, main: false, canDelete: true });
    // the pinned entry above everything; the host's Open in new tab (a browser) keeps its place at the head of the rest
    expect(regular.map((i) => i.key)).toEqual(["archive", "open-tab", "leader", "copy", "rename", "delete"]);
    expect(regular[0]).toEqual({ key: "archive", divider: false });
    expect(regular[1]).toEqual({ key: "open-tab", divider: true });
    expect(regular[2]).toEqual({ key: "leader", divider: true });

    // Rendered DOM menu respects the projected order
    act(() => {
      root.render(
        <ConversationRowMenu
          s={s}
          main={false}
          anchor={anchor}
          onClose={vi.fn()}
          deps={{ canDelete: true }}
        />,
      );
    });
    const labels = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].map((el) => el.textContent?.trim() ?? "");
    expect(labels[0]).toContain(t("conversation-menu.archive"));
    expect(labels.findIndex((l) => l.includes(t("conversation-menu.copy_id")))).toBeLessThan(
      labels.findIndex((l) => l.includes(t("conversation-menu.rename"))),
    );

    // Compact (`web:compact`): rename hidden while regular's pinned/order overrides stay isolated
    placementState.narrow = true;
    const compact = captureItems({ s, main: false, canDelete: true });
    expect(compact.map((i) => i.key)).toEqual(["open-tab", "leader", "archive", "copy", "delete"]);
  });

  it("closes cleanly without rendering an empty popup when all menu actions are hidden", () => {
    const s = makeSession({ status: "offline" });
    const onClose = vi.fn();
    placementState.value = makeSnapshot({
      overrides: [
        {
          region_id: SIDEBAR_CONVERSATION_MENU_REGION,
          scope: uIPlacementScope("web:regular"),
          entries: [{ id: uIPlacementID("core/navigation.conversation-copy-id"), visibility: "hidden" }],
        },
      ],
    });

    const show = () => act(() => {
      root.render(
        <ConversationRowMenu
          s={s}
          main={false}
          builtIn
          anchor={anchor}
          onClose={onClose}
          deps={{ canDelete: false }}
        />,
      );
    });

    // in a browser the host's own Open in new tab is left (2026-12-11): the menu holds it alone
    show();
    expect([...document.querySelectorAll('[role="menuitem"]')].map((el) => el.textContent?.trim())).toEqual([t("conversation-menu.open_in_new_tab")]);
    expect(onClose).not.toHaveBeenCalled();
    act(() => root.render(<></>));

    // the desktop app has no tabs: nothing is left, and the menu closes without an empty popup
    (window as { personaDesktop?: unknown }).personaDesktop = {};
    try {
      show();
      expect(document.querySelector('[role="menu"]')).toBeNull();
      expect(document.querySelectorAll('[role="menuitem"]')).toHaveLength(0);
      expect(onClose).toHaveBeenCalledTimes(1);
    } finally {
      delete (window as { personaDesktop?: unknown }).personaDesktop;
    }
  });

  it("rejects unknown fixed keys even before adoption and with a customized menu", () => {
    const items = ["open-tab", "unknown", "rename", "leader", "end"].map(key => ({ key, label: key, onSelect: vi.fn() }));
    const hidden = makeSnapshot({ overrides: [{
      scope: uIPlacementScope("web:regular"),
      region_id: SIDEBAR_CONVERSATION_MENU_REGION,
      entries: [{ id: uIPlacementID("core/navigation.conversation-rename"), visibility: "hidden" }],
    }] });
    for (const snapshot of [undefined, makeSnapshot({ adopted: false }), makeSnapshot({}), hidden]) {
      const resolved = resolveSidebarConversationMenuPlacements(snapshot, "regular");
      expect(applySidebarConversationMenuPlacements(items, resolved).map(item => item.key)).toEqual(
        snapshot === hidden ? ["open-tab", "leader", "end"] : ["open-tab", "rename", "leader", "end"],
      );
    }
  });

  it("honors bucket limit on pinned entries by overflowing excess pinned entries to more", () => {
    const snap = makeSnapshot({
      overrides: [
        {
          region_id: SIDEBAR_CONVERSATION_MENU_REGION,
          scope: uIPlacementScope("web:regular"),
          limit: 1,
          entries: [
            { id: uIPlacementID("core/navigation.conversation-rename"), visibility: "pinned" as UIPlacementVisibility },
            { id: uIPlacementID("core/navigation.conversation-archive"), visibility: "pinned" as UIPlacementVisibility },
          ],
        },
      ],
    });
    const resolved = resolveSidebarConversationMenuPlacements(snap, "regular");
    expect(resolved.pinned).toEqual(["core/navigation.conversation-rename"]);
    expect(resolved.more[0]).toBe("core/navigation.conversation-archive");

    const applied = applySidebarConversationMenuPlacements(
      [
        { key: "rename", label: "Rename", onSelect: () => {} },
        { key: "archive", label: "Archive", onSelect: () => {} },
      ],
      resolved,
    );
    expect(applied.map((i) => i.key)).toEqual(["rename", "archive"]);
    expect(applied[1]?.divider).toBe(true);
  });
});
