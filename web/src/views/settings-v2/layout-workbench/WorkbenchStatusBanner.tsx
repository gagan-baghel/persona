// Read-only and 409 conflict status banner for the Interface Layout workbench.
import { t } from "../../../i18n";
import { Icon } from "../../../ui/icons";
import type { WorkbenchLayout } from "./useWorkbenchLayout";

export interface WorkbenchStatusBannerProps {
  readOnlyReason: WorkbenchLayout["readOnlyReason"];
  conflictNotice: string | null;
  onDismissConflict: () => void;
}

export function WorkbenchStatusBanner({
  readOnlyReason,
  conflictNotice,
  onDismissConflict,
}: WorkbenchStatusBannerProps) {
  if (readOnlyReason === "unsupported") {
    return (
      <div className="uil-status-banner" role="status" data-testid="uil-readonly-banner" data-reason="unsupported">
        <Icon name="info" size={14} className="shrink-0 text-ink-2" />
        <span>{t("settings-ui-layout.readonly_unsupported")}</span>
      </div>
    );
  }
  if (readOnlyReason === "owner_unavailable") {
    return (
      <div className="uil-status-banner" role="status" data-testid="uil-readonly-banner" data-reason="owner_unavailable">
        <Icon name="warning" size={14} className="shrink-0 text-orange" />
        <span>{t("settings-ui-layout.readonly_offline")}</span>
      </div>
    );
  }
  if (conflictNotice) {
    return (
      <div className="uil-status-banner" role="status" data-testid="uil-conflict-banner">
        <Icon name="info" size={14} className="shrink-0 text-accent-ink" />
        <span>{conflictNotice}</span>
        <button type="button" className="uil-subtle-btn ml-auto" onClick={onDismissConflict}>
          {t("settings-ui-layout.popover_close")}
        </button>
      </div>
    );
  }
  return null;
}
