// Authoritative Git Workspaces & Mirrors storage inventory and per-item preview/reclaim UI (#25963).
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { isAbort } from "../../lib/api";
import { when, whenExact } from "../../lib/format";
import { bytesBin } from "../../lib/machine-detail";
import { isMeaningfulTime } from "../../lib/times";
import type { Machine } from "../../lib/types";
import { Button, cx, Dialog, Loading, Pill } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import {
  allGitStorageResources,
  buildFrozenPreviewSnapshot,
  classifyGitStorageError,
  confirmGitStorageReclaim,
  fetchGitStorageInventory,
  formatEstimatedBytes,
  formatMirrorRef,
  formatResourceKindLabel,
  formatResourceTitle,
  formatSkipReason,
  GIT_STORAGE_SELECTION_LIMIT,
  mirrorPolicyLabel,
  previewGitStorageReclaim,
  stripPreviewTokens,
  summarizeReclaimOutcome,
  type FrozenGitReclaimPreview,
  type GitMirrorReclaimAction,
  type GitStorageError,
  type GitStorageRemoval,
  type GitStorageResource,
  type MachineGitStorageReport,
  type StorageReclaimReport,
} from "./git-storage";

interface ResultSnapshot {
  report: StorageReclaimReport;
  labels: Readonly<Record<string, { title: string; path?: string }>>;
}

function MirrorModeSwitch({
  value,
  disabled,
  testId,
  onChange,
}: {
  value: GitMirrorReclaimAction;
  disabled: boolean;
  testId: string;
  onChange: (next: GitMirrorReclaimAction) => void;
}) {
  const options: { value: GitMirrorReclaimAction; label: string }[] = [
    { value: "cache_deleted", label: t("machines-storage.git_mirror_mode_cache_deleted") },
    { value: "disabled", label: t("machines-storage.git_mirror_mode_disabled") },
  ];
  return (
    <div
      role="radiogroup"
      aria-label={t("machines-storage.git_mirror_mode_label")}
      data-testid={testId}
      className="inline-flex rounded-control bg-field p-0.5 shadow-hairline"
    >
      {options.map((opt) => {
        const active = value === opt.value;
        return (
          <button
            key={opt.value}
            type="button"
            role="radio"
            aria-checked={active}
            disabled={disabled}
            data-mirror-mode-option={opt.value}
            onClick={() => {
              if (!active) onChange(opt.value);
            }}
            className={cx(
              "rounded-chip px-2.5 py-1 text-submeta font-medium whitespace-nowrap transition-colors duration-150 disabled:opacity-50",
              active ? "bg-surface text-ink shadow-hairline" : "text-ink-2 hover:text-ink",
            )}
          >
            {opt.label}
          </button>
        );
      })}
    </div>
  );
}

export function GitStorageSection({
  machine,
  onReclaimed,
}: {
  machine: Machine;
  onReclaimed?: () => void;
}) {
  const machineId = machine.id;

  const [loading, setLoading] = useState(false);
  const [report, setReport] = useState<MachineGitStorageReport | null>(null);
  const [error, setError] = useState<GitStorageError | null>(null);

  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [mirrorAction, setMirrorAction] = useState<GitMirrorReclaimAction>("cache_deleted");

  const [previewBusy, setPreviewBusy] = useState(false);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [frozenPreview, setFrozenPreview] = useState<FrozenGitReclaimPreview | null>(null);
  const [previewConflict, setPreviewConflict] = useState(false);
  const [dialogError, setDialogError] = useState<GitStorageError | null>(null);

  const [reclaimBusy, setReclaimBusy] = useState(false);
  const [reclaimResult, setReclaimResult] = useState<ResultSnapshot | null>(null);

  const machineIdRef = useRef(machineId);
  machineIdRef.current = machineId;
  const dialogSelectionRef = useRef<Set<string>>(new Set());
  const inventoryCtrlRef = useRef<AbortController | null>(null);
  const previewCtrlRef = useRef<AbortController | null>(null);
  const reclaimCtrlRef = useRef<AbortController | null>(null);

  // Abort in-flight requests and reset state when switching machines or online status changes.
  useEffect(() => {
    inventoryCtrlRef.current?.abort();
    inventoryCtrlRef.current = null;
    previewCtrlRef.current?.abort();
    previewCtrlRef.current = null;
    reclaimCtrlRef.current?.abort();
    reclaimCtrlRef.current = null;
    setLoading(false);
    setReport(null);
    setError(null);
    setSelectedIds(new Set());
    setMirrorAction("cache_deleted");
    setPreviewBusy(false);
    setDialogOpen(false);
    setFrozenPreview(null);
    dialogSelectionRef.current = new Set();
    setPreviewConflict(false);
    setDialogError(null);
    setReclaimBusy(false);
    setReclaimResult(null);
    return () => {
      inventoryCtrlRef.current?.abort();
      inventoryCtrlRef.current = null;
      previewCtrlRef.current?.abort();
      previewCtrlRef.current = null;
      reclaimCtrlRef.current?.abort();
      reclaimCtrlRef.current = null;
    };
  }, [machineId, machine.online]);

  const activeReport = useMemo(
    () => (report && report.machine_id === machineId ? report : null),
    [report, machineId],
  );

  const storesById = useMemo(() => {
    const map = new Map<string, GitStorageResource>();
    for (const store of activeReport?.workspace_object_stores ?? []) {
      map.set(store.resource_id, store);
    }
    return map;
  }, [activeReport]);

  const allResources = useMemo(() => allGitStorageResources(activeReport), [activeReport]);

  const reclaimableItems = useMemo(
    () => allResources.filter((item) => item.can_reclaim),
    [allResources],
  );

  const selectedReclaimable = useMemo(
    () => reclaimableItems.filter((item) => selectedIds.has(item.resource_id)),
    [reclaimableItems, selectedIds],
  );

  const selectedEstimatedBytes = useMemo(
    () => selectedReclaimable.reduce((sum, item) => sum + item.estimated_bytes, 0),
    [selectedReclaimable],
  );

  const selectedHasPartial = useMemo(
    () => selectedReclaimable.some((item) => Boolean(item.size_partial)),
    [selectedReclaimable],
  );

  const atSelectionLimit = selectedReclaimable.length >= GIT_STORAGE_SELECTION_LIMIT;

  const pruneSelectionToReport = useCallback((nextReport: MachineGitStorageReport) => {
    const reclaimable = new Set(
      allGitStorageResources(nextReport)
        .filter((item) => item.can_reclaim)
        .map((item) => item.resource_id),
    );
    setSelectedIds((prev) => {
      const next = new Set<string>();
      for (const id of prev) {
        if (reclaimable.has(id) && next.size < GIT_STORAGE_SELECTION_LIMIT) {
          next.add(id);
        }
      }
      return next;
    });
  }, []);

  const loadInventory = useCallback(
    async (preserveResult = false) => {
      const mid = machineIdRef.current;
      inventoryCtrlRef.current?.abort();
      previewCtrlRef.current?.abort();
      previewCtrlRef.current = null;
      setPreviewBusy(false);
      setDialogOpen(false);
      setFrozenPreview(null);
      setPreviewConflict(false);
      setDialogError(null);
      const ctrl = new AbortController();
      inventoryCtrlRef.current = ctrl;
      setLoading(true);
      setError(null);
      if (!preserveResult) {
        setReclaimResult(null);
      }
      try {
        const res = await fetchGitStorageInventory(mid, ctrl.signal);
        if (ctrl.signal.aborted || mid !== machineIdRef.current) return;
        setReport(res);
        pruneSelectionToReport(res);
      } catch (e) {
        if (ctrl.signal.aborted || isAbort(e) || mid !== machineIdRef.current) return;
        setError(classifyGitStorageError(e));
      } finally {
        if (inventoryCtrlRef.current === ctrl) {
          inventoryCtrlRef.current = null;
          setLoading(false);
        }
      }
    },
    [pruneSelectionToReport],
  );

  const runDryRunPreview = useCallback(
    async (
      action: GitMirrorReclaimAction,
      selectionSnapshot: ReadonlySet<string>,
      openDialog: boolean,
    ) => {
      const mid = machineIdRef.current;
      previewCtrlRef.current?.abort();
      const ctrl = new AbortController();
      previewCtrlRef.current = ctrl;
      setPreviewBusy(true);
      setDialogError(null);
      setError(null);
      if (openDialog) {
        setDialogOpen(true);
        setPreviewConflict(false);
        setFrozenPreview(null);
      }
      try {
        const fresh = await previewGitStorageReclaim(mid, action, ctrl.signal);
        if (ctrl.signal.aborted || mid !== machineIdRef.current) return;
        const prevReport = activeReport;
        setReport(fresh);
        pruneSelectionToReport(fresh);
        if (openDialog) {
          const snapshot = buildFrozenPreviewSnapshot(
            mid,
            selectionSnapshot,
            prevReport,
            fresh,
            action,
          );
          setFrozenPreview(snapshot);
          setPreviewConflict(false);
        }
      } catch (e) {
        if (ctrl.signal.aborted || isAbort(e) || mid !== machineIdRef.current) return;
        const classified = classifyGitStorageError(e);
        if (openDialog) {
          setDialogError(classified);
        } else {
          setError(classified);
        }
      } finally {
        if (previewCtrlRef.current === ctrl) {
          previewCtrlRef.current = null;
          setPreviewBusy(false);
        }
      }
    },
    [activeReport, pruneSelectionToReport],
  );

  const toggleItem = (resourceId: string) => {
    previewCtrlRef.current?.abort();
    previewCtrlRef.current = null;
    setPreviewBusy(false);
    setDialogOpen(false);
    setFrozenPreview(null);
    dialogSelectionRef.current = new Set();
    setPreviewConflict(false);
    setDialogError(null);
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(resourceId)) {
        next.delete(resourceId);
      } else if (next.size < GIT_STORAGE_SELECTION_LIMIT) {
        next.add(resourceId);
      }
      return next;
    });
  };

  const selectAllReclaimable = () => {
    previewCtrlRef.current?.abort();
    previewCtrlRef.current = null;
    setPreviewBusy(false);
    setDialogOpen(false);
    setFrozenPreview(null);
    const next = new Set<string>();
    for (const item of reclaimableItems) {
      if (next.size >= GIT_STORAGE_SELECTION_LIMIT) break;
      next.add(item.resource_id);
    }
    setSelectedIds(next);
  };

  const clearSelection = () => {
    previewCtrlRef.current?.abort();
    previewCtrlRef.current = null;
    setPreviewBusy(false);
    setDialogOpen(false);
    setFrozenPreview(null);
    setSelectedIds(new Set());
  };

  const handleMirrorActionChange = (nextAction: GitMirrorReclaimAction) => {
    if (nextAction === mirrorAction || reclaimBusy) return;
    setMirrorAction(nextAction);
    setPreviewConflict(false);
    setDialogError(null);
    // Immediately invalidate any tokens issued under the previous mirror action.
    setReport((prev) => (prev ? stripPreviewTokens(prev) : prev));
    if (dialogOpen) {
      const selection =
        dialogSelectionRef.current.size > 0
          ? new Set(dialogSelectionRef.current)
          : new Set(selectedIds);
      void runDryRunPreview(nextAction, selection, true);
    } else if (activeReport) {
      void runDryRunPreview(nextAction, new Set(selectedIds), false);
    }
  };

  const openPreviewDialog = () => {
    if (selectedReclaimable.length === 0 || previewBusy || reclaimBusy) return;
    const selection = new Set(selectedReclaimable.map((item) => item.resource_id));
    dialogSelectionRef.current = selection;
    void runDryRunPreview(mirrorAction, selection, true);
  };

  const refreshConflictedPreview = () => {
    if (!dialogOpen || previewBusy || reclaimBusy) return;
    const selection =
      dialogSelectionRef.current.size > 0
        ? new Set(dialogSelectionRef.current)
        : new Set(selectedIds);
    void runDryRunPreview(mirrorAction, selection, true);
  };

  const executeReclaim = async () => {
    if (
      !frozenPreview ||
      previewConflict ||
      previewBusy ||
      reclaimBusy ||
      frozenPreview.readyItems.length === 0
    ) {
      return;
    }
    const mid = machineIdRef.current;
    if (frozenPreview.machineId !== mid) return;
    const selections = frozenPreview.readyItems
      .filter((item) => Boolean(item.preview_token))
      .slice(0, GIT_STORAGE_SELECTION_LIMIT)
      .map((item) => ({
        resource_id: item.resource_id,
        preview_token: item.preview_token!,
      }));
    if (selections.length === 0) return;

    const labels: Record<string, { title: string; path?: string }> = {};
    for (const item of frozenPreview.readyItems) {
      labels[item.resource_id] = { title: formatResourceTitle(item), path: item.path };
    }

    reclaimCtrlRef.current?.abort();
    const ctrl = new AbortController();
    reclaimCtrlRef.current = ctrl;
    setReclaimBusy(true);
    setDialogError(null);

    try {
      const res = await confirmGitStorageReclaim(mid, selections, ctrl.signal);
      if (ctrl.signal.aborted || mid !== machineIdRef.current) return;
      setReclaimResult({ report: res, labels });
      setDialogOpen(false);
      setFrozenPreview(null);
      setPreviewConflict(false);
      setSelectedIds(new Set());
      onReclaimed?.();
      await loadInventory(true);
    } catch (e) {
      if (ctrl.signal.aborted || isAbort(e) || mid !== machineIdRef.current) return;
      const classified = classifyGitStorageError(e);
      if (classified.kind === "preview_changed") {
        setPreviewConflict(true);
        setDialogError(null);
        // Strip stale tokens so the old preview cannot be resubmitted.
        setReport((prev) => (prev ? stripPreviewTokens(prev) : prev));
      } else {
        setDialogError(classified);
      }
    } finally {
      if (reclaimCtrlRef.current === ctrl) {
        reclaimCtrlRef.current = null;
        setReclaimBusy(false);
      }
    }
  };

  const resultSummary = useMemo(
    () => (reclaimResult ? summarizeReclaimOutcome(reclaimResult.report.items) : null),
    [reclaimResult],
  );

  const renderResourceRow = (item: GitStorageResource) => {
    const checked = item.can_reclaim && selectedIds.has(item.resource_id);
    const checkboxDisabled =
      !item.can_reclaim ||
      previewBusy ||
      reclaimBusy ||
      (!checked && atSelectionLimit);
    const title = formatResourceTitle(item);
    const linkedStore = item.object_store_id ? storesById.get(item.object_store_id) : undefined;
    const mirrorBranch = formatMirrorRef(
      item.mirror_default_ref || item.mirror_config?.last_default_ref,
    );
    const mirrorSyncedAt =
      (isMeaningfulTime(item.mirror_last_synced_at) ? item.mirror_last_synced_at : undefined) ||
      (isMeaningfulTime(item.mirror_config?.last_synced_at)
        ? item.mirror_config?.last_synced_at
        : undefined);
    const mirrorPolicy = mirrorPolicyLabel(item.mirror_config);
    const showSizeDash =
      item.estimated_bytes === 0 &&
      ((item.resource_kind === "repo_mirror" && item.mirror_presence === "absent") ||
        item.resource_kind === "unknown_worktree");

    return (
      <li
        key={item.resource_id}
        className="py-2.5 first:pt-0 last:pb-0"
        data-git-resource={item.resource_id}
        data-git-kind={item.resource_kind}
      >
        <div className="flex items-start gap-2.5">
          {item.can_reclaim ? (
            <input
              type="checkbox"
              className="mt-1 accent-accent"
              aria-label={title}
              checked={checked}
              disabled={checkboxDisabled}
              onChange={() => toggleItem(item.resource_id)}
              data-git-checkbox={item.resource_id}
            />
          ) : (
            <span className="mt-1 inline-block size-3.5 shrink-0" aria-hidden />
          )}

          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                <span className="truncate text-meta font-medium text-ink">{title}</span>

                {item.resource_kind === "managed_worktree" &&
                  item.repo_id &&
                  item.repo_id !== title && (
                    <Pill>{item.repo_id}</Pill>
                  )}

                {item.resource_kind === "empty_workspace" && (
                  <Pill>{t("machines-storage.git_kind_empty_workspace")}</Pill>
                )}

                {item.resource_kind === "unknown_worktree" && (
                  <Pill tone="orange" data-git-unmanaged="">
                    {t("machines-storage.git_unknown_worktree_badge")}
                  </Pill>
                )}

                {item.resource_kind === "shared_store" && (
                  <Pill tone="accent">{t("machines-storage.git_kind_shared_store")}</Pill>
                )}

                {item.resource_kind === "private_store" && (
                  <Pill>{t("machines-storage.git_kind_private_store")}</Pill>
                )}

                {item.task_status === "open" && (
                  <Pill tone="accent">{t("machines-storage.git_task_open")}</Pill>
                )}

                {item.task_status === "closed" && (
                  <Pill
                    title={
                      isMeaningfulTime(item.task_closed_at)
                        ? whenExact(item.task_closed_at)
                        : undefined
                    }
                  >
                    {t("machines-storage.git_task_closed")}
                  </Pill>
                )}

                {item.resource_kind === "repo_mirror" && item.mirror_presence === "present" && (
                  <Pill tone="green">{t("machines-storage.git_mirror_on_disk")}</Pill>
                )}

                {item.resource_kind === "repo_mirror" && item.mirror_presence === "absent" && (
                  <Pill>{t("machines-storage.git_mirror_not_on_disk")}</Pill>
                )}

                {mirrorPolicy && <Pill>{mirrorPolicy}</Pill>}
              </div>

              <div className="flex shrink-0 items-center gap-1.5">
                {item.size_partial && (
                  <Pill tone="orange" size="sm" data-git-size-partial="">
                    {t("machines-storage.git_size_partial_badge")}
                  </Pill>
                )}
                <span className="font-mono text-meta text-ink-2 tabular-nums">
                  {showSizeDash
                    ? "—"
                    : formatEstimatedBytes(item.estimated_bytes, item.size_partial)}
                </span>
              </div>
            </div>

            <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-submeta text-ink-3">
              {item.path && (
                <span className="max-w-full truncate font-mono" title={item.path}>
                  {item.path}
                </span>
              )}

              {item.task_status === "closed" && isMeaningfulTime(item.task_closed_at) && (
                <span title={whenExact(item.task_closed_at)}>
                  {t("machines-storage.git_task_closed_at", { time: when(item.task_closed_at) })}
                </span>
              )}

              {linkedStore && (
                <span>
                  {linkedStore.resource_kind === "shared_store"
                    ? t("machines-storage.git_linked_shared_store")
                    : t("machines-storage.git_linked_private_store")}
                </span>
              )}

              {(item.resource_kind === "shared_store" ||
                item.resource_kind === "private_store") && (
                <>
                  {item.active_worktrees !== undefined && (
                    <span className="tabular-nums">
                      {t("machines-storage.git_active_worktrees", { count: item.active_worktrees })}
                    </span>
                  )}
                  {item.retained_refs && (
                    <span>
                      {item.retained_refs === "present"
                        ? t("machines-storage.git_retained_refs_present")
                        : t("machines-storage.git_retained_refs_absent")}
                    </span>
                  )}
                  {item.retained_objects && (
                    <span>
                      {item.retained_objects === "present"
                        ? t("machines-storage.git_retained_objects_present")
                        : t("machines-storage.git_retained_objects_absent")}
                    </span>
                  )}
                </>
              )}

              {item.resource_kind === "repo_mirror" && (
                <>
                  {mirrorBranch && (
                    <span className="font-mono text-ink-2">{mirrorBranch}</span>
                  )}
                  <span title={mirrorSyncedAt ? whenExact(mirrorSyncedAt) : undefined}>
                    {mirrorSyncedAt
                      ? t("machines-storage.git_mirror_synced", { time: when(mirrorSyncedAt) })
                      : t("machines-storage.git_mirror_never_synced")}
                  </span>
                  {item.active_worktrees !== undefined && item.active_worktrees > 0 && (
                    <span className="tabular-nums">
                      {t("machines-storage.git_active_worktrees", { count: item.active_worktrees })}
                    </span>
                  )}
                </>
              )}
            </div>

            {item.resource_kind === "repo_mirror" && item.mirror_config?.last_error && (
              <p className="mt-1 break-words text-submeta text-red">
                {item.mirror_config.last_error}
              </p>
            )}

            {!item.can_reclaim && item.skip_reason && (
              <p
                className="mt-1 flex items-start gap-1.5 text-submeta text-ink-3"
                data-git-skip-reason={item.skip_reason}
              >
                <Icon name="info" size={12} className="mt-0.5 shrink-0 text-ink-3" />
                <span>{formatSkipReason(item.skip_reason)}</span>
              </p>
            )}
          </div>
        </div>
      </li>
    );
  };

  const renderResultItem = (item: GitStorageRemoval) => {
    const meta = reclaimResult?.labels[item.resource_id];
    const label = meta?.title || item.resource_id.slice(0, 12);
    const hasMeasured = typeof item.freed_bytes === "number" && Number.isFinite(item.freed_bytes);
    const hasContainerMeasured =
      typeof item.container_freed_bytes === "number" &&
      Number.isFinite(item.container_freed_bytes);

    return (
      <li
        key={item.resource_id}
        className="rounded-control bg-surface px-2.5 py-2 shadow-hairline"
        data-git-result-item={item.resource_id}
        data-removed={String(item.removed)}
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <span className="truncate text-meta font-medium text-ink">{label}</span>
            <Pill size="sm">{formatResourceKindLabel(item.resource_kind)}</Pill>
            <Pill tone={item.removed ? "green" : "orange"} size="sm">
              {item.removed
                ? t("machines-storage.git_result_removed")
                : t("machines-storage.git_result_skipped")}
            </Pill>
          </div>
          {item.removed && (
            <span className="font-mono text-submeta text-ink-2 tabular-nums">
              {hasMeasured
                ? t("machines-storage.git_result_freed", { size: bytesBin(item.freed_bytes!) })
                : t("machines-storage.git_result_freed_unmeasured")}
            </span>
          )}
        </div>

        <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-submeta text-ink-3">
          {meta?.path && <span className="truncate font-mono">{meta.path}</span>}
          {item.object_store_presence === "present" && (
            <span>{t("machines-storage.git_result_store_retained")}</span>
          )}
          {item.mirror_action === "cache_deleted" && (
            <span>{t("machines-storage.git_result_mirror_cache_deleted")}</span>
          )}
          {item.mirror_action === "disabled" && (
            <span>{t("machines-storage.git_result_mirror_disabled")}</span>
          )}
          {item.container_removed && (
            <span>
              {hasContainerMeasured
                ? t("machines-storage.git_result_container_removed_freed", {
                    size: bytesBin(item.container_freed_bytes!),
                  })
                : t("machines-storage.git_result_container_removed")}
            </span>
          )}
        </div>

        {item.skip_reason && (
          <p className="mt-1 text-submeta text-orange">
            {formatSkipReason(item.skip_reason)}
          </p>
        )}
      </li>
    );
  };

  return (
    <section
      className="rounded-card bg-surface px-4 py-3.5 shadow-card"
      data-testid="storage-git-section"
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <h3 className="text-sm font-medium text-ink">
            {t("machines-storage.git_section_title")}
          </h3>
          <p className="mt-0.5 text-submeta text-ink-3">
            {t("machines-storage.git_section_hint")}
          </p>
        </div>
        <Button
          tone={activeReport ? "secondary" : "primary"}
          icon={activeReport ? "retry" : "search"}
          disabled={loading || previewBusy || reclaimBusy}
          busy={loading}
          onClick={() => void loadInventory(false)}
          testId="storage-git-scan"
        >
          {activeReport
            ? t("machines-storage.git_refresh")
            : t("machines-storage.git_inspect")}
        </Button>
      </div>

      {error && error.kind === "unsupported" && (
        <p
          className="mt-3 flex items-start gap-2 rounded-control bg-inset px-3 py-2 text-meta text-ink-2"
          data-testid="storage-git-unsupported"
        >
          <Icon name="info" size={14} className="mt-0.5 shrink-0 text-ink-3" />
          <span>{error.text}</span>
        </p>
      )}

      {error && error.kind !== "unsupported" && (
        <p
          role="alert"
          className="mt-3 flex items-start gap-2 rounded-control bg-red-tint px-3 py-2 text-meta text-red"
          data-testid="storage-git-error"
        >
          <Icon name="warning" size={14} className="mt-0.5 shrink-0" />
          <span>{error.text}</span>
        </p>
      )}

      {!activeReport && !loading && !error && (
        <p className="mt-3 text-meta text-ink-3" data-testid="storage-git-idle">
          {machine.online
            ? t("machines-storage.git_idle")
            : t("machines-storage.git_idle_offline")}
        </p>
      )}

      {loading && !activeReport && (
        <div className="py-4">
          <Loading />
        </div>
      )}

      {activeReport && (
        <div className="mt-3.5 space-y-4" data-testid="storage-git-results">
          {activeReport.unavailable && (
            <div
              className="flex items-start gap-2 rounded-control bg-orange-tint px-3 py-2 text-meta text-orange"
              role="status"
              data-testid="storage-git-unavailable"
            >
              <Icon name="warning" size={14} className="mt-0.5 shrink-0" />
              <div>
                <p className="font-medium">
                  {t("machines-storage.git_unavailable_title", {
                    reason: formatSkipReason(activeReport.unavailable),
                  })}
                </p>
                <p className="mt-0.5 text-submeta">
                  {t("machines-storage.git_unavailable_hint")}
                </p>
              </div>
            </div>
          )}

          {activeReport.partial && !activeReport.unavailable && (
            <p
              className="flex items-start gap-2 rounded-control bg-orange-tint px-3 py-2 text-submeta text-orange"
              data-testid="storage-git-partial"
            >
              <Icon name="info" size={13} className="mt-0.5 shrink-0" />
              <span>{t("machines-storage.git_partial_notice")}</span>
            </p>
          )}

          {/* Three separated disk totals so shared object stores are never double-counted */}
          <div
            className="grid grid-cols-1 gap-2 sm:grid-cols-3"
            data-testid="storage-git-summary"
          >
            <div
              className="rounded-control bg-inset px-3 py-2.5 shadow-hairline"
              data-git-summary="checkouts"
            >
              <div className="text-submeta text-ink-3">
                {t("machines-storage.git_summary_checkouts")}
              </div>
              <div className="mt-0.5 font-mono text-sm font-semibold text-ink tabular-nums">
                {bytesBin(activeReport.checkout_bytes)}
              </div>
              <div className="mt-0.5 text-submeta text-ink-3">
                {t("machines-storage.git_summary_checkouts_note", {
                  count: activeReport.managed_worktrees.length,
                })}
              </div>
            </div>

            <div
              className="rounded-control bg-inset px-3 py-2.5 shadow-hairline"
              data-git-summary="stores"
            >
              <div className="text-submeta text-ink-3">
                {t("machines-storage.git_summary_stores")}
              </div>
              <div className="mt-0.5 font-mono text-sm font-semibold text-ink tabular-nums">
                {bytesBin(activeReport.object_store_bytes)}
              </div>
              <div className="mt-0.5 text-submeta text-ink-3">
                {t("machines-storage.git_summary_stores_note", {
                  count: activeReport.workspace_object_stores.length,
                })}
              </div>
            </div>

            <div
              className="rounded-control bg-inset px-3 py-2.5 shadow-hairline"
              data-git-summary="mirrors"
            >
              <div className="text-submeta text-ink-3">
                {t("machines-storage.git_summary_mirrors")}
              </div>
              <div className="mt-0.5 font-mono text-sm font-semibold text-ink tabular-nums">
                {bytesBin(activeReport.mirror_bytes)}
              </div>
              <div className="mt-0.5 text-submeta text-ink-3">
                {t("machines-storage.git_summary_mirrors_note", {
                  count: activeReport.repo_mirrors.length,
                })}
              </div>
            </div>
          </div>

          {/* Group 1: Managed worktrees */}
          <div className="space-y-2" data-testid="storage-git-worktrees">
            <div className="flex items-baseline justify-between gap-2">
              <h4 className="text-label font-medium text-ink-2">
                {t("machines-storage.git_group_worktrees")}
              </h4>
              <span className="text-submeta text-ink-3 tabular-nums">
                {activeReport.managed_worktrees.length}
              </span>
            </div>
            {activeReport.managed_worktrees.length === 0 ? (
              <p className="rounded-control bg-inset px-3 py-2 text-submeta text-ink-3">
                {t("machines-storage.git_group_worktrees_empty")}
              </p>
            ) : (
              <ul className="divide-y divide-line rounded-control bg-inset px-3 py-2 shadow-hairline">
                {activeReport.managed_worktrees.map(renderResourceRow)}
              </ul>
            )}
          </div>

          {/* Group 2: Workspace object stores */}
          <div className="space-y-2" data-testid="storage-git-stores">
            <div className="flex items-baseline justify-between gap-2">
              <h4 className="text-label font-medium text-ink-2">
                {t("machines-storage.git_group_stores")}
              </h4>
              <span className="text-submeta text-ink-3 tabular-nums">
                {activeReport.workspace_object_stores.length}
              </span>
            </div>
            {activeReport.workspace_object_stores.length === 0 ? (
              <p className="rounded-control bg-inset px-3 py-2 text-submeta text-ink-3">
                {t("machines-storage.git_group_stores_empty")}
              </p>
            ) : (
              <ul className="divide-y divide-line rounded-control bg-inset px-3 py-2 shadow-hairline">
                {activeReport.workspace_object_stores.map(renderResourceRow)}
              </ul>
            )}
          </div>

          {/* Group 3: Repository mirrors */}
          <div className="space-y-2" data-testid="storage-git-mirrors">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-baseline gap-2">
                <h4 className="text-label font-medium text-ink-2">
                  {t("machines-storage.git_group_mirrors")}
                </h4>
                <span className="text-submeta text-ink-3 tabular-nums">
                  {activeReport.repo_mirrors.length}
                </span>
              </div>
              {activeReport.repo_mirrors.length > 0 && (
                <MirrorModeSwitch
                  value={mirrorAction}
                  disabled={previewBusy || reclaimBusy}
                  testId="storage-git-mirror-mode"
                  onChange={handleMirrorActionChange}
                />
              )}
            </div>
            {activeReport.repo_mirrors.length > 0 && (
              <p className="text-submeta text-ink-3" data-testid="storage-git-mirror-mode-hint">
                {mirrorAction === "disabled"
                  ? t("machines-storage.git_mirror_mode_disabled_hint")
                  : t("machines-storage.git_mirror_mode_cache_deleted_hint")}
              </p>
            )}
            {activeReport.repo_mirrors.length === 0 ? (
              <p className="rounded-control bg-inset px-3 py-2 text-submeta text-ink-3">
                {t("machines-storage.git_group_mirrors_empty")}
              </p>
            ) : (
              <ul className="divide-y divide-line rounded-control bg-inset px-3 py-2 shadow-hairline">
                {activeReport.repo_mirrors.map(renderResourceRow)}
              </ul>
            )}
          </div>

          {/* Selection action bar */}
          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3">
            <div className="flex flex-wrap items-center gap-2">
              <Button
                tone="secondary"
                icon="trash"
                disabled={selectedReclaimable.length === 0 || previewBusy || reclaimBusy}
                busy={previewBusy && !dialogOpen}
                onClick={openPreviewDialog}
                testId="storage-git-preview"
              >
                {t("machines-storage.git_preview_reclaim")}
              </Button>
              {selectedReclaimable.length > 0 && (
                <span
                  className="text-submeta text-ink-3 tabular-nums"
                  data-testid="storage-git-selected-summary"
                >
                  {t("machines-storage.selected_summary", {
                    count: selectedReclaimable.length,
                    size: formatEstimatedBytes(selectedEstimatedBytes, selectedHasPartial),
                  })}
                </span>
              )}
              {atSelectionLimit && (
                <span
                  className="text-submeta text-orange"
                  data-testid="storage-git-limit-notice"
                >
                  {t("machines-storage.git_selection_limit", {
                    limit: GIT_STORAGE_SELECTION_LIMIT,
                  })}
                </span>
              )}
            </div>

            {reclaimableItems.length > 0 && (
              <div className="flex items-center gap-1.5">
                {selectedReclaimable.length > 0 ? (
                  <Button
                    size="sm"
                    tone="quiet"
                    disabled={previewBusy || reclaimBusy}
                    onClick={clearSelection}
                    testId="storage-git-clear-selection"
                  >
                    {t("machines-storage.git_clear_selection")}
                  </Button>
                ) : (
                  <Button
                    size="sm"
                    tone="quiet"
                    disabled={previewBusy || reclaimBusy}
                    onClick={selectAllReclaimable}
                    testId="storage-git-select-reclaimable"
                  >
                    {t("machines-storage.git_select_reclaimable")}
                  </Button>
                )}
              </div>
            )}
          </div>
        </div>
      )}

      {/* Per-item execution outcome report */}
      {reclaimResult && resultSummary && (
        <div
          className={cx(
            "mt-3.5 space-y-2 rounded-control px-3 py-2.5 text-meta",
            resultSummary.removedCount > 0 ? "bg-green-tint" : "bg-orange-tint",
          )}
          role="status"
          data-testid="storage-git-result"
        >
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            <p className="flex items-center gap-1.5 font-medium text-ink">
              <Icon
                name={resultSummary.removedCount > 0 ? "check" : "info"}
                size={14}
                className={resultSummary.removedCount > 0 ? "text-green" : "text-orange"}
              />
              <span>
                {t("machines-storage.git_result_summary", {
                  removed: resultSummary.removedCount,
                  total: resultSummary.totalCount,
                })}
              </span>
            </p>
            {resultSummary.removedCount > 0 && (
              <span className="text-submeta text-ink-2 tabular-nums">
                {resultSummary.hasAnyMeasured && !resultSummary.hasUnmeasuredRemoved
                  ? t("machines-storage.git_result_total_freed", {
                      size: bytesBin(resultSummary.measuredFreedBytes),
                    })
                  : resultSummary.hasAnyMeasured && resultSummary.hasUnmeasuredRemoved
                    ? t("machines-storage.git_result_total_freed_partial", {
                        size: bytesBin(resultSummary.measuredFreedBytes),
                      })
                    : t("machines-storage.git_result_freed_unmeasured")}
              </span>
            )}
          </div>
          <ul className="space-y-1.5">
            {reclaimResult.report.items.map(renderResultItem)}
          </ul>
        </div>
      )}

      {/* Frozen preview confirmation dialog */}
      <Dialog
        open={dialogOpen}
        width={520}
        onClose={() => {
          if (!reclaimBusy) {
            previewCtrlRef.current?.abort();
            previewCtrlRef.current = null;
            setPreviewBusy(false);
            setDialogOpen(false);
            setPreviewConflict(false);
            setDialogError(null);
          }
        }}
        title={t("machines-storage.git_confirm_title")}
        footer={
          <>
            <Button
              tone="quiet"
              disabled={reclaimBusy}
              onClick={() => {
                previewCtrlRef.current?.abort();
                previewCtrlRef.current = null;
                setPreviewBusy(false);
                setDialogOpen(false);
                setPreviewConflict(false);
                setDialogError(null);
              }}
            >
              {t("common.cancel")}
            </Button>
            {previewConflict && (
              <Button
                tone="secondary"
                icon="retry"
                busy={previewBusy}
                disabled={previewBusy || reclaimBusy}
                onClick={refreshConflictedPreview}
                testId="storage-git-refresh-preview"
              >
                {t("machines-storage.git_refresh_preview")}
              </Button>
            )}
            <Button
              tone="danger"
              busy={reclaimBusy}
              disabled={
                reclaimBusy ||
                previewBusy ||
                previewConflict ||
                !frozenPreview ||
                frozenPreview.readyItems.length === 0
              }
              onClick={() => void executeReclaim()}
              testId="storage-git-confirm"
            >
              {frozenPreview && frozenPreview.readyItems.length > 0
                ? t("machines-storage.git_confirm_action", {
                    count: frozenPreview.readyItems.length,
                    size: formatEstimatedBytes(
                      frozenPreview.estimatedBytes,
                      frozenPreview.hasPartialSize,
                    ),
                  })
                : t("machines-storage.git_confirm_action_empty")}
            </Button>
          </>
        }
      >
        {previewBusy && !frozenPreview && (
          <div className="py-4">
            <Loading label={t("machines-storage.git_preview_loading")} />
          </div>
        )}

        {previewConflict && (
          <div
            role="alert"
            className="mb-3 flex items-start gap-2 rounded-control bg-orange-tint px-3 py-2.5 text-meta text-orange"
            data-testid="storage-git-conflict"
          >
            <Icon name="warning" size={14} className="mt-0.5 shrink-0" />
            <div className="min-w-0 flex-1 space-y-1">
              <p className="font-medium">{t("machines-storage.git_conflict_title")}</p>
              <p className="text-submeta">{t("machines-storage.git_err_preview_changed")}</p>
            </div>
          </div>
        )}

        {dialogError && (
          <p
            role="alert"
            className="mb-3 flex items-start gap-2 rounded-control bg-red-tint px-3 py-2 text-meta text-red"
            data-testid="storage-git-dialog-error"
          >
            <Icon name="warning" size={14} className="mt-0.5 shrink-0" />
            <span>{dialogError.text}</span>
          </p>
        )}

        {frozenPreview && (
          <div className="space-y-3">
            {frozenPreview.readyItems.length > 0 ? (
              <p className="text-meta leading-relaxed text-ink-2">
                {t("machines-storage.git_confirm_body", {
                  machine: machine.name || machine.id,
                  count: frozenPreview.readyItems.length,
                  size: formatEstimatedBytes(
                    frozenPreview.estimatedBytes,
                    frozenPreview.hasPartialSize,
                  ),
                })}
              </p>
            ) : (
              <p className="text-meta leading-relaxed text-ink-2" data-testid="storage-git-preview-none">
                {t("machines-storage.git_preview_none_eligible")}
              </p>
            )}

            {frozenPreview.hasMirrors && (
              <div className="space-y-1.5 rounded-control bg-inset px-3 py-2.5 shadow-hairline">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-submeta font-medium text-ink">
                    {t("machines-storage.git_mirror_mode_label")}
                  </span>
                  <MirrorModeSwitch
                    value={mirrorAction}
                    disabled={previewBusy || reclaimBusy}
                    testId="storage-git-dialog-mirror-mode"
                    onChange={handleMirrorActionChange}
                  />
                </div>
                <p className="text-submeta text-ink-3">
                  {mirrorAction === "disabled"
                    ? t("machines-storage.git_mirror_mode_disabled_hint")
                    : t("machines-storage.git_mirror_mode_cache_deleted_hint")}
                </p>
              </div>
            )}

            {frozenPreview.readyItems.length > 0 && (
              <ul className="space-y-1.5" data-testid="storage-git-preview-list">
                {frozenPreview.readyItems.map((item) => (
                  <li
                    key={item.resource_id}
                    className="rounded-control bg-inset px-2.5 py-2 text-meta shadow-hairline"
                    data-git-preview-item={item.resource_id}
                  >
                    <div className="flex items-baseline justify-between gap-2">
                      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                        <span className="truncate font-medium text-ink">
                          {formatResourceTitle(item)}
                        </span>
                        <Pill size="sm">{formatResourceKindLabel(item.resource_kind)}</Pill>
                        {item.resource_kind === "repo_mirror" && (
                          <Pill tone={frozenPreview.mirrorAction === "disabled" ? "orange" : "accent"} size="sm">
                            {frozenPreview.mirrorAction === "disabled"
                              ? t("machines-storage.git_mirror_mode_disabled")
                              : t("machines-storage.git_mirror_mode_cache_deleted")}
                          </Pill>
                        )}
                      </div>
                      <span className="shrink-0 font-mono text-ink-2 tabular-nums">
                        {formatEstimatedBytes(item.estimated_bytes, item.size_partial)}
                      </span>
                    </div>
                    {item.path && (
                      <div className="mt-0.5 truncate font-mono text-submeta text-ink-3">
                        {item.path}
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            )}

            {frozenPreview.droppedItems.length > 0 && (
              <div className="space-y-1.5" data-testid="storage-git-preview-dropped">
                <p className="text-submeta font-medium text-orange">
                  {t("machines-storage.git_preview_dropped_title", {
                    count: frozenPreview.droppedItems.length,
                  })}
                </p>
                <ul className="space-y-1">
                  {frozenPreview.droppedItems.map((dropped) => (
                    <li
                      key={dropped.resource_id}
                      className="rounded-control bg-orange-tint px-2.5 py-1.5 text-submeta text-orange"
                      data-git-dropped-item={dropped.resource_id}
                    >
                      <div className="font-medium">{dropped.label}</div>
                      <div>{formatSkipReason(dropped.skip_reason)}</div>
                    </li>
                  ))}
                </ul>
              </div>
            )}

            <p className="text-submeta text-ink-3">
              {t("machines-storage.git_confirm_safe_note")}
            </p>
          </div>
        )}
      </Dialog>
    </section>
  );
}
