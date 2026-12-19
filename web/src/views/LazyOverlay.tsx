// Overlays a first screen does not draw (the command palette, New agent, dialogs and popovers opened by a click): their chunks load in
// the idle preload (lib/lazy-page.ts) or on the first open, and each mounts then and stays mounted for its exit.
import { Component, Suspense, type ComponentType, type ErrorInfo, type ReactNode, useState } from "react";
import { reportBoundary } from "../lib/error-hook";
import { lazyPage } from "../lib/lazy-page";
import { t } from "../i18n";
import { toast } from "../ui/atoms";
import { isChunkError, reloadPage } from "./PageBoundary";

/** True from the first render where `open` is, and kept so afterwards: a closed overlay stays mounted for its exit. */
export function useOpened(open: boolean): boolean {
  const [opened, setOpened] = useState(open);
  if (open && !opened) setOpened(true);
  return opened || open;
}

/**
 * Keeps a lazy overlay's failure (its chunk would not load: offline, or the hub was redeployed) from taking the shell
 * down, since it sits outside PageBoundary: with a `fallback`, that local UI stays available; otherwise the overlay
 * shows nothing and is closed, so the next open from any entry (shortcut, sidebar button) is a fresh open that tries
 * again (lazyPage does not keep a failed load). A stale chunk also says so, offering the reload (a toast), unless the
 * caller says why it failed itself (`ownNotice`: its onClose posts its own notice, through a channel it may inject).
 */
export class OverlayBoundary extends Component<{ open: boolean; onClose: () => void; children: ReactNode; fallback?: ReactNode; ownNotice?: boolean; resetKey?: unknown }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidCatch(error: unknown, info: ErrorInfo) {
    // a chunk that would not load is a warning (a redeploy), anything else a render crash (docs/web/web.md "Error reports")
    const stale = isChunkError(error);
    reportBoundary(error, "overlay_boundary", stale, info.componentStack);
    // its chunk is from before an update (the page stayed open across a deploy): saying so, with the reload, beats a
    // click that opens nothing (a "Close…" that did nothing, 2026-12-02); no reload unasked, the page may hold a draft
    if (stale && !this.props.ownNotice) toast(t("app.stale_overlay"), "info", { label: t("app.new_version_reload"), run: reloadPage, sticky: true });
    // left open, an open request would not change the state, and the entry points would do nothing until a reload
    if (!this.props.fallback) this.props.onClose();
  }

  componentDidUpdate(prev: { open: boolean; resetKey?: unknown }) {
    if (this.state.failed && ((this.props.open && !prev.open) || this.props.resetKey !== prev.resetKey)) {
      this.setState({ failed: false });
    }
  }

  render() {
    return this.state.failed ? (this.props.fallback ?? null) : this.props.children;
  }
}

/** A lazy overlay, with its chunk's load on hand for a caller that knows before the click that it may be next (a menu
 *  offering it opened): loaded by then, the click draws it at once. */
export type LazyOverlayComponent<P> = ComponentType<P> & { preload: () => Promise<unknown>; ready: () => boolean };

/** An overlay from its own chunk, mounted while it is shown (a popover): behind OverlayBoundary and an empty Suspense. */
export function lazyOverlay<P extends { onClose: () => void }>(load: () => Promise<ComponentType<P>>): LazyOverlayComponent<P & { open?: boolean }> {
  const Overlay = lazyPage(load);
  function LazyOverlay(props: P & { open?: boolean }) {
    return (
      <OverlayBoundary open={props.open ?? true} onClose={props.onClose}>
        <Suspense fallback={null}>
          <Overlay {...props} />
        </Suspense>
      </OverlayBoundary>
    );
  }
  return Object.assign(LazyOverlay, { preload: Overlay.preload, ready: Overlay.ready });
}

/**
 * A dialog from its own chunk: nothing until its first open, then the dialog itself (as lazyOverlay), kept mounted so it
 * closes with its exit as before. The chunk loads on the first open, or ahead of it through `preload`.
 */
export function lazyDialog<P extends { open: boolean; onClose: () => void }>(load: () => Promise<ComponentType<P>>): LazyOverlayComponent<P> {
  const Overlay = lazyOverlay(load);
  function LazyDialog(props: P) {
    return useOpened(props.open) ? <Overlay {...props} /> : null;
  }
  return Object.assign(LazyDialog, { preload: Overlay.preload, ready: Overlay.ready });
}
