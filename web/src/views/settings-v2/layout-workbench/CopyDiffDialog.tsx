// Lazy-loaded Cross-Scope Copy Diff Confirmation Dialog (#28869 Phase 12-5).
// Loaded on demand only when the user chooses a target in "Copy to…" so the initial chunk budget stays untouched.
import { useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { t } from "../../../i18n";
import { DisclosureButton } from "../../../ui/Disclosure";
import { Icon } from "../../../ui/icons";
import { useEscapeClose, useModalFocus } from "../../../ui/overlay";
import { useModalBackground } from "../../../ui/modal-background";
import { entryVariantLabelFor } from "./EntryPresentationControls";
import { indentAnchorLabel } from "./RegionIndentControls";
import { MAX_ATOMIC_PATCH_OPS, type CopyDiffItem, type CopyScopeDiffPlan } from "./scope-diff";
import { scopeLabelFor } from "./useWorkbenchNavigation";

export interface CopyDiffDialogProps {
  plan: CopyScopeDiffPlan;
  busy: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}

function formatEntryVariantLabel(entryId: string | undefined, value: string): string {
  return entryId ? entryVariantLabelFor(entryId, value) : value;
}

function formatLeafValue(leaf: CopyDiffItem["leaf"], value: string | undefined, entryId?: string): string {
  if (!value) return t("settings-ui-layout.copy_diff_value_default");
  if (leaf === "visibility") {
    if (value === "pinned" || value === "more" || value === "hidden") {
      return t(`settings-ui-layout.vis_${value}`);
    }
  }
  if (leaf === "slot") {
    if (value === "in-composer") return t("settings-ui-layout.dest_in_composer");
    if (value === "bottom-bar") return t("settings-ui-layout.dest_bottom_bar");
  }
  if (leaf === "entry_variant") {
    return formatEntryVariantLabel(entryId, value);
  }
  if (leaf === "limit") {
    return value === "0"
      ? t("settings-ui-layout.limit_unlimited")
      : t("settings-ui-layout.limit_unit", { count: Number(value) });
  }
  if (leaf === "indent") {
    const [heading, row, anchor] = value.split(":");
    if (heading !== undefined && row !== undefined && (anchor === "disclosure" || anchor === "dot")) {
      return t("settings-ui-layout.indent_summary", {
        heading,
        row,
        anchor: indentAnchorLabel(anchor),
      });
    }
  }
  return value;
}

function describeDiffItem(item: CopyDiffItem): string {
  if (item.category === "unsupported") {
    return t("settings-ui-layout.copy_diff_item_unsupported");
  }
  if (item.category === "native_style") {
    return t("settings-ui-layout.copy_diff_item_native_style");
  }
  if (item.leaf === "order") {
    return t("settings-ui-layout.copy_diff_item_order");
  }
  if (item.leaf === "limit") {
    return t("settings-ui-layout.copy_diff_item_limit", {
      value: formatLeafValue("limit", item.toValue),
    });
  }
  if (item.leaf === "indent") {
    return t("settings-ui-layout.copy_diff_item_indent", {
      value: formatLeafValue("indent", item.toValue),
    });
  }
  if (item.leaf === "slot") {
    return t("settings-ui-layout.copy_diff_item_change", {
      from: formatLeafValue("slot", item.fromValue),
      to: formatLeafValue("slot", item.toValue),
    });
  }
  if (item.leaf === "visibility") {
    return t("settings-ui-layout.copy_diff_item_change", {
      from: formatLeafValue("visibility", item.fromValue),
      to: formatLeafValue("visibility", item.toValue),
    });
  }
  if (item.leaf === "entry_variant" || item.leaf === "variant") {
    return t("settings-ui-layout.copy_diff_item_style", {
      to: formatLeafValue(item.leaf, item.toValue, item.entryId),
    });
  }
  return "";
}

export function CopyDiffDialog({ plan, busy, onConfirm, onCancel }: CopyDiffDialogProps) {
  const [showDetails, setShowDetails] = useState(false);
  const detailsId = useId();
  const dialog = useRef<HTMLDivElement>(null);
  const backdrop = useRef<HTMLDivElement>(null);
  useEscapeClose(true, onCancel);
  useModalFocus(dialog);
  useModalBackground(backdrop, dialog);

  if (typeof document === "undefined") return null;

  const sourceLabel = scopeLabelFor(plan.sourceScope);
  const targetLabel = scopeLabelFor(plan.targetScope);
  const totalDetails =
    plan.items.syncable.length +
    plan.items.unsupported.length +
    plan.items.nativeStyle.length +
    plan.items.targetCustomized.length;
  const canApply = plan.operations.length > 0 && !busy && !plan.exceedsBatchLimit;

  const detailGroups = [
    {
      id: "syncable",
      title: t("settings-ui-layout.copy_diff_group_syncable", { count: plan.counts.syncable }),
      items: plan.items.syncable,
    },
    {
      id: "target_customized",
      title: t("settings-ui-layout.copy_diff_group_target_custom", { count: plan.counts.targetCustomized }),
      items: plan.items.targetCustomized,
    },
    {
      id: "native_style",
      title: t("settings-ui-layout.copy_diff_group_native_style", {
        target: targetLabel,
        count: plan.counts.nativeStyle,
      }),
      items: plan.items.nativeStyle,
    },
    {
      id: "unsupported",
      title: t("settings-ui-layout.copy_diff_group_unsupported", {
        target: targetLabel,
        count: plan.counts.unsupported,
      }),
      items: plan.items.unsupported,
    },
  ].filter((group) => group.items.length > 0);

  return createPortal(
    <div
      ref={backdrop}
      className="uil-copy-dialog-backdrop"
      data-testid="uil-copy-diff-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget) onCancel();
      }}
    >
      <div
        ref={dialog}
        className="uil-copy-dialog outline-none"
        role="dialog"
        aria-modal="true"
        tabIndex={-1}
        data-testid="uil-copy-diff-dialog"
        data-source-scope={plan.sourceScope}
        data-target-scope={plan.targetScope}
        aria-label={t("settings-ui-layout.copy_diff_title", { source: sourceLabel, target: targetLabel })}
      >
        <div className="uil-pop-header">
          <div className="uil-pop-title-group">
            <Icon name="copy" size={14} stroke={1.9} />
            <h3 className="uil-pop-title">
              {t("settings-ui-layout.copy_diff_title", { source: sourceLabel, target: targetLabel })}
            </h3>
          </div>
          <button
            type="button"
            className="uil-float-close"
            data-testid="uil-copy-diff-close"
            aria-label={t("settings-ui-layout.popover_close")}
            onClick={onCancel}
          >
            <Icon name="x" size={12} stroke={2.1} />
          </button>
        </div>

        <div className="uil-copy-dialog-body">
          <div className="uil-copy-stat-list" data-testid="uil-copy-diff-summary">
            <div className="uil-copy-stat-row" data-copy-diff-stat="syncable">
              <span className="uil-copy-stat-label">{t("settings-ui-layout.copy_diff_syncable")}</span>
              <span className="uil-copy-stat-val" data-tone={plan.counts.syncable > 0 ? "accent" : "muted"}>
                {t("settings-ui-layout.copy_diff_count", { count: plan.counts.syncable })}
              </span>
            </div>
            <div className="uil-copy-stat-row" data-copy-diff-stat="unsupported">
              <span className="uil-copy-stat-label">
                {t("settings-ui-layout.copy_diff_unsupported", { target: targetLabel })}
              </span>
              <span className="uil-copy-stat-val" data-tone="muted">
                {t("settings-ui-layout.copy_diff_count", { count: plan.counts.unsupported })}
              </span>
            </div>
            <div className="uil-copy-stat-row" data-copy-diff-stat="nativeStyle">
              <span className="uil-copy-stat-label">
                {t("settings-ui-layout.copy_diff_native_style", { target: targetLabel })}
              </span>
              <span className="uil-copy-stat-val" data-tone="muted">
                {t("settings-ui-layout.copy_diff_count", { count: plan.counts.nativeStyle })}
              </span>
            </div>
            <div className="uil-copy-stat-row" data-copy-diff-stat="targetCustomized">
              <span className="uil-copy-stat-label">{t("settings-ui-layout.copy_diff_target_custom")}</span>
              <span className="uil-copy-stat-val" data-tone={plan.counts.targetCustomized > 0 ? "warn" : "muted"}>
                {t("settings-ui-layout.copy_diff_count", { count: plan.counts.targetCustomized })}
              </span>
            </div>
          </div>

          {plan.exceedsBatchLimit && (
            <div className="uil-copy-notice uil-copy-notice-warn" role="alert" data-testid="uil-copy-diff-limit-warn">
              <Icon name="warning" size={13} className="shrink-0" />
              <span>
                {t("settings-ui-layout.copy_diff_batch_limit", {
                  count: plan.operations.length,
                  limit: MAX_ATOMIC_PATCH_OPS,
                })}
              </span>
            </div>
          )}

          {plan.operations.length === 0 && (
            <div className="uil-copy-notice" data-testid="uil-copy-diff-noop">
              <Icon name="info" size={13} className="shrink-0" />
              <span>{t("settings-ui-layout.copy_diff_nothing_to_apply", { target: targetLabel })}</span>
            </div>
          )}

          {plan.operations.length > 0 && !plan.exceedsBatchLimit && (
            <div className="uil-restore-reassurance">
              <Icon name="info" size={12} className="shrink-0" />
              <span>{t("settings-ui-layout.copy_diff_reassurance", { target: targetLabel })}</span>
            </div>
          )}

          {showDetails && detailGroups.length > 0 && (
            <div id={detailsId} className="uil-copy-details" data-testid="uil-copy-diff-details">
              {detailGroups.map((group) => (
                <div key={group.id} className="uil-copy-detail-group" data-diff-group={group.id}>
                  <div className="uil-copy-detail-head">{group.title}</div>
                  <div className="uil-copy-detail-rows" role="list">
                    {group.items.map((item) => {
                      const title = item.entryTitleKey ? t(item.entryTitleKey) : t(item.regionTitleKey);
                      const regionLabel = item.entryTitleKey ? t(item.regionTitleKey) : undefined;
                      return (
                        <div key={item.key} className="uil-copy-detail-row" role="listitem" data-diff-item={item.entryId ?? item.regionId}>
                          <span className="uil-copy-detail-main">
                            {item.entryIcon && <Icon name={item.entryIcon} size={12} stroke={1.85} className="shrink-0 text-ink-2" />}
                            <span className="uil-copy-detail-name">{title}</span>
                            {regionLabel && <span className="uil-copy-detail-region">{regionLabel}</span>}
                          </span>
                          <span className="uil-copy-detail-change">{describeDiffItem(item)}</span>
                        </div>
                      );
                    })}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="uil-copy-dialog-footer">
          {totalDetails > 0 ? (
            <DisclosureButton
              open={showDetails}
              onToggle={() => setShowDetails((v) => !v)}
              testId="uil-copy-diff-toggle"
              controls={detailsId}
            />
          ) : (
            <span />
          )}
          <div className="uil-copy-dialog-actions">
            <button
              type="button"
              className="uil-subtle-btn"
              data-testid="uil-copy-diff-cancel"
              onClick={onCancel}
            >
              {t("settings-ui-layout.nav_group_cancel")}
            </button>
            <button
              type="button"
              className="uil-copy-confirm-btn"
              data-testid="uil-copy-diff-confirm"
              disabled={!canApply}
              onClick={onConfirm}
            >
              {t("settings-ui-layout.copy_diff_apply_compatible")}
            </button>
          </div>
        </div>
      </div>
    </div>,
    document.body,
  );
}
