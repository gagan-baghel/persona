// Portal wrapper for `side_panel` / `fullscreen` display mode on declarative UI v14 cards (RFC 3.5).
// Narrow viewports (< 1024px) automatically fall back `side_panel` to `fullscreen`.
import { useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n";
import { cx } from "./atoms";
import { Icon } from "./icons";
import { useEscapeClose, useModalFocus } from "./overlay";
import { useModalBackground } from "./modal-background";
import "./intelligent-card.css";

export type CardDisplayMode = "inline" | "side_panel" | "fullscreen";

export function effectiveCardDisplayMode(mode: CardDisplayMode, width?: number): CardDisplayMode {
  if (mode !== "side_panel") return mode;
  const w = width ?? (typeof window !== "undefined" ? window.innerWidth : 1280);
  return w < 1024 ? "fullscreen" : "side_panel";
}

export function CardDisplayModal({
  mode,
  title,
  onModeChange,
  children,
}: {
  mode: Exclude<CardDisplayMode, "inline">;
  title: string;
  onModeChange: (next: CardDisplayMode) => void;
  children: ReactNode;
}) {
  const dialog = useRef<HTMLDivElement>(null);
  const layer = useRef<HTMLDivElement>(null);
  const modal = mode === "fullscreen";
  useEscapeClose(true, () => onModeChange("inline"));
  useModalFocus(dialog, modal);
  useModalBackground(layer, dialog, modal);

  const panel = (
    <div
      ref={dialog}
      role="dialog"
      aria-modal={modal ? "true" : undefined}
      aria-label={title}
      tabIndex={-1}
      data-card-display-modal={mode}
      style={mode === "side_panel" ? { width: "min(560px, 48vw)" } : undefined}
      className={cx(
        "p-frosted-panel fixed z-50 flex flex-col overflow-hidden outline-none",
        mode === "fullscreen"
          ? "inset-4"
          : "inset-y-3 right-3",
      )}
    >
      <div className="p-frosted-panel-head">
        <span className="min-w-0 flex-1 truncate text-sm font-semibold tracking-[-0.015em]" style={{ color: "var(--v14-ink)" }}>{title}</span>
        {mode === "side_panel" ? (
          <button type="button" onClick={() => onModeChange("fullscreen")} className="p-v14-mode-btn">
            {t("ui-htmlcard.mode_fullscreen")}
          </button>
        ) : (
          <button type="button" onClick={() => onModeChange("side_panel")} className="p-v14-mode-btn hidden sm:inline-flex">
            {t("ui-htmlcard.mode_side_panel")}
          </button>
        )}
        <button type="button" onClick={() => onModeChange("inline")} title={t("ui-htmlcard.close")} className="p-v14-mode-btn">
          <Icon name="x" size={12} />
          <span className="sr-only">{t("ui-htmlcard.close")}</span>
        </button>
      </div>
      <div className="min-h-0 flex-1 overflow-auto p-4">{children}</div>
    </div>
  );

  if (typeof document === "undefined") return panel;
  return createPortal(
    <div ref={layer} className="contents">
      {modal && (
        <div className="fixed inset-0 z-40 bg-black/50 backdrop-blur-sm" aria-hidden="true" onClick={() => onModeChange("inline")} />
      )}
      {panel}
    </div>,
    document.body,
  );
}
