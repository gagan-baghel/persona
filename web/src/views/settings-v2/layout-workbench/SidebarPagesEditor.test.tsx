// @vitest-environment jsdom
// Regression tests for Phase 10-7 (browser-local mask aggregation & zero-upload recovery)
// and Phase 11-9 (4-destination sidebar editor with atomic PATCH sidebar_omitted, Settings
// protection, legacy Hub degradation, and PreviewSidebar synchronization).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../../i18n";
import { setPairedToken } from "../../../lib/api";
import * as extensionSlots from "../../../lib/extension-slots";
import { resetManagerChoice } from "../../../lib/manager-choice";
import { resetRoster } from "../../../lib/managers";
import {
  getHiddenNavPages,
  getSidebarRowDisplay,
  isDefaultRowDisplay,
  resetHiddenNavPages,
  resetSidebarRowDisplay,
  setNavPageHidden,
  setSidebarRowDisplayOption,
} from "../../../lib/sidebar-display";
import {
  adoptSidebarOmitted,
  adoptSidebarPrefs,
  getSidebarOmitted,
  getSidebarPrefs,
  resetSidebarPrefs,
} from "../../../lib/sidebar-pages";
import { connect, reset as resetStore } from "../../../lib/store";
import { uIPlacementScope } from "../../../lib/ui-placements-wire";
import { SidebarNavVisibilityGroup } from "../../settings/SidebarNavVisibility";
import { createWorkbenchProjection, withNavigationPreferences } from "./projection";
import { PreviewSidebar } from "./preview/PreviewSidebar";
import { SidebarPagesEditor } from "./SidebarPagesEditor";
import { OMITTED_DESTINATION, useWorkbenchSidebar } from "./useWorkbenchSidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeSocket {
  static OPEN = 1;
  static last: FakeSocket;
  readyState = FakeSocket.OPEN;
  onopen?: () => void;
  onmessage?: (event: { data: string }) => void;
  sent: string[] = [];
  constructor() {
    FakeSocket.last = this;
  }
  send(message: string) {
    this.sent.push(message);
  }
  close() {
    this.readyState = 3;
  }
  push(message: Record<string, unknown>) {
    this.onmessage?.({ data: JSON.stringify(message) });
  }
}

const flush = async (times = 6) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

let host: HTMLDivElement;
let root: Root;

function buildRegions(sidebarVariant?: string) {
  const project = createWorkbenchProjection(undefined);
  const base = project(uIPlacementScope("web:regular"), "regular");
  const withNav = withNavigationPreferences(base, [], false);
  if (!sidebarVariant) return withNav.regionsById;
  const next = new Map(withNav.regionsById);
  const header = next.get("core/navigation.sidebar-header")!;
  next.set("core/navigation.sidebar-header", { ...header, variant: sidebarVariant });
  return next;
}

function EditorHarness({
  compact = false,
  focusedItemId = null,
  syncCanvasToRegion = () => {},
}: {
  compact?: boolean;
  focusedItemId?: string | null;
  syncCanvasToRegion?: (regionId: string) => void;
}) {
  const sidebarPrefs = getSidebarPrefs();
  const sidebar = useWorkbenchSidebar(sidebarPrefs, (edit) => edit());
  return (
    <SidebarPagesEditor
      regionId="core/navigation.sidebar-pages"
      compact={compact}
      assistantName="Persona"
      focusedItemId={focusedItemId}
      sidebar={sidebar}
      syncCanvasToRegion={syncCanvasToRegion}
      jumpToManagement={() => {}}
    />
  );
}

function PreviewHarness({
  showHidden = false,
  sidebarVariant,
  onSelectZone = () => {},
  onSelectItem = () => {},
}: {
  showHidden?: boolean;
  sidebarVariant?: string;
  onSelectZone?: (regionId: string, anchor: HTMLElement | null) => void;
  onSelectItem?: (regionId: string, itemId: string, anchor: HTMLElement | null) => void;
}) {
  const sidebarPrefs = getSidebarPrefs();
  const sidebar = useWorkbenchSidebar(sidebarPrefs, (edit) => edit());
  const regionsById = buildRegions(sidebarVariant);
  return (
    <PreviewSidebar
      assistantName="Persona"
      regionsById={regionsById}
      navArrangement={sidebar.navArrangement}
      activeRegionId="core/navigation.sidebar-pages"
      focusedItemId={null}
      showHidden={showHidden}
      onSelectZone={onSelectZone}
      onSelectItem={onSelectItem}
    />
  );
}

async function connectHub(opts: {
  features: string[];
  initialOmitted?: string[];
  onPatch?: (body: { op: string; page: string }) => Response | Promise<Response>;
}) {
  setPairedToken("test-token");
  const patchCalls: Array<{ op: string; page: string }> = [];
  const putCalls: Array<Record<string, unknown>> = [];
  let omitted = [...(opts.initialOmitted ?? [])];

  const fetchSpy = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const pathname = new URL(String(input), window.location.origin).pathname;
    if (pathname === "/api/v1/navigation") {
      if (init?.method === "PATCH") {
        const body = JSON.parse(String(init.body)) as { op: string; page: string };
        patchCalls.push(body);
        if (opts.onPatch) return opts.onPatch(body);
        if (body.op === "omit_page") {
          if (!omitted.includes(body.page)) omitted.push(body.page);
        } else if (body.op === "restore_page") {
          omitted = omitted.filter((k) => k !== body.page);
        }
        return Response.json({ sidebar_omitted: omitted });
      }
      if (init?.method === "PUT") {
        putCalls.push(JSON.parse(String(init.body)) as Record<string, unknown>);
        return Response.json({ pages: getSidebarPrefs() });
      }
      return Response.json({
        pages: getSidebarPrefs(),
        ...(opts.features.includes("navigation_sidebar_visibility_v1") ? { sidebar_omitted: omitted } : {}),
      });
    }
    return Response.json({});
  });
  vi.stubGlobal("fetch", fetchSpy);
  vi.stubGlobal("WebSocket", FakeSocket);

  connect();
  FakeSocket.last.onopen?.();
  FakeSocket.last.push({
    type: "hello",
    features: opts.features,
    default_manager: "m-owner",
  });
  await flush();
  return { fetchSpy, patchCalls, putCalls, getOmitted: () => omitted };
}

beforeEach(async () => {
  localStorage.clear();
  resetHiddenNavPages();
  resetSidebarRowDisplay();
  resetSidebarPrefs();
  adoptSidebarOmitted([]);
  resetRoster();
  resetManagerChoice();
  resetStore();
  await initI18n("en");
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  resetHiddenNavPages();
  resetSidebarRowDisplay();
  resetSidebarPrefs();
  adoptSidebarOmitted([]);
  resetRoster();
  resetManagerChoice();
  resetStore();
  localStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  await initI18n("zh-Hans");
});

describe("SidebarPagesEditor & PreviewSidebar (Phase 10-7 + 11-9)", () => {
  it("shares omissions with Appearance, clears only matching browser keys and never changes the page arrangement", async () => {
    const hub = await connectHub({ features: ["navigation_sidebar_visibility_v1"], initialOmitted: ["inbox"] });
    setNavPageHidden("inbox", true);
    setNavPageHidden("knowledge", true);
    setNavPageHidden("home", true);
    await act(async () => root.render(<><SidebarNavVisibilityGroup /><EditorHarness /></>));
    const page = (key: string) => host.querySelector<HTMLButtonElement>(`[data-nav-visibility="${key}"]`)!;
    expect(page("settings").disabled).toBe(true);
    expect(page("inbox").getAttribute("aria-checked")).toBe("false");
    expect(page("kb").getAttribute("aria-checked")).toBe("true");
    await act(async () => page("inbox").click());
    expect(host.querySelector('[data-omitted-nav-page="inbox"]')).toBeNull();
    await act(async () => page("kb").click());
    expect(host.querySelector('[data-omitted-nav-page="kb"]')).not.toBeNull();
    expect([...getHiddenNavPages()]).toEqual(["home"]);
    await act(async () => host.querySelector<HTMLButtonElement>('[data-restore-omitted-nav="kb"]')!.click());
    expect(page("kb").getAttribute("aria-checked")).toBe("true");
    expect(hub.patchCalls).toEqual([
      { op: "restore_page", page: "inbox" }, { op: "omit_page", page: "kb" }, { op: "restore_page", page: "kb" },
    ]);
    expect(hub.putCalls).toHaveLength(0);
  });

  it("aggregates browser-local hidden pages and row metadata masks and recovers them with zero server writes", async () => {
    const fetchSpy = vi.fn(() => Promise.resolve(Response.json({})));
    vi.stubGlobal("fetch", fetchSpy);

    setNavPageHidden("review-center", true);
    setNavPageHidden("kb", true);
    setSidebarRowDisplayOption("machineBadge", false);
    setSidebarRowDisplayOption("timestamp", false);

    await act(async () => {
      root.render(<EditorHarness />);
    });
    await flush();

    // Local masks card aggregates both hidden pages and row metadata overrides.
    const localCard = host.querySelector('[data-testid="uil-local-masks-section"]');
    expect(localCard).not.toBeNull();
    expect(localCard!.textContent).toContain("This browser only");
    expect(host.querySelector('[data-local-hidden-page="review-center"]')).not.toBeNull();
    expect(host.querySelector('[data-local-hidden-page="kb"]')).not.toBeNull();
    expect(host.querySelector('[data-local-hidden-row="machineBadge"]')).not.toBeNull();
    expect(host.querySelector('[data-local-hidden-row="timestamp"]')).not.toBeNull();
    // Hidden pages are excluded from visible Top/Groups/More until recovered.
    expect(host.querySelector('[data-nav-page-key="review-center"]')).toBeNull();

    // Recover one page locally -> returns to visible sidebar groups with zero network uploads.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-restore-local-nav="review-center"]')!.click();
    });
    await flush();
    expect(getHiddenNavPages().has("review-center")).toBe(false);
    expect(getHiddenNavPages().has("kb")).toBe(true);
    expect(host.querySelector('[data-local-hidden-page="review-center"]')).toBeNull();
    expect(host.querySelector('[data-nav-page-key="review-center"]')).not.toBeNull();

    // Recover one row metadata option locally.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-restore-local-row="machineBadge"]')!.click();
    });
    await flush();
    expect(getSidebarRowDisplay().machineBadge).toBe(true);
    expect(getSidebarRowDisplay().timestamp).toBe(false);

    // One-click "Use synced settings" clears all remaining local overrides without touching Hub.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="uil-clear-local-masks"]')!.click();
    });
    await flush();
    expect(getHiddenNavPages().size).toBe(0);
    expect(isDefaultRowDisplay(getSidebarRowDisplay())).toBe(true);
    expect(host.querySelector('[data-testid="uil-local-masks-section"]')).toBeNull();
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("supports 4 destinations via atomic PATCH omit_page / restore_page for built-in and extension pages without writing pages.hidden", async () => {
    adoptSidebarPrefs({
      order: ["home", "inbox", "kb", "p:steam/library", "settings"],
      groups: [{ id: "u:work", title: "Work" }],
      assign: { inbox: "u:work" },
      shown: ["home", "inbox"],
      hidden: ["kb"],
    });
    vi.spyOn(extensionSlots, "useLoadedExtensionSlot").mockReturnValue([
      {
        extension: "steam",
        id: "library",
        title: "Steam Library",
        placement: "nav_page",
        group: { id: "ext:games", title: "Games" },
      } as never,
    ]);

    const hub = await connectHub({ features: ["navigation_sidebar_visibility_v1"] });
    hub.putCalls.length = 0;

    await act(async () => {
      root.render(<EditorHarness />);
    });
    await flush();

    // Clear semantic note is visible on capable Hub.
    expect(host.querySelector('[data-testid="uil-nav-semantic-note"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="uil-nav-legacy-hub-note"]')).toBeNull();

    // Inbox select has all 4 destinations including Hide entry only.
    const inboxSelect = host.querySelector<HTMLSelectElement>('[data-group-select="inbox"]')!;
    expect([...inboxSelect.options].some((o) => o.value === OMITTED_DESTINATION)).toBe(true);

    // Choose "Hide entry only" on Inbox -> sends PATCH omit_page and NEVER touches pages.hidden.
    await act(async () => {
      inboxSelect.value = OMITTED_DESTINATION;
      inboxSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();

    expect(hub.patchCalls).toEqual([{ op: "omit_page", page: "inbox" }]);
    expect(hub.putCalls).toHaveLength(0);
    expect(getSidebarPrefs().hidden).toEqual(["kb"]);
    expect(getSidebarPrefs().assign?.inbox).toBe("u:work");
    expect(getSidebarOmitted().has("inbox")).toBe(true);

    // Inbox moves to Hidden entries section and remembers "Returns to Work".
    const omittedInboxRow = host.querySelector('[data-omitted-nav-page="inbox"]')!;
    expect(omittedInboxRow).not.toBeNull();
    expect(omittedInboxRow.textContent).toContain("Returns to Work");
    expect(host.querySelector('[data-nav-page-key="inbox"]')).toBeNull();

    // Dynamic extension page can also be omitted with the quick hide button.
    const omitExtBtn = host.querySelector<HTMLButtonElement>('[data-omit-nav-page="p:steam/library"]')!;
    expect(omitExtBtn).not.toBeNull();
    await act(async () => {
      omitExtBtn.click();
    });
    await flush();
    expect(hub.patchCalls.at(-1)).toEqual({ op: "omit_page", page: "p:steam/library" });
    expect(host.querySelector('[data-omitted-nav-page="p:steam/library"]')).not.toBeNull();

    // Clicking Restore on Inbox sends atomic PATCH restore_page and returns it to Work without rewriting pages.hidden.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-restore-omitted-nav="inbox"]')!.click();
    });
    await flush();
    expect(hub.patchCalls.at(-1)).toEqual({ op: "restore_page", page: "inbox" });
    expect(hub.putCalls).toHaveLength(0);
    expect(getSidebarOmitted().has("inbox")).toBe(false);
    expect(host.querySelector('[data-nav-page-key="inbox"]')).not.toBeNull();
    expect(getSidebarPrefs().assign?.inbox).toBe("u:work");

    // Restoring an omitted extension page straight to More sends PATCH restore_page then updates placement.
    const extSelect = host.querySelector<HTMLSelectElement>('[data-group-select="p:steam/library"]')!;
    expect(extSelect.value).toBe(OMITTED_DESTINATION);
    await act(async () => {
      extSelect.value = "more";
      extSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await flush();
    expect(hub.patchCalls.at(-1)).toEqual({ op: "restore_page", page: "p:steam/library" });
    expect(getSidebarOmitted().has("p:steam/library")).toBe(false);
    expect(getSidebarPrefs().hidden).toContain("p:steam/library");
  });

  it("protects Settings permanently and degrades gracefully on legacy Hubs without navigation_sidebar_visibility_v1", async () => {
    adoptSidebarOmitted(["settings", "inbox"]);
    setNavPageHidden("settings", true);
    setNavPageHidden("review-center", true);

    await connectHub({ features: [] });

    await act(async () => {
      root.render(<EditorHarness />);
    });
    await flush();

    // Settings is always visible, carries protected badge, has NO omit option and NO hide button.
    expect(host.querySelector('[data-nav-page-key="settings"]')).not.toBeNull();
    const protectedBadge = host.querySelector('[data-nav-protected="settings"]');
    expect(protectedBadge).not.toBeNull();
    expect(protectedBadge!.textContent).toContain("Always kept");
    expect(host.querySelector('[data-omit-nav-page="settings"]')).toBeNull();
    const settingsSelect = host.querySelector<HTMLSelectElement>('[data-group-select="settings"]')!;
    expect([...settingsSelect.options].some((o) => o.value === OMITTED_DESTINATION)).toBe(false);

    // Legacy Hub: no fake shared "Hide entry only" controls for any page, clear degradation note.
    expect(host.querySelector('[data-testid="uil-nav-legacy-hub-note"]')).not.toBeNull();
    expect(host.querySelector('[data-omit-nav-page="home"]')).toBeNull();
    const homeSelect = host.querySelector<HTMLSelectElement>('[data-group-select="home"]')!;
    expect([...homeSelect.options].some((o) => o.value === OMITTED_DESTINATION)).toBe(false);
    expect(host.querySelector('[data-testid="uil-nav-omitted-section"]')).toBeNull();

    // Local mask recovery still works cleanly on legacy Hub.
    expect(host.querySelector('[data-local-hidden-page="review-center"]')).not.toBeNull();
  });

  it("surfaces PATCH errors cleanly without retrying or falling back to pages.hidden", async () => {
    const hub = await connectHub({
      features: ["navigation_sidebar_visibility_v1"],
      onPatch: () => Response.json({ error: "Navigation conflict" }, { status: 409 }),
    });
    hub.putCalls.length = 0;

    await act(async () => {
      root.render(<EditorHarness />);
    });
    await flush();

    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-omit-nav-page="inbox"]')!.click();
    });
    await flush();

    expect(hub.patchCalls).toEqual([{ op: "omit_page", page: "inbox" }]);
    expect(hub.putCalls).toHaveLength(0);
    expect(getSidebarPrefs().hidden).not.toContain("inbox");
    expect(host.querySelector('[data-testid="uil-nav-omission-error"]')?.textContent).toContain("Navigation conflict");
  });

  it("ignores local page masks when synced while row metadata still falls back independently", async () => {
    const hub = await connectHub({
      features: ["navigation_sidebar_visibility_v1"],
      initialOmitted: ["inbox"],
    });
    setNavPageHidden("inbox", true);
    setNavPageHidden("review-center", true);
    setSidebarRowDisplayOption("machineBadge", false);

    const onSelectItem = vi.fn();
    await act(async () => {
      root.render(<PreviewHarness onSelectItem={onSelectItem} />);
    });
    await flush();

    // Hidden nav entries are absent from normal preview slots and surfaced via collapsible Hidden tray.
    expect(host.querySelector('[data-ui-placement="nav:inbox"]')).toBeNull();
    expect(host.querySelector('[data-ui-placement="nav:review-center"]')).toBeNull();
    expect(host.querySelector('[data-ui-placement="nav:home"]')).not.toBeNull();

    // Row metadata local mask hides the Machine pill in normal mode and displays local mask recovery strip.
    expect(host.querySelector('[data-ui-placement="core/navigation.conversation-row-machine"]')).toBeNull();
    expect(host.querySelector('[data-testid="uil-preview-local-row-mask"]')).not.toBeNull();

    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-preview-hidden-nav-toggle="true"]')!.click();
    });
    await flush();

    const sharedRow = host.querySelector('[data-preview-hidden-nav="inbox"]')!;
    const localRow = host.querySelector('[data-preview-hidden-nav="review-center"]')!;
    expect(sharedRow.getAttribute("data-mask-source")).toBe("shared");
    expect(localRow).toBeNull();

    // Clicking locate selects sidebar-pages with anchor=null so the editor highlights the hidden row.
    await act(async () => {
      sharedRow.querySelector<HTMLButtonElement>(".uil-preview-hidden-locate")!.click();
    });
    expect(onSelectItem).toHaveBeenCalledWith("core/navigation.sidebar-pages", "nav:inbox", null);

    // Direct restore on shared omission sends atomic PATCH restore_page.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-preview-restore-nav="inbox"]')!.click();
    });
    await flush();
    expect(hub.patchCalls).toEqual([{ op: "restore_page", page: "inbox" }]);
    expect(host.querySelector('[data-ui-placement="nav:inbox"]')).not.toBeNull();

    expect(getHiddenNavPages().has("inbox")).toBe(false);
    expect(getHiddenNavPages().has("review-center")).toBe(true);
    expect(hub.patchCalls).toHaveLength(1);

    // With showHidden=true, locally masked row metadata appears ghosted with data-local-masked="true".
    await act(async () => {
      root.render(<PreviewHarness showHidden onSelectItem={onSelectItem} />);
    });
    await flush();
    const ghostMachine = host.querySelector('[data-ui-placement="core/navigation.conversation-row-machine"]');
    expect(ghostMachine).not.toBeNull();
    expect(ghostMachine!.getAttribute("data-ui-ghost")).toBe("true");
    expect(ghostMachine!.getAttribute("data-local-masked")).toBe("true");

    // Clicking "Use synced settings" in PreviewSidebar clears local row masks.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="uil-preview-clear-row-masks"]')!.click();
    });
    await flush();
    expect(isDefaultRowDisplay(getSidebarRowDisplay())).toBe(true);
    expect(host.querySelector('[data-testid="uil-preview-local-row-mask"]')).toBeNull();

    // Rail mode shows compact hidden indicator when an entry is hidden.
    await act(async () => {
      adoptSidebarOmitted(["kb"]);
      root.render(<PreviewHarness sidebarVariant="rail" />);
    });
    await flush();
    expect(host.querySelector('[data-preview-rail-hidden-nav="true"]')).not.toBeNull();
  });

  it("hides shared restore button in PreviewSidebar on legacy Hubs while keeping local restore functional", async () => {
    await connectHub({ features: [] });
    adoptSidebarOmitted(["inbox"]);
    setNavPageHidden("review-center", true);

    await act(async () => {
      root.render(<PreviewHarness showHidden />);
    });
    await flush();

    expect(host.querySelector('[data-preview-hidden-nav="inbox"]')).not.toBeNull();
    expect(host.querySelector('[data-preview-restore-nav="inbox"]')).toBeNull();
    expect(host.querySelector('[data-preview-restore-nav="review-center"]')).not.toBeNull();
  });

  it("renders natural localized copy in en, zh-Hans, and ja", async () => {
    await connectHub({ features: ["navigation_sidebar_visibility_v1"] });
    setSidebarRowDisplayOption("machineBadge", false);

    for (const [lang, expectedLocal, expectedNote, expectedProtected] of [
      ["en", "This browser only", "Hiding an entry only removes it from the sidebar", "Always kept"],
      ["zh-Hans", "仅本机隐藏", "仅隐藏侧栏入口，不关闭功能", "固定保留"],
      ["ja", "このブラウザのみ", "入口のみを非表示にします", "固定表示"],
    ] as const) {
      await initI18n(lang);
      await act(async () => {
        root.render(<EditorHarness />);
      });
      await flush();
      expect(host.textContent).toContain(expectedLocal);
      expect(host.textContent).toContain(expectedNote);
      expect(host.textContent).toContain(expectedProtected);
    }
  });
});
