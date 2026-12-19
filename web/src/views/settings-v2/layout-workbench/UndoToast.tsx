// Non-blocking floating single-edit Undo Toast (#28869 Phase 12-6).
// Appears after a saved layout edit and reverts ONLY the leaves touched by that edit via `buildSingleEditUndo`.
import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { t } from "../../../i18n";
import type { UIPlacementScope } from "../../../lib/ui-placements-wire";
import { Icon } from "../../../ui/icons";
import { scopeLabelFor } from "./useWorkbenchNavigation";

const UNDO_TOAST_TTL_MS = 8_000;

export interface UndoToastItem {
  id: string;
  label: string;
  scope: UIPlacementScope;
  showScopeBadge?: boolean;
}

export interface UndoToastProps {
  item: UndoToastItem | null;
  undoing: boolean;
  onUndo: () => void;
  onDismiss: () => void;
}

export function UndoToast({ item, undoing, onUndo, onDismiss }: UndoToastProps) {
  const [paused, setPaused] = useState(false);

  useEffect(() => {
    setPaused(false);
  }, [item?.id]);

  useEffect(() => {
    if (!item || paused || undoing) return;
    const timer = window.setTimeout(() => onDismiss(), UNDO_TOAST_TTL_MS);
    return () => window.clearTimeout(timer);
  }, [item, onDismiss, paused, undoing]);

  if (!item || typeof document === "undefined") return null;

  return createPortal(
    <div className="uil-undo-toast-wrap" data-testid="uil-undo-toast-wrap">
      <div
        className="uil-undo-toast"
        data-testid="uil-undo-toast"
        data-undo-id={item.id}
        role="status"
        aria-live="polite"
        onMouseEnter={() => setPaused(true)}
        onMouseLeave={() => setPaused(false)}
        onFocus={() => setPaused(true)}
        onBlur={() => setPaused(false)}
      >
        <span className="uil-undo-toast-icon" aria-hidden="true">
          <Icon name="check" size={12} stroke={2.2} />
        </span>
        <span className="uil-undo-toast-text">{item.label}</span>
        {item.showScopeBadge && (
          <span className="uil-undo-toast-scope">{scopeLabelFor(item.scope)}</span>
        )}
        <button
          type="button"
          className="uil-undo-toast-btn"
          data-testid="uil-undo-action"
          disabled={undoing}
          onClick={onUndo}
        >
          <Icon name="undo" size={12} stroke={2} />
          <span>{undoing ? t("settings-ui-layout.undo_in_progress") : t("settings-ui-layout.undo_action")}</span>
        </button>
        <button
          type="button"
          className="uil-undo-toast-close"
          data-testid="uil-undo-dismiss"
          aria-label={t("settings-ui-layout.undo_dismiss")}
          disabled={undoing}
          onClick={onDismiss}
        >
          <Icon name="x" size={11} stroke={2.2} />
        </button>
      </div>
    </div>,
    document.body,
  );
}
