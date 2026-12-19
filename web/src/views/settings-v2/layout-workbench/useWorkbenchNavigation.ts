import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../../i18n";
import type { SettingsV2Route } from "../../../lib/settings/compat-routes";
import { webUIPlacementScope, type UIPlacementFormFactor } from "../../../lib/ui-placements-projection";
import { uIPlacementScope, type UIPlacementScope } from "../../../lib/ui-placements-wire";
import { scrollBehavior } from "../../../ui/stream/motion";
import { COMPOSER_SAVED_PROMPTS_REGION } from "../../chat/composer-saved-prompt-placements";
import {
  getWorkbenchItem,
  getWorkbenchRegion,
  type WorkbenchManagementLink,
  type WorkbenchScene,
} from "../interface-layout-catalog";
import { COPY_TARGET_OPTIONS, type TargetScopeMode } from "../interface-layout-model";
import type { FeedFilter } from "./projection";
import {
  createWorkbenchSelection,
  deriveFloatBarState,
  deriveRegionPopoverState,
  selectWorkbenchItem,
  selectWorkbenchRegion,
  withSelectionScope,
  type DerivedFloatBarState,
  type DerivedRegionPopoverState,
  type SelectionOverlayAnchor,
  type WorkbenchSelection,
  type WorkbenchSelectionSurface,
} from "./selection";

export interface InterfaceLayoutPageProps {
  onNavigate?: (
    route: SettingsV2Route,
    opts?: { returnToLayout?: { sourceLabel: string } },
  ) => void;
}

export type FloatBarState = DerivedFloatBarState;

export type RegionPopoverState = DerivedRegionPopoverState;

export type PreviewHost = "web" | "ios" | "android" | "harmony";

export const PREVIEW_HOST_OPTIONS: readonly PreviewHost[] = ["web", "ios", "android", "harmony"];

export interface ScopeMismatchInfo {
  reason: "viewport" | "host" | "region";
  suggestedScope: UIPlacementScope;
}

export interface LocateTargetOptions {
  regionId: string;
  itemId?: string;
  isHidden?: boolean;
}

type ToolbarMenu = "locate" | "previewHost" | "scope" | "copy" | "history" | "restore";

function escapeAttrValue(value: string): string {
  return value.replace(/\\/g, "\\\\").replace(/"/g, '\\"');
}

export function scopeForPreview(host: PreviewHost, viewport: UIPlacementFormFactor): UIPlacementScope {
  return uIPlacementScope(`${host}:${viewport}`);
}

export function scopeLabelFor(scope: UIPlacementScope): string {
  const option = COPY_TARGET_OPTIONS.find((candidate) => candidate.scope === scope);
  if (!option) return scope;
  return option.sizeLabelKey ? `${t(option.labelKey)} · ${t(option.sizeLabelKey)}` : t(option.labelKey);
}

export function previewLabelFor(host: PreviewHost, viewport: UIPlacementFormFactor): string {
  return scopeLabelFor(scopeForPreview(host, viewport));
}

export function scopeModeOf(scope: UIPlacementScope): TargetScopeMode {
  if (scope === "global") return "global";
  if (scope === "regular") return "regular";
  if (scope === "compact") return "compact";
  return "client";
}

export function computeScopeMismatch(
  editingScope: UIPlacementScope,
  previewHost: PreviewHost,
  previewViewport: UIPlacementFormFactor,
  activeRegionId: string,
  focusedItemId: string | null,
): ScopeMismatchInfo | null {
  const raw = editingScope as string;
  const sep = raw.indexOf(":");
  const editingHost = sep >= 0 ? raw.slice(0, sep) : null;
  const editingViewport: UIPlacementFormFactor | null =
    raw === "compact" || raw.endsWith(":compact")
      ? "compact"
      : raw === "regular" || raw.endsWith(":regular")
        ? "regular"
        : null;

  if (activeRegionId === "core/navigation.mobile-tab-bar" && editingViewport === "regular") {
    return { reason: "region", suggestedScope: scopeForPreview(previewHost, "compact") };
  }
  if (
    (activeRegionId.startsWith("core/navigation.sidebar") || activeRegionId === "core/usage.popover") &&
    editingViewport === "compact"
  ) {
    return { reason: "region", suggestedScope: scopeForPreview(previewHost, "regular") };
  }
  if (focusedItemId) {
    const found = getWorkbenchItem(focusedItemId);
    const restricted = found?.item.formFactors;
    if (restricted?.length === 1 && editingViewport && restricted[0] !== editingViewport) {
      return { reason: "region", suggestedScope: scopeForPreview(previewHost, restricted[0]!) };
    }
  }
  if (editingViewport && editingViewport !== previewViewport) {
    return { reason: "viewport", suggestedScope: scopeForPreview(previewHost, previewViewport) };
  }
  if (editingHost && editingHost !== previewHost) {
    return { reason: "host", suggestedScope: scopeForPreview(previewHost, previewViewport) };
  }
  return null;
}

function initialViewport(): UIPlacementFormFactor {
  return typeof window !== "undefined" && window.innerWidth > 0 && window.innerWidth < 768 ? "compact" : "regular";
}

export function useWorkbenchNavigation({ onNavigate }: InterfaceLayoutPageProps) {
  const [menu, setMenu] = useState<ToolbarMenu | null>(null);
  // Explicit separation (#28869 Phase 12-4): previewViewport / previewHost never silently mutate editingScope.
  const [previewViewport, setPreviewViewport] = useState<UIPlacementFormFactor>(initialViewport);
  const [previewHost, setPreviewHost] = useState<PreviewHost>("web");
  const [editingScope, setEditingScope] = useState<UIPlacementScope>(() => webUIPlacementScope(initialViewport()));
  const [pendingCopyTarget, setPendingCopyTarget] = useState<UIPlacementScope | null>(null);
  const [scene, setScene] = useState<WorkbenchScene>("chat");
  const [fullscreen, setFullscreen] = useState(false);
  const [inspectorOpen, setInspectorOpen] = useState(true);
  const [deckTab, setDeckTab] = useState<"current" | "all">("current");
  const [deckFilter, setDeckFilter] = useState<"all" | "hidden">("all");
  const [feedFilter, setFeedFilter] = useState<FeedFilter>("all");
  const [showHidden, setShowHidden] = useState(false);
  const [historyAlignRight, setHistoryAlignRight] = useState(false);
  const [confirmClearHistory, setConfirmClearHistory] = useState(false);
  const [restoreAlignRight, setRestoreAlignRight] = useState(false);
  const [, setHistoryClockTick] = useState(0);
  const [openInfoRegionId, setOpenInfoRegionId] = useState<string | null>(null);
  // Single unified selection state (regionId + itemId + scope + surface) shared across canvas, Feed, Inspector & overlays (#28869 Phase 12-3).
  const [rawSelection, setRawSelection] = useState<WorkbenchSelection>(() =>
    createWorkbenchSelection("core/conversation.header", webUIPlacementScope(initialViewport())),
  );
  const [overlayAnchor, setOverlayAnchor] = useState<SelectionOverlayAnchor | null>(null);

  const workbenchRef = useRef<HTMLDivElement>(null);
  const locateRef = useRef<HTMLDivElement>(null);
  const previewHostRef = useRef<HTMLDivElement>(null);
  const scopeRef = useRef<HTMLDivElement>(null);
  const copyRef = useRef<HTMLDivElement>(null);
  const historyRef = useRef<HTMLDivElement>(null);
  const restoreRef = useRef<HTMLDivElement>(null);
  const floatBarRef = useRef<HTMLDivElement>(null);
  const regionPopoverRef = useRef<HTMLDivElement>(null);
  const feedCardRefs = useRef<Map<string, HTMLElement | null>>(new Map());
  const locateCancelRef = useRef<(() => void) | null>(null);
  const pulseTimerRef = useRef<number | null>(null);

  const formFactor = previewViewport;
  const setFormFactor = setPreviewViewport;
  const effectiveScope = editingScope;
  const selection = useMemo(
    () => withSelectionScope(rawSelection, editingScope),
    [editingScope, rawSelection],
  );
  const activeRegionId = selection.regionId;
  const focusedItemId = selection.itemId;
  const floatBar = useMemo(
    () => deriveFloatBarState(selection, overlayAnchor),
    [overlayAnchor, selection],
  );
  const regionPopover = useMemo(
    () => deriveRegionPopoverState(selection, overlayAnchor),
    [overlayAnchor, selection],
  );

  const setFloatBar = useCallback((next: FloatBarState | null) => {
    if (!next) {
      setOverlayAnchor((cur) => (cur?.kind === "item" ? null : cur));
      return;
    }
    setRawSelection((cur) => selectWorkbenchItem(cur, next.regionId, next.itemId, "canvas"));
    setOverlayAnchor({ kind: "item", anchor: next.anchor });
  }, []);

  const setRegionPopover = useCallback((next: RegionPopoverState | null) => {
    if (!next) {
      setOverlayAnchor((cur) => (cur?.kind === "region" ? null : cur));
      return;
    }
    setRawSelection((cur) => selectWorkbenchRegion(cur, next.regionId, "canvas"));
    setOverlayAnchor({ kind: "region", anchor: next.anchor });
  }, []);

  const scopeMode = useMemo(() => scopeModeOf(editingScope), [editingScope]);
  const scopeMismatch = useMemo(
    () => computeScopeMismatch(editingScope, previewHost, previewViewport, activeRegionId, focusedItemId),
    [activeRegionId, editingScope, focusedItemId, previewHost, previewViewport],
  );

  const closeMenu = useCallback((name: ToolbarMenu) => {
    setMenu((current) => (current === name ? null : current));
    if (name === "history") setConfirmClearHistory(false);
  }, []);

  const toggleMenu = useCallback((name: ToolbarMenu) => {
    setConfirmClearHistory(false);
    if (name === "history" || name === "restore") {
      setFloatBar(null);
      setRegionPopover(null);
      const viewportWidth = typeof window !== "undefined" ? window.innerWidth : 1280;
      if (name === "history") {
        const rect = historyRef.current?.getBoundingClientRect();
        setHistoryAlignRight(Boolean(rect && rect.left + 372 > viewportWidth - 12));
      } else {
        const rect = restoreRef.current?.getBoundingClientRect();
        setRestoreAlignRight(Boolean(rect && rect.left + 360 > viewportWidth - 12));
      }
    }
    setMenu((current) => (current === name ? null : name));
  }, []);

  const selectEditingScope = useCallback(
    (scope: UIPlacementScope) => {
      setEditingScope(scope);
      closeMenu("scope");
    },
    [closeMenu],
  );

  const selectScope = useCallback(
    (mode: TargetScopeMode) => {
      const nextScope = mode === "client" ? webUIPlacementScope(previewViewport) : uIPlacementScope(mode);
      setEditingScope(nextScope);
      closeMenu("scope");
    },
    [closeMenu, previewViewport],
  );

  const selectPreviewHost = useCallback(
    (host: PreviewHost) => {
      setPreviewHost(host);
      closeMenu("previewHost");
    },
    [closeMenu],
  );

  const switchEditingToScope = useCallback((scope: UIPlacementScope) => {
    setEditingScope(scope);
  }, []);

  useEffect(() => {
    closeMenu("restore");
    setConfirmClearHistory(false);
    setPendingCopyTarget(null);
  }, [closeMenu, effectiveScope]);

  const historyOpen = menu === "history";
  useEffect(() => {
    if (!historyOpen) return;
    const timer = window.setInterval(() => setHistoryClockTick((v) => v + 1), 60_000);
    return () => window.clearInterval(timer);
  }, [historyOpen]);

  useEffect(() => {
    if (fullscreen && inspectorOpen) {
      setRegionPopover(null);
    }
  }, [fullscreen, inspectorOpen]);

  useEffect(() => {
    setRegionPopover(null);
    setFloatBar(null);
  }, [scene, previewViewport]);

  useEffect(() => {
    return () => {
      locateCancelRef.current?.();
      if (pulseTimerRef.current !== null) window.clearTimeout(pulseTimerRef.current);
    };
  }, []);

  // Close dialogs / menus / float bar / region popover on outside click or Escape; Esc also exits fullscreen workbench.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (pendingCopyTarget) {
        e.preventDefault();
        setPendingCopyTarget(null);
        return;
      }
      if (floatBar) {
        e.preventDefault();
        setFloatBar(null);
        return;
      }
      if (regionPopover) {
        e.preventDefault();
        setRegionPopover(null);
        return;
      }
      if (menu) {
        e.preventDefault();
        closeMenu(menu);
        return;
      }
      if (openInfoRegionId) {
        e.preventDefault();
        setOpenInfoRegionId(null);
        return;
      }
      if (fullscreen) {
        e.preventDefault();
        setFullscreen(false);
      }
    };
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as Node | null;
      const menuRefs = {
        locate: locateRef,
        previewHost: previewHostRef,
        scope: scopeRef,
        copy: copyRef,
        history: historyRef,
        restore: restoreRef,
      };
      const menuRef = menu && menuRefs[menu];
      if (menu && menuRef?.current && target && !menuRef.current.contains(target)) closeMenu(menu);
      if (openInfoRegionId && target instanceof Element && !target.closest(".uil-info-wrap")) {
        setOpenInfoRegionId(null);
      }
      if (floatBar && floatBarRef.current && target && !floatBarRef.current.contains(target)) {
        const el = target instanceof Element ? target : null;
        if (!el?.closest("[data-uil-slot]")) {
          setFloatBar(null);
        }
      }
      if (regionPopover && regionPopoverRef.current && target && !regionPopoverRef.current.contains(target)) {
        const el = target instanceof Element ? target : null;
        if (
          !el?.closest("[data-uil-slot]") &&
          !el?.closest('[data-testid="uil-preview-saved-prompts"]') &&
          !el?.closest('[data-testid="uil-preview-conv-menu-trigger"]') &&
          !el?.closest('[data-testid="uil-preview-hover-card-trigger"]') &&
          !el?.closest('[data-testid="uil-preview-usage-popover-trigger"]')
        ) {
          setRegionPopover(null);
        }
      }
    };
    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("pointerdown", onPointerDown);
    return () => {
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("pointerdown", onPointerDown);
    };
  }, [closeMenu, floatBar, fullscreen, menu, openInfoRegionId, pendingCopyTarget, regionPopover]);

  // Lock body scroll while fullscreen workbench is open.
  useEffect(() => {
    if (!fullscreen) return;
    const prev = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      document.body.style.overflow = prev;
    };
  }, [fullscreen]);

  const syncCanvasToRegion = useCallback(
    (regionId: string, opts?: { preserveItem?: boolean; surface?: WorkbenchSelectionSurface }) => {
      const updateSelection = (targetRegionId: string) => {
        setRawSelection((cur) =>
          opts?.preserveItem && cur.regionId === targetRegionId
            ? cur
            : selectWorkbenchRegion(cur, targetRegionId, opts?.surface ?? cur.surface),
        );
      };
      if (regionId === COMPOSER_SAVED_PROMPTS_REGION) {
        updateSelection(regionId);
        setDeckTab("current");
        closeMenu("locate");
        setOpenInfoRegionId(null);
        setScene("chat");
        return;
      }
      const region = getWorkbenchRegion(regionId);
      if (!region) return;
      updateSelection(region.id);
      setDeckTab("current");
      closeMenu("locate");
      setOpenInfoRegionId(null);
      // Only adjust previewViewport so the user can see the target area; NEVER mutate editingScope.
      if (region.id === "core/navigation.mobile-tab-bar") {
        setPreviewViewport("compact");
        setScene("chat");
      } else if (region.id === "core/navigation.sidebar-conversation-menu") {
        setScene("chat");
      } else if (region.id.startsWith("core/navigation.sidebar") || region.id === "core/usage.popover") {
        setPreviewViewport("regular");
        setScene("chat");
      } else {
        setScene(region.scene);
      }
    },
    [closeMenu],
  );

  const selectControl = useCallback(
    (
      regionId: string,
      itemId: string | null,
      opts?: { anchor?: HTMLElement | null; surface?: WorkbenchSelectionSurface; syncCanvas?: boolean },
    ) => {
      const surface = opts?.surface ?? "canvas";
      if (opts?.syncCanvas) {
        syncCanvasToRegion(regionId, { preserveItem: true, surface });
      }
      setRawSelection((cur) =>
        itemId ? selectWorkbenchItem(cur, regionId, itemId, surface) : selectWorkbenchRegion(cur, regionId, surface),
      );
      setDeckTab("current");
      setOpenInfoRegionId(null);
      if (opts?.anchor) {
        setOverlayAnchor({ kind: itemId ? "item" : "region", anchor: opts.anchor });
      } else {
        setOverlayAnchor(null);
      }
    },
    [syncCanvasToRegion],
  );

  const focusRegion = useCallback(
    (regionId: string, opts?: { scrollFeed?: boolean; scrollCanvas?: boolean }) => {
      syncCanvasToRegion(regionId, { surface: opts?.scrollCanvas ? "feed" : "inspector" });
      setOverlayAnchor(null);
      if (!fullscreen && opts?.scrollCanvas) {
        requestAnimationFrame(() => {
          workbenchRef.current?.scrollIntoView?.({ block: "start", behavior: scrollBehavior() });
        });
      } else if (!fullscreen && opts?.scrollFeed) {
        const scrollToCard = () => {
          feedCardRefs.current.get(regionId)?.scrollIntoView?.({ block: "nearest", behavior: scrollBehavior() });
        };
        if (feedCardRefs.current.get(regionId)) {
          requestAnimationFrame(scrollToCard);
        } else {
          setFeedFilter("all");
          requestAnimationFrame(() => requestAnimationFrame(scrollToCard));
        }
      }
    },
    [fullscreen, syncCanvasToRegion],
  );

  const handleSelectZone = useCallback(
    (regionId: string, anchor: HTMLElement | null) => {
      setRawSelection((cur) => selectWorkbenchRegion(cur, regionId, "canvas"));
      setDeckTab("current");
      setOpenInfoRegionId(null);
      if (anchor && (!fullscreen || !inspectorOpen)) {
        setOverlayAnchor({ kind: "region", anchor });
      } else {
        setOverlayAnchor(null);
      }
    },
    [fullscreen, inspectorOpen],
  );

  const handleSelectItem = useCallback(
    (regionId: string, itemId: string, anchor: HTMLElement | null) => {
      setRawSelection((cur) => selectWorkbenchItem(cur, regionId, itemId, "canvas"));
      setDeckTab("current");
      setOpenInfoRegionId(null);
      if (anchor) {
        setOverlayAnchor({ kind: "item", anchor });
      } else {
        setOverlayAnchor(null);
      }
      if (fullscreen || !anchor) {
        requestAnimationFrame(() => {
          const rows = workbenchRef.current?.querySelectorAll<HTMLElement>("[data-deck-row]");
          if (!rows) return;
          for (const row of rows) {
            if (row.getAttribute("data-deck-row") === itemId) {
              row.scrollIntoView?.({ block: "nearest", behavior: scrollBehavior() });
              break;
            }
          }
        });
      }
    },
    [fullscreen],
  );

  const flashLocatePulse = useCallback((elements: readonly (HTMLElement | null | undefined)[]) => {
    const valid = elements.filter((el): el is HTMLElement => Boolean(el && el.isConnected));
    if (!valid.length) return;
    if (pulseTimerRef.current !== null) {
      window.clearTimeout(pulseTimerRef.current);
    }
    const existing = workbenchRef.current?.querySelectorAll<HTMLElement>("[data-locate-pulse]");
    existing?.forEach((node) => node.removeAttribute("data-locate-pulse"));
    for (const el of valid) el.setAttribute("data-locate-pulse", "true");
    pulseTimerRef.current = window.setTimeout(() => {
      for (const el of valid) el.removeAttribute("data-locate-pulse");
      pulseTimerRef.current = null;
    }, 1800);
  }, []);

  /**
   * Locate a searched control, sidebar page, extension page, or region on the live canvas and editor.
   * Switches scene / previewViewport as needed, reveals hidden placeholders in X-Ray when locating a hidden item,
   * briefly highlights the target, and opens the quick float bar or inspector — NEVER mutating editingScope.
   */
  const locateTarget = useCallback(
    ({ regionId, itemId, isHidden }: LocateTargetOptions) => {
      locateCancelRef.current?.();
      syncCanvasToRegion(regionId);
      if (isHidden) setShowHidden(true);
      if (itemId) {
        const catalogHit = getWorkbenchItem(itemId);
        if (catalogHit?.item.formFactors?.length === 1) {
          setPreviewViewport(catalogHit.item.formFactors[0]!);
        }
      }
      setRawSelection((cur) =>
        itemId ? selectWorkbenchItem(cur, regionId, itemId, "search") : selectWorkbenchRegion(cur, regionId, "search"),
      );
      setDeckTab("current");
      setDeckFilter("all");
      if (fullscreen) setInspectorOpen(true);
      else setFeedFilter("all");
      setOverlayAnchor(null);

      let cancelled = false;
      let rafId = 0;
      let attempts = 0;
      const maxAttempts = 10;

      const tryFocus = () => {
        if (cancelled) return;
        const root = workbenchRef.current;
        const escapedItem = itemId ? escapeAttrValue(itemId) : null;
        const escapedRegion = escapeAttrValue(regionId);
        const canvasItem = escapedItem
          ? root?.querySelector<HTMLElement>(`[data-ui-placement="${escapedItem}"]`) ?? null
          : null;
        const deckRow = escapedItem
          ? root?.querySelector<HTMLElement>(`[data-deck-row="${escapedItem}"]`) ?? null
          : null;
        const canvasZone = root?.querySelector<HTMLElement>(`[data-uil-slot="${escapedRegion}"]`) ?? null;
        const feedCard = feedCardRefs.current.get(regionId) ?? null;

        if (itemId && !canvasItem && attempts < maxAttempts) {
          attempts += 1;
          rafId = window.requestAnimationFrame(tryFocus);
          return;
        }

        if (itemId && canvasItem) {
          setFloatBar({ regionId, itemId, anchor: canvasItem });
          flashLocatePulse([canvasItem, deckRow]);
          if (fullscreen) {
            deckRow?.scrollIntoView?.({ block: "nearest", behavior: scrollBehavior() });
          } else {
            workbenchRef.current?.scrollIntoView?.({ block: "start", behavior: scrollBehavior() });
          }
          return;
        }

        if (!itemId && canvasZone && (!fullscreen || !inspectorOpen)) {
          setRegionPopover({ regionId, anchor: canvasZone });
          flashLocatePulse([canvasZone, feedCard]);
          if (!fullscreen) {
            workbenchRef.current?.scrollIntoView?.({ block: "start", behavior: scrollBehavior() });
          }
          return;
        }

        const fallbackEl = deckRow ?? feedCard ?? canvasZone;
        if (fallbackEl) {
          fallbackEl.scrollIntoView?.({ block: "nearest", behavior: scrollBehavior() });
          flashLocatePulse([fallbackEl, canvasZone]);
        }
        if (canvasZone && (!fullscreen || !inspectorOpen)) {
          setRegionPopover({ regionId, anchor: canvasZone });
        }
      };

      rafId = window.requestAnimationFrame(tryFocus);
      locateCancelRef.current = () => {
        cancelled = true;
        window.cancelAnimationFrame(rafId);
      };
    },
    [flashLocatePulse, fullscreen, inspectorOpen, syncCanvasToRegion],
  );

  const jumpToManagement = useCallback(
    (link: WorkbenchManagementLink, sourceLabel: string) => {
      setFloatBar(null);
      setRegionPopover(null);
      setPendingCopyTarget(null);
      setFullscreen(false);
      onNavigate?.(link.route, { returnToLayout: { sourceLabel } });
    },
    [onNavigate],
  );

  return {
    formFactor,
    setFormFactor,
    previewViewport,
    setPreviewViewport,
    previewHost,
    setPreviewHost,
    selectPreviewHost,
    editingScope,
    setEditingScope,
    selectEditingScope,
    switchEditingToScope,
    scopeMismatch,
    scopeMode,
    selectScope,
    effectiveScope,
    pendingCopyTarget,
    setPendingCopyTarget,
    scene,
    setScene,
    fullscreen,
    setFullscreen,
    inspectorOpen,
    setInspectorOpen,
    deckTab,
    setDeckTab,
    deckFilter,
    setDeckFilter,
    feedFilter,
    setFeedFilter,
    showHidden,
    setShowHidden,
    openInfoRegionId,
    setOpenInfoRegionId,
    selection,
    activeRegionId,
    focusedItemId,
    floatBar,
    setFloatBar,
    regionPopover,
    setRegionPopover,
    workbenchRef,
    feedCardRefs,
    floatBarRef,
    regionPopoverRef,
    syncCanvasToRegion,
    selectControl,
    focusRegion,
    locateTarget,
    handleSelectZone,
    handleSelectItem,
    jumpToManagement,
    toolbar: {
      toggleMenu,
      closeMenu,
      locateRef,
      previewHostRef,
      scopeRef,
      copyRef,
      historyRef,
      restoreRef,
      locateOpen: menu === "locate",
      previewHostOpen: menu === "previewHost",
      scopeMenuOpen: menu === "scope",
      copyMenuOpen: menu === "copy",
      historyOpen,
      historyAlignRight,
      confirmClearHistory,
      setConfirmClearHistory,
      restoreOpen: menu === "restore",
      restoreAlignRight,
    },
  };
}

export type WorkbenchNavigation = ReturnType<typeof useWorkbenchNavigation>;
