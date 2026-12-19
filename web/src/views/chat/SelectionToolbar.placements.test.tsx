// @vitest-environment jsdom
// Runtime projection and DOM regressions for `core/message.selection-toolbar` (#28869 Phase 3-a2).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { setPairedToken } from "../../lib/api";
import { UI_PLACEMENTS_FEATURE } from "../../lib/early-contract";
import { connect, reset as resetStore } from "../../lib/store";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementOwnerRef,
} from "../../lib/ui-placements-wire";
import { CommentBar } from "./CommentBar";
import PinnedMessagePanel from "./PinnedMessagePanel";
import {
  SELECTION_TOOLBAR_DEFAULTS,
  SELECTION_TOOLBAR_ENTRY_IDS,
  SELECTION_TOOLBAR_REGION,
  resolveSelectionToolbarPlacements,
} from "./selection-toolbar-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeSocket {
  static OPEN = 1;
  static last: FakeSocket;
  readyState = FakeSocket.OPEN;
  onopen?: () => void;
  onmessage?: (event: { data: string }) => void;
  sent: string[] = [];
  constructor() { FakeSocket.last = this; }
  send(message: string) { this.sent.push(message); }
  close() { this.readyState = 3; }
  push(message: Record<string, unknown>) { this.onmessage?.({ data: JSON.stringify(message) }); }
}

const PUBLIC_OWNER: UIPlacementOwnerRef = {
  kind: "hub_public",
  hub_scope: "hub-selection-test",
  manager_id: uIPlacementManagerID("m-owner"),
};

function selectionDefaultEntries(): NonNullable<UIPlacementBucket["entries"]> {
  return SELECTION_TOOLBAR_ENTRY_IDS.map((id) => ({
    id: uIPlacementID(id),
    visibility: SELECTION_TOOLBAR_DEFAULTS[id],
    binding: { hosts: ["web"] },
  }));
}

function makePublicSnapshot(opts?: {
  revision?: string;
  adopted?: boolean;
  overrides?: UIPlacementBucket[];
  limit?: number;
}): PublicPlacements {
  const rev = opts?.revision ?? "rev-1";
  const recBucket: UIPlacementBucket = {
    scope: uIPlacementScope("global"),
    region_id: SELECTION_TOOLBAR_REGION,
    ...(opts?.limit !== undefined ? { limit: opts.limit } : {}),
    entries: selectionDefaultEntries(),
  };
  const headerOnlyBucket: UIPlacementBucket = {
    scope: uIPlacementScope("global"),
    region_id: uIPlacementRegionID("core/conversation.header"),
    entries: [{ id: uIPlacementID("core/conversation.tasks"), visibility: "pinned", binding: { hosts: ["web"] } }],
  };
  return {
    layout: {
      owner: PUBLIC_OWNER,
      revision: uIPlacementRevision(rev),
      baseline: opts?.adopted === false ? [headerOnlyBucket] : [headerOnlyBucket, recBucket],
      overrides: opts?.overrides ?? [],
    },
    recommendation: {
      digest: `digest-${rev}`,
      baseline: [headerOnlyBucket, recBucket],
    },
  };
}

let host: HTMLDivElement;
let root: Root;
let phoneMode = false;
const mediaListeners = new Set<() => void>();

const setPhoneMode = (next: boolean) => {
  phoneMode = next;
  Object.defineProperty(window, "innerWidth", { value: next ? 390 : 1440, configurable: true });
  mediaListeners.forEach((fn) => fn());
  window.dispatchEvent(new Event("resize"));
};

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 5));
    });
  }
};

function installPlacementsFetch(getSnapshot: () => PublicPlacements) {
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const path = new URL(url, "http://localhost").pathname;
    if (path === "/api/v1/navigation/placements") {
      return new Response(JSON.stringify(getSnapshot()), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    return new Response("{}", { status: 404 });
  }));
}

async function connectHub(withPlacements = true) {
  setPairedToken("selection-test-token");
  connect();
  FakeSocket.last.onopen?.();
  FakeSocket.last.push({
    type: "hello",
    features: withPlacements ? [UI_PLACEMENTS_FEATURE] : [],
    ...(withPlacements ? { ui_placements_owner: PUBLIC_OWNER } : {}),
  });
  await flush();
}

beforeEach(async () => {
  await initI18n("en");
  phoneMode = false;
  mediaListeners.clear();
  localStorage.clear();
  resetStore();
  Object.defineProperty(window, "innerWidth", { value: 1440, configurable: true });
  Object.defineProperty(window, "innerHeight", { value: 900, configurable: true });
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("matchMedia", (q: string) => ({
    get matches() {
      if (q.includes("max-width: 639px")) return phoneMode;
      return q.includes("fine") && !phoneMode;
    },
    media: q,
    addEventListener(_ev: string, fn: () => void) { mediaListeners.add(fn); },
    removeEventListener(_ev: string, fn: () => void) { mediaListeners.delete(fn); },
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.getSelection()?.removeAllRanges();
  resetStore();
  localStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("resolveSelectionToolbarPlacements (pure projection)", () => {
  it("falls back to all 5 bundled items when snapshot is absent or unadopted", () => {
    expect(resolveSelectionToolbarPlacements(undefined, "regular")).toMatchObject({
      live: false,
      visible: SELECTION_TOOLBAR_ENTRY_IDS,
    });
    expect(resolveSelectionToolbarPlacements(makePublicSnapshot({ adopted: false }), "regular")).toMatchObject({
      live: false,
      visible: SELECTION_TOOLBAR_ENTRY_IDS,
    });
  });

  it("isolates web:regular and web:compact overrides and supports empty visible set", () => {
    const snapshot = makePublicSnapshot({
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: SELECTION_TOOLBAR_REGION,
          order: [uIPlacementID("core/message.selection-translate"), uIPlacementID("core/message.selection-copy")],
          entries: [
            { id: uIPlacementID("core/message.selection-share"), visibility: "hidden" },
            { id: uIPlacementID("core/message.selection-add-image"), visibility: "hidden" },
          ],
        },
        {
          scope: uIPlacementScope("web:compact"),
          region_id: SELECTION_TOOLBAR_REGION,
          entries: SELECTION_TOOLBAR_ENTRY_IDS.map((id) => ({ id: uIPlacementID(id), visibility: "hidden" as const })),
        },
      ],
    });

    const regular = resolveSelectionToolbarPlacements(snapshot, "regular");
    expect(regular.visible).toEqual([
      "core/message.selection-translate",
      "core/message.selection-copy",
      "core/message.selection-ask-on-side",
    ]);
    const compact = resolveSelectionToolbarPlacements(snapshot, "compact");
    expect(compact.visible).toEqual([]);
  });
});

describe("CommentBar & PinnedMessagePanel live `core/message.selection-toolbar` integration", () => {
  it("keeps default order and visibility on older Hubs without placements", async () => {
    installPlacementsFetch(() => makePublicSnapshot());
    await connectHub(false);

    await act(async () => {
      root.render(
        <CommentBar
          selectionText="Selected excerpt"
          onShareImage={vi.fn()}
          onTranslateSelection={vi.fn(async () => "Translated")}
          onSideQuestion={vi.fn()}
          onAddImages={vi.fn(async () => {})}
          onSave={vi.fn()}
          onCancel={vi.fn()}
        />,
      );
    });

    const ids = [...document.querySelectorAll<HTMLElement>("[data-comment-bar] [data-ui-placement]")].map(
      (el) => el.dataset.uiPlacement,
    );
    expect(ids).toEqual(SELECTION_TOOLBAR_ENTRY_IDS);
  });

  it("reorders, hides, and leaves no empty action shell when all items are hidden while protecting Save", async () => {
    let current = makePublicSnapshot({
      revision: "rev-2",
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: SELECTION_TOOLBAR_REGION,
          order: [
            uIPlacementID("core/message.selection-add-image"),
            uIPlacementID("core/message.selection-ask-on-side"),
            uIPlacementID("core/message.selection-copy"),
          ],
          entries: [
            { id: uIPlacementID("core/message.selection-share"), visibility: "hidden" },
            { id: uIPlacementID("core/message.selection-translate"), visibility: "hidden" },
          ],
        },
      ],
    });
    installPlacementsFetch(() => current);
    await connectHub(true);

    const onSave = vi.fn();
    await act(async () => {
      root.render(
        <CommentBar
          selectionText="Selected excerpt"
          onShareImage={vi.fn()}
          onTranslateSelection={vi.fn(async () => "Translated")}
          onSideQuestion={vi.fn()}
          onAddImages={vi.fn(async () => {})}
          onSave={onSave}
          onCancel={vi.fn()}
        />,
      );
    });

    const placed = () =>
      [...document.querySelectorAll<HTMLElement>("[data-comment-bar] [data-ui-placement]")].map(
        (el) => el.dataset.uiPlacement,
      );
    expect(placed()).toEqual([
      "core/message.selection-add-image",
      "core/message.selection-ask-on-side",
      "core/message.selection-copy",
    ]);

    // Hide all 5 entries -> no empty `[data-selection-toolbar-actions]` shell, host-protected Save still works.
    current = makePublicSnapshot({
      revision: "rev-3",
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: SELECTION_TOOLBAR_REGION,
          entries: SELECTION_TOOLBAR_ENTRY_IDS.map((id) => ({ id: uIPlacementID(id), visibility: "hidden" as const })),
        },
      ],
    });
    FakeSocket.last.push({ type: "ui_placements_changed", owner: PUBLIC_OWNER });
    await flush();

    expect(placed()).toEqual([]);
    expect(document.querySelector("[data-selection-toolbar-actions]")).toBeNull();
    const saveBtn = document.querySelector<HTMLButtonElement>("[data-comment-save]")!;
    expect(saveBtn).not.toBeNull();
    act(() => saveBtn.click());
    expect(onSave).toHaveBeenCalledTimes(1);

    // Switch to phone (`web:compact`): web:regular hidden overrides do not leak into web:compact.
    act(() => setPhoneMode(true));
    await flush();
    expect(placed()).toEqual(SELECTION_TOOLBAR_ENTRY_IDS);
  });

  it("renders no empty floating shell bar in read-only PinnedMessagePanel when all selection actions are hidden", async () => {
    let current = makePublicSnapshot({
      revision: "rev-1",
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: SELECTION_TOOLBAR_REGION,
          entries: SELECTION_TOOLBAR_ENTRY_IDS.map((id) => ({ id: uIPlacementID(id), visibility: "hidden" as const })),
        },
      ],
    });
    installPlacementsFetch(() => current);
    await connectHub(true);

    await act(async () => {
      root.render(
        <PinnedMessagePanel
          panel={{
            kind: "message",
            mid: "m1",
            sid: "s1",
            id: "a1#0",
            role: "assistant",
            text: "Alpha beta gamma",
            excerpt: "Alpha beta gamma",
          }}
          onClose={() => {}}
        />,
      );
    });
    await flush();

    // Create a non-collapsed text selection inside the pinned message body.
    const body = host.querySelector<HTMLElement>("[data-pinned-message-body]")!;
    const textNode = body.querySelector("p")?.firstChild ?? body.firstChild!;
    const range = document.createRange();
    range.setStart(textNode, 0);
    range.setEnd(textNode, 5);
    range.getBoundingClientRect = () => ({ left: 100, right: 160, top: 120, bottom: 140, width: 60, height: 20, x: 100, y: 120, toJSON: () => ({}) }) as DOMRect;
    const sel = window.getSelection()!;
    sel.removeAllRanges();
    sel.addRange(range);
    act(() => {
      document.dispatchEvent(new Event("selectionchange"));
    });
    await flush(3);

    // All hidden -> zero empty shell floating bar rendered!
    expect(document.querySelector("[data-pinned-selection-bar]")).toBeNull();

    // Re-enable copy -> floating toolbar appears with only copy button.
    current = makePublicSnapshot({
      revision: "rev-2",
      overrides: [
        {
          scope: uIPlacementScope("web:regular"),
          region_id: SELECTION_TOOLBAR_REGION,
          entries: [
            { id: uIPlacementID("core/message.selection-copy"), visibility: "pinned" },
            { id: uIPlacementID("core/message.selection-share"), visibility: "hidden" },
          ],
        },
      ],
    });
    FakeSocket.last.push({ type: "ui_placements_changed", owner: PUBLIC_OWNER });
    await flush();

    const bar = document.querySelector("[data-pinned-selection-bar]");
    expect(bar).not.toBeNull();
    expect(bar?.querySelector("[data-pinned-selection-copy]")?.getAttribute("aria-label")).toBe(t("chat-messageactions.copy"));
    expect(bar?.querySelector("[data-pinned-selection-share-image]")).toBeNull();
  });
});
