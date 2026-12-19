// Local Layout History v2 popover dialog with four-source restore & single-source retry (#28869 Phase 12-6).
import { t } from "../../../i18n";
import type { UIPlacementScope } from "../../../lib/ui-placements-wire";
import { Icon } from "../../../ui/icons";
import type { LayoutHistoryEntry, LayoutRollbackSource } from "../interface-layout-history";
import { scopeLabelFor } from "./useWorkbenchNavigation";
import {
  ALL_ROLLBACK_SOURCES,
  useHistoryRestoreContext,
  type SourceRollbackOutcome,
} from "./useWorkbenchRestore";
import {
  formatHistoryExactTime,
  formatHistoryRelativeTime,
  formatHistorySummary,
  historyReasonLabel,
} from "./workbenchFormatters";

export interface HistoryPopoverProps {
  effectiveScope: UIPlacementScope;
  alignRight: boolean;
  historyEntries: readonly LayoutHistoryEntry[];
  currentPayloadFingerprint: string;
  confirmClearHistory: boolean;
  setConfirmClearHistory: (v: boolean) => void;
  busy: boolean;
  onClearHistory: () => void;
  onRemoveEntry: (id: string) => void;
  onRollbackSnapshot: (entry: LayoutHistoryEntry) => void;
  onClose: () => void;
}

function sourceLabel(source: LayoutRollbackSource, assistantName: string): string {
  switch (source) {
    case "public":
      return t("settings-ui-layout.history_source_public");
    case "private":
      return t("settings-ui-layout.history_source_private", { assistant: assistantName });
    case "sidebar":
      return t("settings-ui-layout.history_source_sidebar");
    case "overview":
      return t("settings-ui-layout.history_source_overview");
  }
}

function outcomeLabel(outcome: SourceRollbackOutcome): string {
  switch (outcome) {
    case "succeeded":
      return t("settings-ui-layout.history_outcome_succeeded");
    case "failed":
      return t("settings-ui-layout.history_outcome_failed");
    case "conflict":
      return t("settings-ui-layout.history_outcome_conflict");
  }
}

function snapshotSourcesOf(entry: LayoutHistoryEntry): LayoutRollbackSource[] {
  const sources: LayoutRollbackSource[] = [];
  if (entry.summary.publicRegions > 0 || entry.payload.publicOverrides.length > 0) {
    sources.push("public");
  }
  if (entry.summary.hasPrivateOverrides || entry.payload.privateSavedPrompts) {
    sources.push("private");
  }
  if (entry.summary.hasSidebarCustom) {
    sources.push("sidebar");
  }
  if (entry.summary.hasOverviewCustom) {
    sources.push("overview");
  }
  return sources.length > 0 ? sources : ["public"];
}

export function HistoryPopover({
  effectiveScope,
  alignRight,
  historyEntries,
  currentPayloadFingerprint,
  confirmClearHistory,
  setConfirmClearHistory,
  busy,
  onClearHistory,
  onRemoveEntry,
  onRollbackSnapshot,
  onClose,
}: HistoryPopoverProps) {
  const restoreCtx = useHistoryRestoreContext();
  const assistantName = restoreCtx?.assistantName || "Persona";
  const selectedSources = restoreCtx?.selectedSources ?? (["public", "private"] as const);
  const rollbackReport = restoreCtx?.rollbackReport ?? null;
  const retryingSource = restoreCtx?.retryingSource ?? null;
  const nowMs = Date.now();

  return (
    <div
      className="uil-locate-menu uil-history-popover"
      data-testid="uil-history-popover"
      data-align={alignRight ? "right" : undefined}
      role="dialog"
      aria-label={t("settings-ui-layout.history_title")}
    >
      <div className="uil-pop-header">
        <div className="uil-pop-title-group">
          <Icon name="history" size={13} stroke={1.9} />
          <span className="uil-pop-title">{t("settings-ui-layout.history_title")}</span>
          <span className="uil-pop-scope-pill">{scopeLabelFor(effectiveScope)}</span>
        </div>
        <div className="uil-pop-header-actions">
          {historyEntries.length > 0 &&
            (confirmClearHistory ? (
              <>
                <button
                  type="button"
                  className="uil-pop-danger-link"
                  data-testid="uil-history-clear-confirm"
                  onClick={onClearHistory}
                >
                  {t("settings-ui-layout.history_clear_confirm")}
                </button>
                <button
                  type="button"
                  className="uil-subtle-btn"
                  onClick={() => setConfirmClearHistory(false)}
                >
                  {t("settings-ui-layout.nav_group_cancel")}
                </button>
              </>
            ) : (
              <button
                type="button"
                className="uil-subtle-btn"
                data-testid="uil-history-clear"
                onClick={() => setConfirmClearHistory(true)}
              >
                {t("settings-ui-layout.history_clear_btn")}
              </button>
            ))}
          <button
            type="button"
            className="uil-float-close"
            aria-label={t("settings-ui-layout.popover_close")}
            onClick={onClose}
          >
            <Icon name="x" size={12} stroke={2.1} />
          </button>
        </div>
      </div>

      <p className="uil-pop-hint">
        {t("settings-ui-layout.history_hint", { scope: scopeLabelFor(effectiveScope) })}
      </p>

      {/* Four independent storage source selectors (never pretends cross-source atomicity) */}
      {restoreCtx && historyEntries.length > 0 && (
        <div
          className="uil-history-sources"
          data-testid="uil-history-sources"
          role="group"
          aria-label={t("settings-ui-layout.history_sources_aria")}
        >
          <div className="uil-history-sources-head">
            <span className="uil-history-sources-title">{t("settings-ui-layout.history_sources_title")}</span>
            <span className="uil-history-sources-note">{t("settings-ui-layout.history_sources_independent_note")}</span>
          </div>
          <div className="uil-history-sources-grid">
            {ALL_ROLLBACK_SOURCES.map((src) => {
              const checked = selectedSources.includes(src);
              return (
                <label
                  key={src}
                  className="uil-history-source-chip"
                  data-history-source={src}
                  data-checked={checked ? "true" : undefined}
                >
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={busy}
                    onChange={() => restoreCtx.toggleSource(src)}
                  />
                  <span>{sourceLabel(src, assistantName)}</span>
                </label>
              );
            })}
          </div>
        </div>
      )}

      {/* Honest per-source partial failure / conflict status with single-source retry */}
      {rollbackReport && restoreCtx && (
        <div
          className="uil-history-report"
          data-testid="uil-history-rollback-report"
          role="alert"
        >
          <div className="uil-history-report-head">
            <span className="uil-history-report-title">{t("settings-ui-layout.history_partial_title")}</span>
            <button
              type="button"
              className="uil-float-close"
              aria-label={t("settings-ui-layout.popover_close")}
              onClick={restoreCtx.dismissRollbackReport}
            >
              <Icon name="x" size={11} stroke={2.1} />
            </button>
          </div>
          <div className="uil-history-report-rows">
            {rollbackReport.plannedSources.map((src) => {
              const outcome = rollbackReport.outcomes[src];
              if (!outcome) return null;
              const errorText = rollbackReport.errors[src];
              const isRetrying = retryingSource === src;
              return (
                <div
                  key={src}
                  className="uil-history-report-row"
                  data-history-report-source={src}
                  data-history-report-outcome={outcome}
                >
                  <div className="uil-history-report-main">
                    <span className="uil-history-report-name">{sourceLabel(src, assistantName)}</span>
                    <span className="uil-history-report-badge" data-outcome={outcome}>
                      {outcomeLabel(outcome)}
                    </span>
                  </div>
                  {errorText && <p className="uil-history-report-err">{errorText}</p>}
                  {outcome === "failed" && (
                    <button
                      type="button"
                      className="uil-history-retry-btn"
                      data-history-retry-source={src}
                      disabled={busy || isRetrying}
                      onClick={() => restoreCtx.retryRollbackSource(src)}
                    >
                      <Icon name="retry" size={11} stroke={2} />
                      <span>
                        {isRetrying
                          ? t("settings-ui-layout.history_retrying_btn")
                          : t("settings-ui-layout.history_retry_source_btn")}
                      </span>
                    </button>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      )}

      {historyEntries.length === 0 ? (
        <p className="uil-pop-empty" data-testid="uil-history-empty">
          {t("settings-ui-layout.history_empty", { scope: scopeLabelFor(effectiveScope) })}
        </p>
      ) : (
        <div className="uil-history-list" role="list" data-testid="uil-history-list">
          {historyEntries.map((entry) => {
            const isCurrent = entry.fingerprint === currentPayloadFingerprint;
            const exact = formatHistoryExactTime(entry.createdAt, nowMs);
            const rel = formatHistoryRelativeTime(entry.createdAt, nowMs);
            const summaryText = formatHistorySummary(entry);
            const ownerKind = entry.owner?.kind ?? "hub_public";
            const ownerLabel =
              ownerKind === "assistant_private"
                ? t("settings-ui-layout.private_owner_badge", { assistant: assistantName })
                : t("settings-ui-layout.history_owner_public");
            const entrySources = snapshotSourcesOf(entry);

            return (
              <div
                key={entry.id}
                role="listitem"
                className="uil-history-item"
                data-history-entry={entry.id}
                data-history-reason={entry.reason}
                data-history-owner={ownerKind}
                data-history-schema={String(entry.schemaVersion ?? 1)}
                data-current={isCurrent ? "true" : undefined}
              >
                <div className="uil-history-item-main">
                  <div className="uil-history-item-top">
                    <span className="uil-history-reason">{historyReasonLabel(entry.reason)}</span>
                    <span className="uil-history-owner-pill" data-owner-kind={ownerKind}>
                      {ownerLabel}
                    </span>
                    <span className="uil-history-time" title={exact.full}>
                      {rel} · {exact.short}
                    </span>
                  </div>
                  <div className="uil-history-summary" title={summaryText}>
                    {summaryText}
                  </div>
                  <div className="uil-history-source-tags">
                    {entrySources.map((src) => (
                      <span key={src} className="uil-history-source-tag" data-source-tag={src}>
                        {sourceLabel(src, assistantName)}
                      </span>
                    ))}
                  </div>
                </div>
                <div className="uil-history-item-actions">
                  {isCurrent ? (
                    <span className="uil-history-current-pill">
                      {t("settings-ui-layout.history_current_badge")}
                    </span>
                  ) : (
                    <button
                      type="button"
                      className="uil-history-restore-btn"
                      data-history-restore={entry.id}
                      disabled={busy}
                      onClick={() => onRollbackSnapshot(entry)}
                    >
                      {t("settings-ui-layout.history_restore_btn")}
                    </button>
                  )}
                  <button
                    type="button"
                    className="uil-history-del-btn"
                    data-history-delete={entry.id}
                    aria-label={t("settings-ui-layout.history_delete_entry")}
                    title={t("settings-ui-layout.history_delete_entry")}
                    disabled={busy}
                    onClick={() => onRemoveEntry(entry.id)}
                  >
                    <Icon name="trash" size={11} />
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
