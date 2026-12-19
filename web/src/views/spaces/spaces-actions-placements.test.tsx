// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementEntry,
  type UIPlacementVisibility,
} from "../../lib/ui-placements-wire";
import {
  PROJECTS_SPACE_ARCHIVE,
  PROJECTS_SPACE_EDIT_README,
  PROJECTS_SPACE_HISTORY,
  PROJECTS_SPACE_LINK_TODO,
  PROJECTS_SPACE_MUTE,
  PROJECTS_SPACE_NEW_CHAT,
  PROJECTS_SPACE_PIN,
  PROJECTS_SPACE_REFRESH,
  PROJECTS_SPACE_UNLINK_TODO,
  PROJECTS_SPACES_ACTIONS_REGION,
  projectSpacesActions,
} from "./spaces-actions-placements";

const placementsState = vi.hoisted(() => ({ value: undefined as PublicPlacements | undefined }));
const narrowState = vi.hoisted(() => ({ value: false }));

vi.mock("../../lib/ui-placements-client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/ui-placements-client")>();
  return {
    ...actual,
    usePublicUIPlacements: () => placementsState.value,
  };
});

vi.mock("../../ui/media-query", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../ui/media-query")>();
  return {
    ...actual,
    useMedia: (query: string) => (query === actual.NARROW ? narrowState.value : false),
  };
});

import { initI18n } from "../../i18n";
import { SpaceMenu } from "../SpaceMenu";
import type { SpaceLike } from "../../lib/agent-filter";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const OWNER = {
  kind: "hub_public" as const,
  hub_scope: "hub-test",
  manager_id: uIPlacementManagerID("m-owner"),
};

const webEntry = (id: string, visibility: UIPlacementVisibility): UIPlacementEntry => ({
  id: uIPlacementID(id),
  visibility,
  binding: { hosts: ["web"] },
});

const RECOMMENDED_ENTRIES: UIPlacementEntry[] = [
  webEntry(PROJECTS_SPACE_HISTORY, "pinned"),
  webEntry(PROJECTS_SPACE_NEW_CHAT, "pinned"),
  webEntry(PROJECTS_SPACE_REFRESH, "pinned"),
  webEntry(PROJECTS_SPACE_PIN, "more"),
  webEntry(PROJECTS_SPACE_MUTE, "more"),
  webEntry(PROJECTS_SPACE_EDIT_README, "more"),
  webEntry(PROJECTS_SPACE_ARCHIVE, "more"),
  webEntry(PROJECTS_SPACE_LINK_TODO, "pinned"),
  webEntry(PROJECTS_SPACE_UNLINK_TODO, "more"),
];

function makePlacements(opts?: {
  adopted?: boolean;
  overrides?: PublicPlacements["layout"]["overrides"];
  limit?: number;
}): PublicPlacements {
  const bucket = {
    scope: uIPlacementScope("global"),
    region_id: uIPlacementRegionID(PROJECTS_SPACES_ACTIONS_REGION),
    entries: RECOMMENDED_ENTRIES,
    ...(opts?.limit !== undefined ? { limit: opts.limit } : {}),
  };
  return {
    layout: {
      owner: OWNER,
      revision: uIPlacementRevision("rev-1"),
      baseline: opts?.adopted === false ? [] : [bucket],
      overrides: opts?.overrides ?? [],
    },
    recommendation: {
      digest: "digest-spaces-1",
      baseline: [bucket],
    },
  };
}

describe("core/projects.spaces-actions projection & runtime wiring", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    placementsState.value = undefined;
    narrowState.value = false;
    await initI18n("en");
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.restoreAllMocks();
  });

  it("matches bundled defaults on legacy Hub, unadopted baseline, and Phase 5-0 baseline", () => {
    const legacy = projectSpacesActions(undefined, "regular");
    const unadopted = projectSpacesActions(makePlacements({ adopted: false }), "regular");
    const adopted = projectSpacesActions(makePlacements(), "regular");

    for (const res of [legacy, unadopted, adopted]) {
      expect(res.pinned).toEqual([
        PROJECTS_SPACE_HISTORY,
        PROJECTS_SPACE_NEW_CHAT,
        PROJECTS_SPACE_REFRESH,
        PROJECTS_SPACE_LINK_TODO,
      ]);
      expect(res.more).toEqual([
        PROJECTS_SPACE_PIN,
        PROJECTS_SPACE_MUTE,
        PROJECTS_SPACE_EDIT_README,
        PROJECTS_SPACE_ARCHIVE,
        PROJECTS_SPACE_UNLINK_TODO,
      ]);
      expect(res.hidden.size).toBe(0);
    }
  });

  it("hides and reorders governed SpaceMenu actions according to live placements", () => {
    const sp: SpaceLike = {
      key: "m1/alpha",
      machineId: "m1",
      name: "alpha",
      sessions: [{
        session_id: "s1",
        machine_id: "m1",
        space_id: "sp-1",
        space_name: "alpha",
        title: "alpha",
        cwd: "/repo/alpha",
        status: "idle",
      }],
    };
    const anchor = document.createElement("button");
    const captured: string[][] = [];
    const renderMenu = (props: { before: readonly { key: string }[] }) => {
      captured.push(props.before.map((item) => item.key));
      return null;
    };
    const commonDeps = {
      store: {
        pins: { sessions: [], spaces: [] },
        mutes: { sessions: [], spaces: [] },
        todos: [{
          id: "t1",
          title: "Ship it",
          created_at: "2026-12-11T00:00:00Z",
          updated_at: "2026-12-11T00:00:00Z",
          spaces: [{ machine_id: "m1", space: "alpha", linked_at: "2026-12-11T00:00:00Z" }],
        }],
        todosSupported: true,
        todosLoaded: true,
        spacesSupported: true,
        machines: [{ id: "m1", name: "Mac", online: true }],
      },
      sources: [],
      canRenameRuntimeSpace: () => true,
      nodeItems: [],
      renderMenu,
    };

    // Default state: link/unlink todo + pin before mute
    act(() => root.render(
      <SpaceMenu sp={sp} anchor={anchor} onClose={() => {}} onRename={() => {}} onMarkSeen={() => {}} deps={commonDeps} />,
    ));
    expect(captured.at(-1)).toContain("relink-todo");
    expect(captured.at(-1)).toContain("unlink-todo");
    expect(captured.at(-1)!.indexOf("pin")).toBeLessThan(captured.at(-1)!.indexOf("mute"));

    // Live override: hide unlink-todo and move mute before pin
    placementsState.value = makePlacements({
      overrides: [{
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(PROJECTS_SPACES_ACTIONS_REGION),
        entries: [{ id: uIPlacementID(PROJECTS_SPACE_UNLINK_TODO), visibility: "hidden" }],
        order: [uIPlacementID(PROJECTS_SPACE_MUTE), uIPlacementID(PROJECTS_SPACE_PIN)],
      }],
    });
    act(() => root.render(
      <SpaceMenu sp={sp} anchor={anchor} onClose={() => {}} onRename={() => {}} onMarkSeen={() => {}} deps={commonDeps} />,
    ));
    expect(captured.at(-1)).not.toContain("unlink-todo");
    expect(captured.at(-1)).toContain("relink-todo");
    expect(captured.at(-1)!.indexOf("mute")).toBeLessThan(captured.at(-1)!.indexOf("pin"));
  });
});
