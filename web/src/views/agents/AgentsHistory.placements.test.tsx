// @vitest-environment jsdom
// Focused regression tests for `core/agents.history-actions` (#28869 Phase 5-1):
// - Covers HistoryBrowser (`history-filter`, `history-resume`), AgentArchives (`history-filter`, `history-refresh`,
//   `history-restore`), and CompareRuns (`history-refresh`, `history-compare-runs`)
// - Preserves host-protected navigation, open, retry, and pagination controls
import { act, useSyncExternalStore } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const placementsState = vi.hoisted(() => {
  const listeners = new Set<() => void>();
  let value: import("../../lib/ui-placements-client").PublicPlacements | undefined;
  return {
    get: () => value,
    set(next: typeof value) {
      value = next;
      for (const fn of listeners) fn();
    },
    subscribe(fn: () => void) {
      listeners.add(fn);
      return () => { listeners.delete(fn); };
    },
  };
});

vi.mock("../../lib/ui-placements-client", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../../lib/ui-placements-client")>();
  return {
    ...orig,
    usePublicUIPlacements: () => useSyncExternalStore(placementsState.subscribe, placementsState.get, placementsState.get),
  };
});

vi.mock("../../lib/agent-archives", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../../lib/agent-archives")>();
  return {
    ...orig,
    listArchived: vi.fn(async () => [
      {
        machine_id: "m1",
        session_id: "arch-1",
        title: "Archived refactor",
        cwd: "/repo/app",
        status: "done",
        updated_at: new Date().toISOString(),
      },
    ]),
  };
});

import { initI18n } from "../../i18n";
import { AGENT_ARCHIVES_FEATURE } from "../../lib/agent-archives";
import { getState, reset as resetStore } from "../../lib/store";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementEntry,
} from "../../lib/ui-placements-wire";
import { CompareRuns } from "../CompareRuns";
import { AgentArchives } from "./AgentArchives";
import {
  AGENTS_HISTORY_COMPARE_RUNS,
  AGENTS_HISTORY_DEFAULTS,
  AGENTS_HISTORY_ENTRY_IDS,
  AGENTS_HISTORY_FILTER,
  AGENTS_HISTORY_REFRESH,
  AGENTS_HISTORY_REGION,
  AGENTS_HISTORY_RESTORE,
  AGENTS_HISTORY_RESUME,
  projectAgentsHistory,
} from "./agents-history-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function makeSnapshot(overrides: UIPlacementBucket[] = []): PublicPlacements {
  const entries: UIPlacementEntry[] = AGENTS_HISTORY_ENTRY_IDS.map((id) => ({
    id: uIPlacementID(id),
    visibility: AGENTS_HISTORY_DEFAULTS[id],
    binding: { hosts: ["web"] },
  }));
  const baseline: UIPlacementBucket[] = [{ region_id: AGENTS_HISTORY_REGION, scope: uIPlacementScope("global"), entries }];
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

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  resetStore();
  placementsState.set(undefined);
  Object.assign(getState(), {
    loaded: true,
    features: [AGENT_ARCHIVES_FEATURE],
    machines: [{ id: "m1", name: "Mac", online: true } as never],
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  placementsState.set(undefined);
  resetStore();
});

describe("core/agents.history-actions projection and views", () => {
  it("projects all 5 history entries and respects hidden overrides", () => {
    const def = projectAgentsHistory(undefined, "regular");
    expect(def.showFilter).toBe(true);
    expect(def.showResume).toBe(true);
    expect(def.showRefresh).toBe(true);
    expect(def.showRestore).toBe(true);
    expect(def.showCompareRuns).toBe(true);

    const hidden = projectAgentsHistory(
      makeSnapshot([
        {
          region_id: AGENTS_HISTORY_REGION,
          scope: uIPlacementScope("web:regular"),
          entries: [
            { id: uIPlacementID(AGENTS_HISTORY_FILTER), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_HISTORY_RESUME), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_HISTORY_REFRESH), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_HISTORY_RESTORE), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_HISTORY_COMPARE_RUNS), visibility: "hidden" },
          ],
        },
      ]),
      "regular",
    );
    expect(hidden.showFilter).toBe(false);
    expect(hidden.showResume).toBe(false);
    expect(hidden.showRefresh).toBe(false);
    expect(hidden.showRestore).toBe(false);
    expect(hidden.showCompareRuns).toBe(false);
  });

  it("governs filter, refresh, and restore in AgentArchives while keeping back navigation host-protected", async () => {
    placementsState.set(makeSnapshot());
    await act(async () => {
      root.render(<AgentArchives onToggleSidebar={() => {}} />);
    });
    await act(async () => { await Promise.resolve(); });

    expect(host.querySelector(`[data-ui-placement="${AGENTS_HISTORY_REFRESH}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${AGENTS_HISTORY_FILTER}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${AGENTS_HISTORY_RESTORE}"]`)).not.toBeNull();

    await act(async () => {
      placementsState.set(
        makeSnapshot([
          {
            region_id: AGENTS_HISTORY_REGION,
            scope: uIPlacementScope("web:regular"),
            entries: [
              { id: uIPlacementID(AGENTS_HISTORY_REFRESH), visibility: "hidden" },
              { id: uIPlacementID(AGENTS_HISTORY_FILTER), visibility: "hidden" },
              { id: uIPlacementID(AGENTS_HISTORY_RESTORE), visibility: "hidden" },
            ],
          },
        ]),
      );
    });

    expect(host.querySelector(`[data-ui-placement="${AGENTS_HISTORY_REFRESH}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${AGENTS_HISTORY_FILTER}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${AGENTS_HISTORY_RESTORE}"]`)).toBeNull();
    // Host-protected Back button and archived row link stay reachable.
    expect(host.querySelectorAll("header button").length).toBeGreaterThanOrEqual(2);
    expect(host.querySelector('[data-agent-archives] a')).not.toBeNull();
  });

  it("governs refresh and compare review in CompareRuns while keeping Open host-protected", async () => {
    const session = {
      machine_id: "m1",
      session_id: "s-run-1",
      title: "Run 1",
      cwd: "/repo/wt1",
      status: "done",
    } as never;
    const group = {
      id: "cmp-1",
      mid: "m1",
      cwd: "/repo",
      at: Date.now(),
      spec: { launcher: "claude" },
      attachments: false,
      runs: [{ n: 1, branch: "feat/a", cwd: "/repo/wt1", sid: "s-run-1", phase: "launched" as const }],
    };

    placementsState.set(makeSnapshot());
    await act(async () => {
      root.render(
        <CompareRuns
          id="cmp-1"
          onToggleSidebar={() => {}}
          deps={{
            group,
            store: { machines: [{ id: "m1", name: "Mac", online: true } as never], sessions: { m1: [session] }, reviews: true },
            runner: { active: false, holds: false },
            loadReview: async () => ({ files: [] }),
          }}
        />,
      );
    });

    expect(host.querySelector(`[data-ui-placement="${AGENTS_HISTORY_REFRESH}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${AGENTS_HISTORY_COMPARE_RUNS}"]`)).not.toBeNull();

    await act(async () => {
      placementsState.set(
        makeSnapshot([
          {
            region_id: AGENTS_HISTORY_REGION,
            scope: uIPlacementScope("web:regular"),
            entries: [
              { id: uIPlacementID(AGENTS_HISTORY_REFRESH), visibility: "hidden" },
              { id: uIPlacementID(AGENTS_HISTORY_COMPARE_RUNS), visibility: "hidden" },
            ],
          },
        ]),
      );
    });

    expect(host.querySelector(`[data-ui-placement="${AGENTS_HISTORY_REFRESH}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${AGENTS_HISTORY_COMPARE_RUNS}"]`)).toBeNull();
    // Host-protected Open button remains on the run card.
    const cardButtons = [...host.querySelectorAll('[data-run="1"] button')];
    expect(cardButtons.some((b) => /open/i.test(b.textContent ?? ""))).toBe(true);
  });
});
