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
  projectWebPreviewToolbar,
  WEB_PREVIEW_COPY_LINK,
  WEB_PREVIEW_OPEN_TAB,
  WEB_PREVIEW_TOOLBAR_REGION,
} from "./web-preview-toolbar-placements";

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
import { LinkPanel } from "./LinkPanel";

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
  webEntry(WEB_PREVIEW_COPY_LINK, "more"),
  webEntry(WEB_PREVIEW_OPEN_TAB, "pinned"),
];

function makePlacements(opts?: {
  adopted?: boolean;
  overrides?: PublicPlacements["layout"]["overrides"];
  limit?: number;
}): PublicPlacements {
  const bucket = {
    scope: uIPlacementScope("global"),
    region_id: uIPlacementRegionID(WEB_PREVIEW_TOOLBAR_REGION),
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
      digest: "digest-web-preview-1",
      baseline: [bucket],
    },
  };
}

describe("core/web-and-document-preview.toolbar projection & runtime wiring", () => {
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
    const legacy = projectWebPreviewToolbar(undefined, "regular");
    const unadopted = projectWebPreviewToolbar(makePlacements({ adopted: false }), "regular");
    const adopted = projectWebPreviewToolbar(makePlacements(), "regular");

    for (const res of [legacy, unadopted, adopted]) {
      expect(res.pinned).toEqual([WEB_PREVIEW_OPEN_TAB]);
      expect(res.more).toEqual([WEB_PREVIEW_COPY_LINK]);
      expect(res.hidden.size).toBe(0);
    }
  });

  it("wires LinkPanel WebPanel header and body actions to live placements", () => {
    act(() => root.render(<LinkPanel url="https://example.com/guide" title="Guide" onClose={() => {}} />));
    // Default state: copy-link in More menu + body, open-tab pinned in body
    expect(host.querySelector('header button[aria-label="More"]')).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WEB_PREVIEW_COPY_LINK}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WEB_PREVIEW_OPEN_TAB}"]`)).not.toBeNull();

    // Promote copy-link to pinned, move open-tab to more
    placementsState.value = makePlacements({
      overrides: [{
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(WEB_PREVIEW_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(WEB_PREVIEW_COPY_LINK), visibility: "pinned" },
          { id: uIPlacementID(WEB_PREVIEW_OPEN_TAB), visibility: "more" },
        ],
      }],
    });
    act(() => root.render(<LinkPanel url="https://example.com/guide" title="Guide" onClose={() => {}} />));
    expect(host.querySelector(`header [data-ui-placement="${WEB_PREVIEW_COPY_LINK}"]`)).not.toBeNull();
    expect(host.querySelector('header button[aria-label="More"]')).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WEB_PREVIEW_OPEN_TAB}"]`)).toBeNull();

    // Hide both entries: overflow trigger and inline actions disappear cleanly
    placementsState.value = makePlacements({
      overrides: [{
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(WEB_PREVIEW_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(WEB_PREVIEW_COPY_LINK), visibility: "hidden" },
          { id: uIPlacementID(WEB_PREVIEW_OPEN_TAB), visibility: "hidden" },
        ],
      }],
    });
    act(() => root.render(<LinkPanel url="https://example.com/guide" title="Guide" onClose={() => {}} />));
    expect(host.querySelector('header button[aria-label="More"]')).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WEB_PREVIEW_COPY_LINK}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WEB_PREVIEW_OPEN_TAB}"]`)).toBeNull();
  });
});
