// Companion `side_panel` / `fullscreen` presentation shell for HtmlCard & UI v14 cards (RFC 3.5),
// plus Electron Desktop Tier 1 detached WebContentsView host (`DesktopBridge.htmlSandbox`, ADR-2).
import { useEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n";
import {
  buildNativeSandboxDocument,
  type DesktopHtmlSandbox,
  type DesktopHtmlSandboxEvent,
} from "../lib/html-runtime/native-frame";
import type { ThemeSnapshot } from "../lib/html-runtime/theme-tokens";
import type { HtmlDisplayMode } from "../lib/html-runtime/tier-router";
import { cx } from "./atoms";
import { Icon } from "./icons";
import { useEscapeClose, useModalFocus } from "./overlay";
import { useModalBackground } from "./modal-background";
import "./intelligent-card.css";

export interface DetachedDesktopFrameProps {
  desktopBridge: DesktopHtmlSandbox;
  id: string;
  nonce: string;
  displayMode: "side_panel" | "fullscreen";
  html: string;
  theme: ThemeSnapshot;
  onBridge: (kind: "reply" | "open", value: string) => Promise<boolean>;
  onCrash: (reason: string) => void;
  onClose: () => void;
}

/**
 * Mounts and tracks a detached Electron Desktop Tier 1 `WebContentsView` inside the
 * non-persistent `"persona-assistant-html"` memory partition, keeping its CSS pixel bounds
 * synced to the placeholder container and forwarding `reply`/`open` through Persona's native confirm dialog.
 */
export function DetachedDesktopFrame({
  desktopBridge: sandbox,
  id,
  nonce,
  displayMode,
  html,
  theme,
  onBridge,
  onCrash,
  onClose,
}: DetachedDesktopFrameProps) {
  const hostRef = useRef<HTMLDivElement>(null);
  const openedRef = useRef(false);
  const onBridgeRef = useRef(onBridge);
  onBridgeRef.current = onBridge;
  const onCrashRef = useRef(onCrash);
  onCrashRef.current = onCrash;
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const measure = () => {
    const rect = hostRef.current?.getBoundingClientRect();
    return {
      x: Math.max(0, Math.round(rect?.left ?? 0)),
      y: Math.max(0, Math.round(rect?.top ?? 0)),
      width: Math.max(200, Math.round(rect?.width ?? 480)),
      height: Math.max(200, Math.round(rect?.height ?? 480)),
    };
  };

  useEffect(() => {
    let active = true;
    const doc = buildNativeSandboxDocument({
      html,
      nonce,
      tier: "tier1",
      dark: theme.dark,
      themeVars: theme.vars,
      detachedDesktop: true,
    });
    const unsubscribe = sandbox.onEvent((ev: DesktopHtmlSandboxEvent) => {
      if (!active || ev.id !== id || ev.nonce !== nonce) return;
      if (ev.kind === "reply") {
        void onBridgeRef.current("reply", ev.text);
      } else if (ev.kind === "open") {
        void onBridgeRef.current("open", ev.url);
      } else if (ev.kind === "crashed") {
        onCrashRef.current(ev.reason);
      } else if (ev.kind === "closed") {
        onCloseRef.current();
      }
    });

    void sandbox
      .openDetached({
        id,
        displayMode,
        html: doc,
        nonce,
        bounds: measure(),
        dark: theme.dark,
      })
      .then((res) => {
        if (!active) return;
        if (!res.ok) {
          onCrashRef.current(res.error ?? "open_detached_failed");
          return;
        }
        openedRef.current = true;
      })
      .catch(() => {
        if (active) onCrashRef.current("open_detached_rejected");
      });

    const syncBounds = () => {
      if (!active || !openedRef.current) return;
      void sandbox.updateDetached({ id, displayMode, bounds: measure(), dark: theme.dark });
    };
    const ro = typeof ResizeObserver === "function" ? new ResizeObserver(syncBounds) : null;
    if (ro && hostRef.current) ro.observe(hostRef.current);
    window.addEventListener("resize", syncBounds);

    return () => {
      active = false;
      openedRef.current = false;
      unsubscribe();
      ro?.disconnect();
      window.removeEventListener("resize", syncBounds);
      void sandbox.closeDetached(id);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- html/nonce/displayMode re-mount intentionally
  }, [sandbox, id, nonce, displayMode, html]);

  // Hot-update dark mode & theme vars when theme changes while detached view is open.
  useEffect(() => {
    if (!openedRef.current) return;
    const doc = buildNativeSandboxDocument({
      html,
      nonce,
      tier: "tier1",
      dark: theme.dark,
      themeVars: theme.vars,
      detachedDesktop: true,
    });
    void sandbox.updateDetached({ id, html: doc, dark: theme.dark });
  }, [sandbox, id, html, nonce, theme.dark, theme.vars]);

  return (
    <div
      ref={hostRef}
      data-desktop-detached-sandbox={displayMode}
      style={{ minHeight: 360 }}
      className="h-full w-full flex-1 bg-transparent"
    />
  );
}

export interface CardDisplayPortalProps {
  mode: Exclude<HtmlDisplayMode, "inline">;
  title: string;
  badge?: string;
  onModeChange: (next: HtmlDisplayMode) => void;
  actions?: ReactNode;
  children: ReactNode;
}

/**
 * Portal host for `side_panel` (right-hand companion drawer on wide viewports) and
 * `fullscreen` (centered full-viewport sheet, also used as narrow-screen fallback for `side_panel`).
 */
export function CardDisplayPortal({ mode, title, badge, onModeChange, actions, children }: CardDisplayPortalProps) {
  const dialog = useRef<HTMLDivElement>(null);
  const layer = useRef<HTMLDivElement>(null);
  const modal = mode === "fullscreen";
  useEscapeClose(true, () => onModeChange("inline"));
  useModalFocus(dialog, modal);
  useModalBackground(layer, dialog, modal);

  const content = (
    <div
      ref={dialog}
      role="dialog"
      aria-modal={modal ? "true" : undefined}
      aria-label={title}
      tabIndex={-1}
      data-card-display-portal={mode}
      style={mode === "side_panel" ? { width: "min(540px, 46vw)" } : undefined}
      className={cx(
        "p-frosted-panel fixed z-50 flex flex-col overflow-hidden outline-none",
        mode === "fullscreen"
          ? "inset-4"
          : "inset-y-3 right-3",
      )}
    >
      <div className="p-frosted-panel-head">
        <span className="min-w-0 flex-1 truncate text-sm font-semibold tracking-[-0.015em]" style={{ color: "var(--v14-ink)" }}>{title}</span>
        {badge && (
          <span className="shrink-0 font-mono text-submeta font-medium" style={{ color: "var(--v14-ink-3)" }}>
            {badge}
          </span>
        )}
        <div className="flex shrink-0 items-center gap-1">
          {actions}
          {mode === "side_panel" && (
            <button
              type="button"
              onClick={() => onModeChange("fullscreen")}
              title={t("ui-htmlcard.mode_fullscreen")}
              aria-label={t("ui-htmlcard.mode_fullscreen")}
              className="p-v14-mode-btn p-html-expand-btn"
            >
              <Icon name="expand" size={14} />
            </button>
          )}
          <button
            type="button"
            onClick={() => onModeChange("inline")}
            title={t("ui-htmlcard.close")}
            aria-label={t("ui-htmlcard.close")}
            className="p-v14-mode-btn p-html-expand-btn"
          >
            <Icon name="x" size={14} />
          </button>
        </div>
      </div>
      <div className="flex min-h-0 flex-1 flex-col overflow-auto">{children}</div>
    </div>
  );

  if (typeof document === "undefined") return content;
  return createPortal(
    <div ref={layer} className="contents">
      {modal && (
        <div
          className="fixed inset-0 z-40 bg-black/50 backdrop-blur-sm"
          aria-hidden="true"
          onClick={() => onModeChange("inline")}
        />
      )}
      {content}
    </div>,
    document.body,
  );
}
