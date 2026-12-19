// One-click Restore All Defaults confirmation popover for the Interface Layout workbench toolbar.
import { t } from "../../../i18n";
import type { UIPlacementScope } from "../../../lib/ui-placements-wire";
import { Icon } from "../../../ui/icons";
import type { ScopeResetPlan } from "../interface-layout-model";
import { scopeLabelFor } from "./useWorkbenchNavigation";

export interface RestoreAllDialogProps {
  effectiveScope: UIPlacementScope;
  assistantName: string;
  alignRight: boolean;
  resetPlan: ScopeResetPlan;
  canConfirmRestoreAll: boolean;
  restoreIncludePrivate: boolean;
  setRestoreIncludePrivate: (v: boolean) => void;
  restoreIncludeSidebar: boolean;
  setRestoreIncludeSidebar: (v: boolean) => void;
  restoreIncludeOverview: boolean;
  setRestoreIncludeOverview: (v: boolean) => void;
  onConfirmRestoreAll: () => void;
  onClose: () => void;
}

export function RestoreAllDialog({
  effectiveScope,
  assistantName,
  alignRight,
  resetPlan,
  canConfirmRestoreAll,
  restoreIncludePrivate,
  setRestoreIncludePrivate,
  restoreIncludeSidebar,
  setRestoreIncludeSidebar,
  restoreIncludeOverview,
  setRestoreIncludeOverview,
  onConfirmRestoreAll,
  onClose,
}: RestoreAllDialogProps) {
  return (
    <div
      className="uil-locate-menu uil-restore-popover"
      data-testid="uil-restore-all-dialog"
      data-align={alignRight ? "right" : undefined}
      role="dialog"
      aria-label={t("settings-ui-layout.restore_all_dialog_title", {
        scope: scopeLabelFor(effectiveScope),
      })}
    >
      <div className="uil-pop-header">
        <div className="uil-pop-title-group">
          <Icon name="rotateLeft" size={13} stroke={1.9} />
          <span className="uil-pop-title">
            {t("settings-ui-layout.restore_all_dialog_title", {
              scope: scopeLabelFor(effectiveScope),
            })}
          </span>
        </div>
        <button
          type="button"
          className="uil-float-close"
          aria-label={t("settings-ui-layout.popover_close")}
          onClick={onClose}
        >
          <Icon name="x" size={12} stroke={2.1} />
        </button>
      </div>

      <div className="uil-restore-body">
        <p className="uil-restore-summary" data-testid="uil-restore-public-summary">
          {resetPlan.publicOps.length > 0
            ? t("settings-ui-layout.restore_all_public_summary", {
                regions: t("settings-ui-layout.history_summary_regions", { count: resetPlan.publicRegionCount }),
                overrides: t("settings-ui-layout.history_summary_overrides", { count: resetPlan.publicOverrideCount }),
              })
            : t("settings-ui-layout.restore_all_public_none")}
        </p>

        {(resetPlan.privateOps.length > 0 || resetPlan.sidebarCustomized || resetPlan.overviewCustomized) && (
          <div className="uil-restore-options">
            {resetPlan.privateOps.length > 0 && (
              <label className="uil-restore-check">
                <input
                  type="checkbox"
                  data-testid="uil-restore-opt-private"
                  checked={restoreIncludePrivate}
                  onChange={(e) => setRestoreIncludePrivate(e.target.checked)}
                />
                <span>
                  {t("settings-ui-layout.restore_all_opt_private", {
                    assistant: assistantName,
                    count: resetPlan.privateOverrideCount,
                  })}
                </span>
              </label>
            )}
            {resetPlan.sidebarCustomized && (
              <label className="uil-restore-check">
                <input
                  type="checkbox"
                  data-testid="uil-restore-opt-sidebar"
                  checked={restoreIncludeSidebar}
                  onChange={(e) => setRestoreIncludeSidebar(e.target.checked)}
                />
                <span>{t("settings-ui-layout.restore_all_opt_sidebar")}</span>
              </label>
            )}
            {resetPlan.overviewCustomized && (
              <label className="uil-restore-check">
                <input
                  type="checkbox"
                  data-testid="uil-restore-opt-overview"
                  checked={restoreIncludeOverview}
                  onChange={(e) => setRestoreIncludeOverview(e.target.checked)}
                />
                <span>{t("settings-ui-layout.restore_all_opt_overview")}</span>
              </label>
            )}
          </div>
        )}

        <div className="uil-restore-reassurance">
          <Icon name="info" size={12} className="shrink-0" />
          <span>{t("settings-ui-layout.restore_all_history_note")}</span>
        </div>
      </div>

      <div className="uil-restore-footer">
        <button
          type="button"
          className="uil-subtle-btn"
          data-testid="uil-restore-all-cancel"
          onClick={onClose}
        >
          {t("settings-ui-layout.nav_group_cancel")}
        </button>
        <button
          type="button"
          className="uil-restore-confirm-btn"
          data-testid="uil-restore-all-confirm"
          disabled={!canConfirmRestoreAll}
          onClick={onConfirmRestoreAll}
        >
          {t("settings-ui-layout.restore_all_confirm")}
        </button>
      </div>
    </div>
  );
}
