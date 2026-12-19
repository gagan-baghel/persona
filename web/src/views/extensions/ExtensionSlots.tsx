// The extensions' places among the web's own pages (docs/extensions/extensions.md "UI slots"): a nav_page's full page (/extension/<id>/<ui>,
// its entry is on the sidebar), rendered by ExtensionUI; the list comes from
// lib/extension-slots.ts. The cards on "Overview" and the sections on a machine's page are ExtensionPlaces.tsx, which
// loads with those pages.
import { Suspense, useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { PAGES_INDEX, PAGES_UI, uiIcon, type UIIcon, type UITone } from "../../lib/extension-ui-slots";
import type { UIPush } from "../../lib/extension-ui";
import { useExtensionPlaceLookup, useExtensionSlot } from "../../lib/extension-slots";
import { credentialOwner, subscribeCredentialOwner } from "../../lib/api";
import { navigate, routeAt, stripExtensionState, type Route } from "../../lib/router";
import { isExtensionPanel, toggleExtensionPanel, usePanel } from "../../lib/panel";
import { useChosenManager, useKnownDefault } from "../../lib/manager-choice";
import { t } from "../../i18n";
import { Button, cx, IconButton, Loading } from "../../ui/atoms";
import type { IconName } from "../../ui/icons";
import { Empty } from "../../ui/Empty";
import { lazyPage } from "../../lib/lazy-page";
import { ROW_ICON } from "./icon-map";
import { NavPageIcon } from "./NavPageIcon";

export { NavPageIcon, type NavPageIconProps } from "./NavPageIcon";

// The extension page is its own chunk (#1794): App.tsx reaches this file for the sidebar's and the nav page's icons and
// titles, and the first screen draws no extension UI. A page, a card and a section (ExtensionPlaces.tsx) each wait under
// their own Suspense (the page keeps its top bar) with the Loading that ExtensionUI shows while it asks for its view.
export const ExtensionUI = lazyPage(() => import("../settings/ExtensionView").then((m) => m.ExtensionUI), { routes: ["extension"] });

/** A nav_page's icon from the fixed vocabulary, as one of the web's icons: the glyph a row draws for the name (#16281),
 *  and `map`; unknown: the extension's. */
const NAV_ICON: Record<UIIcon, IconName> = { ...ROW_ICON, map: "map" };
export const navIcon = (icon?: string): IconName => NAV_ICON[uiIcon(icon)];

/** A badge's tone as the sidebar's badge colors. */
export const BADGE_TONE: Record<UITone, "red" | "orange" | "green" | "neutral"> = { danger: "red", caution: "orange", positive: "green", neutral: "neutral" };

/** Where an extension's full page opens. */
export const pageRoute = (extension: string, ui: string, state?: string): Route => ({ name: "extension", extension, ui, ...(state ? { state } : {}) });

/** The extension's name where it is written beside a place's title (a page's top bar, an Overview card's and a
 *  machine section's heading): nothing when it only says the title again ("Example Example", #3115, #10940), compared
 *  without case and the spaces around it. */
export function nameBesideTitle(name: string | undefined, title: string): string | undefined {
  return name && name.trim().toLowerCase() !== title.trim().toLowerCase() ? name : undefined;
}

/** An extension's page, full size (a nav_page opened from the sidebar, or what a card opens). */
export function ExtensionNavPage({ extension, ui, state: routeState, onToggleSidebar }: { extension: string; ui: string; state?: string; onToggleSidebar: () => void }) {
  const picked = useChosenManager();
  const knownDefault = useKnownDefault();
  const slotManager = picked ?? undefined;
  const findPlace = useExtensionPlaceLookup(slotManager);
  const navPages = useExtensionSlot("nav_page", slotManager);
  // the extension's side panel page (side_panel): this page offers to open it beside whatever page comes next
  const sidePanel = useExtensionSlot("side_panel", slotManager).find((p) => p.extension === extension && p.id !== ui);
  const panel = usePanel();
  const panelOpen = !!sidePanel && isExtensionPanel(panel, extension, sidePanel.id);
  const place = findPlace(extension, ui);
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, () => "offline");
  const [n, setN] = useState(0);
  const active = picked ?? knownDefault;
  // Discovering the initial default on load keeps the mounted page (preserving typed input);
  // switching assistants or moving to a different default unmounts the prior installation cleanly.
  const settled = useRef(active);
  if (!settled.current && active) settled.current = active;
  const switchKey = active === settled.current ? "" : active;
  // a page a card or a section pushed opens here with the state it was pushed with (?state=);
  // switching assistants drops stale state from the previous installation immediately.
  const routeKey = `${extension}\0${ui}`;
  const rawState = routeState !== undefined ? (routeState || undefined) : (new URLSearchParams(location.search).get("state") ?? undefined);
  const stateOwner = useRef({ routeKey, switchKey, dropped: false });
  if (stateOwner.current.routeKey !== routeKey) stateOwner.current = { routeKey, switchKey, dropped: false };
  else if (stateOwner.current.switchKey !== switchKey) stateOwner.current = { routeKey, switchKey, dropped: Boolean(rawState) };
  else if (!rawState && stateOwner.current.dropped) stateOwner.current.dropped = false;
  const dropped = stateOwner.current.dropped;
  const state = dropped ? undefined : rawState;
  useEffect(() => {
    if (!dropped) return;
    const next = stripExtensionState();
    if (next !== null) navigate(next, true);
  }, [dropped, switchKey]);
  // Dashboards (#15017): a page is titled by its own view (the hub writes the page's title there), since only a pinned
  // page is listed; then its place's, then the product's name, never its id. Every page but the index says under its
  // title that Persona keeps it, in the app's words at every width: the page's own words cannot pass for the app's.
  const pages = extension === PAGES_UI;
  const owned = pages && ui !== PAGES_INDEX;
  const isNavPage = place?.placement === "nav_page" || (pages && ui === PAGES_INDEX) || navPages.some((p) => p.extension === extension && p.id === ui);
  const fallbackUi = place?.fallback_ui && place.fallback_ui !== ui ? place.fallback_ui : undefined;
  const parentUi = fallbackUi ?? navPages.find((p) => p.extension === extension && p.id !== ui)?.id;
  const isSubpage = !isNavPage && (place?.placement === "extension_page" || place?.placement === "plugin_page" || Boolean(parentUi));
  const goBack = useCallback(() => {
    const previous = (history.state as { extensionBack?: unknown } | null)?.extensionBack;
    if (typeof previous === "string" && previous.startsWith("/") && !previous.startsWith("//") && routeAt(previous) && history.length > 1) {
      history.back();
      return;
    }
    navigate(parentUi ? pageRoute(extension, parentUi) : { name: "persona" });
  }, [extension, parentUi]);
  // the title its view gave, for the page and assistant it was given for (this page stays mounted from one page to the next)
  const at = `${switchKey}\0${extension}/${ui}`;
  const [drawn, setDrawn] = useState<{ at: string; title?: string }>();
  const onTitle = useCallback((title?: string) => setDrawn({ at, title }), [at]);
  const viewTitle = pages && drawn?.at === at ? drawn.title : undefined;
  const title = viewTitle || place?.title || (pages ? t("extensions-extensionslots.dashboards") : ui);
  // the extension's name after the title, unless it only says the title again (a Dashboards page says who keeps it instead)
  const name = owned ? undefined : nameBesideTitle(place?.extension_name, title);
  // one heading, under which a Dashboards page adds its ownership line
  const heading = <h1 className="min-w-0 truncate text-[14px] font-semibold text-ink">{title}</h1>;
  // Custom bundles and full-page links to a Dashboards page use the full page route; sheets stay in-place overlays.
  const openPage = useCallback(
    (p: UIPush) => {
      if (!p.ui || p.ui === ui) return false;
      const isBundle = Boolean(findPlace(extension, p.ui)?.web_bundle);
      if (p.presentation === "sheet" && !isBundle) return false;
      if (pages ? p.state : !isBundle) return false;
      navigate(pageRoute(extension, p.ui, p.state));
      return true;
    },
    [extension, ui, pages, findPlace],
  );
  // a code review or a file browser (UI version 4), a dashboard of columns (8), and interactive canvases (10–12: graph,
  // scene, map) take the page's whole width; everything else stays a column
  const [wideAt, setWideAt] = useState<{ at: string; wide: boolean }>();
  const onWide = useCallback((next: boolean) => setWideAt({ at, wide: next }), [at]);
  const wide = wideAt?.at === at && wideAt.wide;
  // an authorized custom Web bundle host fills the available workspace below the header; its risk card, loading, and
  // error states stay in the centered reading column
  const [fullViewportAt, setFullViewportAt] = useState<{ at: string; active: boolean }>();
  const onFullViewport = useCallback((active: boolean) => {
    setFullViewportAt((prev) => {
      if (!active && prev && prev.at !== at) return prev;
      return prev?.at === at && prev.active === active ? prev : { at, active };
    });
  }, [at]);
  const fullViewport = fullViewportAt?.at === at && fullViewportAt.active;
  const missingView = (
    <div role="status">
      <Empty
        icon="extension"
        title={t("extensions-extensionslots.page_unavailable")}
        action={<Button tone="secondary" icon="home" onClick={() => navigate({ name: "persona" })}>{t("extensions-extensionslots.back_to_main")}</Button>}
      />
    </div>
  );
  return (
    <div className="flex h-full flex-col">
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line px-3 sm:px-4">
        <IconButton icon="sidebar" label={t("extensions-extensionslots.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />
        {isSubpage && <IconButton icon="arrowLeft" label={t("extensions-extensionslots.back")} onClick={goBack} />}
        <span className="flex size-7 shrink-0 items-center justify-center rounded-[8px] bg-field text-ink-2">
          <NavPageIcon
            icon={navIcon(place?.icon ?? (pages ? "chart" : undefined))}
            navIconUrl={place?.nav_icon_url}
            manager={active || undefined}
            size={14}
            templateSize={15}
          />
        </span>
        {owned ? (
          <div className="min-w-0">
            {heading}
            <p className="truncate text-label text-ink-3" data-ownership-line>{t("extensions-extensionslots.kept_by_persona")}</p>
          </div>
        ) : (
          heading
        )}
        {name && <span className="hidden min-w-0 truncate text-label text-ink-3 sm:inline">{name}</span>}
        <span className="flex-1" />
        {sidePanel && (
          <IconButton
            icon="sidebar"
            label={t(panelOpen ? "extensions-extensionslots.side_panel_close" : "extensions-extensionslots.side_panel_open")}
            pressed={panelOpen}
            onClick={() => toggleExtensionPanel(extension, sidePanel.id, slotManager)}
          />
        )}
        <IconButton icon="retry" label={t("extensions-extensionslots.redraw")} onClick={() => setN((x) => x + 1)} />
      </header>
      <div
        data-extension-page-viewport={fullViewport ? "full" : undefined}
        className={cx("min-h-0 flex-1", fullViewport ? "flex flex-col overflow-hidden" : "overflow-y-auto")}
      >
        <div
          data-extension-page-container
          data-extension-page-layout={fullViewport ? "full-viewport" : wide ? "wide" : "reading"}
          className={cx(
            "flex flex-col",
            fullViewport
              ? "min-h-0 w-full flex-1"
              : cx("mx-auto px-4 py-6 sm:px-8", wide ? "max-w-[1680px]" : "max-w-[880px]"),
          )}
        >
          <Suspense fallback={<Loading />}>
            <ExtensionUI
              key={JSON.stringify([extension, ui, owner, switchKey, n])}
              manager={slotManager}
              setupOwner={active}
              extension={extension}
              ui={ui}
              title={title}
              bare
              state={state}
              webBundlePlace={place}
              missingView={missingView}
              onWide={onWide}
              onFullViewport={onFullViewport}
              remember
              openPage={openPage}
              onTitle={pages ? onTitle : undefined}
            />
          </Suspense>
        </div>
      </div>
    </div>
  );
}
