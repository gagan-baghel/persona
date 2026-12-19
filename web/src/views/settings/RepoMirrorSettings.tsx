import { useState } from "react";
import { t } from "../../i18n";
import { bytes, when, whenExact } from "../../lib/format";
import { isMeaningfulTime } from "../../lib/times";
import type { Machine } from "../../lib/types";
import { Button, cx, Dialog, Pill } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { Group, Row, settingsFieldClass } from "./SettingsParts";
import {
  buildMirrorMachineEntries,
  DEFAULT_MIRROR_SYNC_INTERVAL_MINUTES,
  deriveMirrorStatus,
  effectiveMirrorDiskBytes,
  effectiveMirrorSyncTime,
  formatDefaultRef,
  isPresetMirrorInterval,
  isValidMirrorInterval,
  MAX_MIRROR_SYNC_INTERVAL_MINUTES,
  MIN_MIRROR_SYNC_INTERVAL_MINUTES,
  MIRROR_SYNC_INTERVAL_PRESETS,
  mirrorModeOf,
  normalizeMirrorInterval,
  PER_MACHINE_MIRROR_MODES,
  REPO_MIRROR_DEFAULT_MODES,
  shortCommitOID,
  type MirrorMachineEntry,
  type PerMachineMirrorMode,
  type RepoMirrorDefaultMode,
  type RepoMirrorDefaultPolicy,
  type RepoMirrorLiveInfo,
  type RepoMirrorRecord,
} from "./repo-mirrors";

const CUSTOM_INTERVAL_SENTINEL = "__custom__";

/** Localized human-readable label for a sync interval in minutes (preset or custom 15–1440). */
export function formatMirrorIntervalLabel(minutes: number, markDefault = false): string {
  switch (minutes) {
    case 15:
      return t("settings-repositories.mirror_interval_15m");
    case 30:
      return t(
        markDefault
          ? "settings-repositories.mirror_interval_30m_default"
          : "settings-repositories.mirror_interval_30m",
      );
    case 60:
      return t("settings-repositories.mirror_interval_1h");
    case 360:
      return t("settings-repositories.mirror_interval_6h");
    case 1440:
      return t("settings-repositories.mirror_interval_24h");
    default:
      if (minutes % 60 === 0) {
        return t("settings-repositories.mirror_interval_custom_hours", { count: minutes / 60 });
      }
      return t("settings-repositories.mirror_interval_custom_minutes", { count: minutes });
  }
}

/**
 * Reusable interval picker supporting standard presets (15m / 30m / 1h / 6h / 24h),
 * preserving any custom 15–1440 minute value from the server, and allowing custom entry.
 */
function MirrorIntervalPicker({
  value,
  disabled,
  markDefault = false,
  ariaLabel,
  dataAttr,
  onChange,
}: {
  value: number;
  disabled?: boolean;
  markDefault?: boolean;
  ariaLabel: string;
  dataAttr?: Record<string, string>;
  onChange: (minutes: number) => void;
}) {
  const current = normalizeMirrorInterval(value);
  const isCustomSaved = !isPresetMirrorInterval(current);
  const [editingCustom, setEditingCustom] = useState(false);
  const [draft, setDraft] = useState(String(current));
  const parsed = Number(draft.trim());
  const validDraft = draft.trim() !== "" && isValidMirrorInterval(parsed);

  const commitCustom = () => {
    if (!validDraft) return;
    setEditingCustom(false);
    if (parsed !== current) onChange(parsed);
  };

  if (editingCustom) {
    return (
      <div className="flex flex-wrap items-center gap-1.5" {...dataAttr}>
        <input
          type="number"
          inputMode="numeric"
          min={MIN_MIRROR_SYNC_INTERVAL_MINUTES}
          max={MAX_MIRROR_SYNC_INTERVAL_MINUTES}
          step={1}
          aria-label={t("settings-repositories.mirror_interval_custom_input")}
          value={draft}
          disabled={disabled}
          className={cx(settingsFieldClass, "w-24 text-right tabular-nums")}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              commitCustom();
            } else if (e.key === "Escape") {
              e.preventDefault();
              setEditingCustom(false);
              setDraft(String(current));
            }
          }}
        />
        <span className="text-xs text-ink-3">{t("settings-repositories.mirror_interval_minutes_unit")}</span>
        <Button size="sm" tone="secondary" disabled={disabled || !validDraft} onClick={commitCustom}>
          {t("common.save")}
        </Button>
        <Button
          size="sm"
          tone="quiet"
          disabled={disabled}
          onClick={() => {
            setEditingCustom(false);
            setDraft(String(current));
          }}
        >
          {t("common.cancel")}
        </Button>
      </div>
    );
  }

  return (
    <select
      aria-label={ariaLabel}
      value={String(current)}
      disabled={disabled}
      className={cx(settingsFieldClass, "w-full sm:w-auto")}
      {...dataAttr}
      onChange={(e) => {
        if (e.target.value === CUSTOM_INTERVAL_SENTINEL) {
          setDraft(String(current));
          setEditingCustom(true);
          return;
        }
        const next = Number(e.target.value);
        if (isValidMirrorInterval(next) && next !== current) onChange(next);
      }}
    >
      {isCustomSaved && (
        <option value={String(current)}>{formatMirrorIntervalLabel(current, false)}</option>
      )}
      {MIRROR_SYNC_INTERVAL_PRESETS.map((preset) => (
        <option key={preset} value={String(preset)}>
          {formatMirrorIntervalLabel(preset, markDefault && preset === DEFAULT_MIRROR_SYNC_INTERVAL_MINUTES)}
        </option>
      ))}
      <option value={CUSTOM_INTERVAL_SENTINEL}>
        {t("settings-repositories.mirror_interval_custom_option")}
      </option>
    </select>
  );
}

/** Shared rows for the Manager-level default repository mirror policy. */
export function RepoMirrorDefaultsRows({
  policy,
  busy,
  error,
  onChangeMode,
  onChangeInterval,
  onRetry,
}: {
  policy: RepoMirrorDefaultPolicy | null;
  busy: boolean;
  error: string;
  onChangeMode: (mode: RepoMirrorDefaultMode) => void;
  onChangeInterval: (minutes: number) => void;
  onRetry: () => void;
}) {
  if (error && !policy) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3" data-mirror-defaults-error="">
        <p role="alert" className="min-w-0 flex-1 text-xs text-red">{error}</p>
        <Button size="sm" tone="secondary" icon="retry" onClick={onRetry}>
          {t("settings-repositories.retry")}
        </Button>
      </div>
    );
  }

  if (!policy) return null;

  return (
    <>
      <Row
        anchor="repository-mirror-default-mode"
        label={t("settings-repositories.mirror_defaults_mode")}
        hint={t("settings-repositories.mirror_defaults_mode_hint")}
        wrapHint
        stackOnNarrow
      >
        <select
          aria-label={t("settings-repositories.mirror_defaults_mode")}
          data-mirror-default-mode=""
          value={policy.mode}
          disabled={busy}
          className={cx(settingsFieldClass, "w-full sm:w-auto")}
          onChange={(e) => onChangeMode(e.target.value as RepoMirrorDefaultMode)}
        >
          {REPO_MIRROR_DEFAULT_MODES.map((mode) => (
            <option key={mode} value={mode}>
              {t(`settings-repositories.mirror_defaults_mode_${mode}`)}
            </option>
          ))}
        </select>
      </Row>
      {policy.mode === "auto_sync" && (
        <Row
          anchor="repository-mirror-default-interval"
          label={t("settings-repositories.mirror_defaults_interval")}
          hint={t("settings-repositories.mirror_defaults_interval_hint")}
          wrapHint
          stackOnNarrow
        >
          <MirrorIntervalPicker
            value={policy.sync_interval_minutes}
            disabled={busy}
            markDefault
            ariaLabel={t("settings-repositories.mirror_defaults_interval")}
            dataAttr={{ "data-mirror-default-interval": "" }}
            onChange={onChangeInterval}
          />
        </Row>
      )}
    </>
  );
}

/** Standalone compact Group for Settings v2 (`defaultExpanded` mode). */
export function RepoMirrorDefaultsGroup({
  policy,
  busy,
  error,
  onChangeMode,
  onChangeInterval,
  onRetry,
}: {
  policy: RepoMirrorDefaultPolicy | null;
  busy: boolean;
  error: string;
  onChangeMode: (mode: RepoMirrorDefaultMode) => void;
  onChangeInterval: (minutes: number) => void;
  onRetry: () => void;
}) {
  if (!policy && !error) return null;
  return (
    <Group
      anchor="repository-mirror-defaults"
      title={t("settings-repositories.mirror_defaults_title")}
      footer={t("settings-repositories.mirror_defaults_scope_note")}
    >
      <RepoMirrorDefaultsRows
        policy={policy}
        busy={busy}
        error={error}
        onChangeMode={onChangeMode}
        onChangeInterval={onChangeInterval}
        onRetry={onRetry}
      />
    </Group>
  );
}

export type MirrorDeleteKind = "cache" | "disable" | "force";

export interface MirrorDeleteRequest {
  repoId: string;
  repoName: string;
  machineId: string;
  machineName: string;
  kind: MirrorDeleteKind;
}

/** Summary + expandable per-computer local mirror panel inside a bound repository card. */
export function RepoMirrorSection({
  repoId,
  repoName,
  records,
  liveByMachine,
  machines,
  manager,
  defaultManager,
  defaultPolicy,
  open,
  busyKeys,
  refreshingRepo,
  onToggle,
  onRefreshLiveAll,
  onRefreshLiveOne,
  onChangeMode,
  onChangeInterval,
  onSync,
  onRequestDelete,
}: {
  repoId: string;
  repoName: string;
  records: readonly RepoMirrorRecord[];
  liveByMachine: Readonly<Record<string, RepoMirrorLiveInfo | undefined>>;
  machines: readonly Machine[];
  manager: string;
  defaultManager: string;
  defaultPolicy: RepoMirrorDefaultPolicy | null;
  open: boolean;
  busyKeys: Readonly<Record<string, string | undefined>>;
  refreshingRepo: boolean;
  onToggle: () => void;
  onRefreshLiveAll: (entries: readonly MirrorMachineEntry[]) => void;
  onRefreshLiveOne: (machineId: string) => void;
  onChangeMode: (machineId: string, mode: PerMachineMirrorMode, intervalMinutes: number) => void;
  onChangeInterval: (machineId: string, intervalMinutes: number) => void;
  onSync: (machineId: string, record: RepoMirrorRecord | undefined) => void;
  onRequestDelete: (req: MirrorDeleteRequest) => void;
}) {
  const entries = buildMirrorMachineEntries(machines, records, manager, defaultManager);

  const summary = entries.reduce(
    (acc, entry) => {
      const live = liveByMachine[entry.id];
      const syncing = busyKeys[`${repoId}:${entry.id}`] === "sync";
      const status = deriveMirrorStatus({
        record: entry.record,
        live,
        online: entry.online,
        syncing,
      });
      if (status.kind === "synced") acc.synced++;
      else if (status.kind === "error") acc.failed++;
      else if (status.kind === "disabled") acc.disabled++;
      else if (entry.record?.enabled) acc.configured++;
      const disk = effectiveMirrorDiskBytes(entry.record, live);
      if (disk && disk > 0) acc.diskBytes += disk;
      return acc;
    },
    { synced: 0, failed: 0, disabled: 0, configured: 0, diskBytes: 0 },
  );

  const hasOnlineMachines = entries.some((entry) => entry.online);
  const defaultModeWord = defaultPolicy
    ? t(`settings-repositories.mirror_defaults_mode_short_${defaultPolicy.mode}`)
    : "";

  return (
    <div className="pt-1.5" data-repo-mirrors-section={repoId}>
      <button
        type="button"
        aria-expanded={open}
        data-repo-mirrors-toggle={repoId}
        onClick={onToggle}
        className="touch-hit flex w-full flex-wrap items-center gap-2 rounded-control px-1.5 py-1 text-left text-xs text-ink-2 transition-colors hover:bg-hover hover:text-ink"
      >
        <Icon
          name="chevron"
          size={10}
          stroke={2.2}
          className="shrink-0 text-ink-3 transition-transform duration-150"
          style={{ transform: open ? "none" : "rotate(-90deg)" }}
        />
        <span className="font-medium text-ink-2">{t("settings-repositories.mirrors_heading")}</span>
        <span className="flex flex-wrap items-center gap-1.5">
          {summary.failed > 0 && (
            <Pill tone="red" data-mirror-summary-failed="">
              {t("settings-repositories.mirrors_summary_failed", { count: summary.failed })}
            </Pill>
          )}
          {summary.synced > 0 && (
            <Pill tone="green" data-mirror-summary-synced="">
              {t("settings-repositories.mirrors_summary_synced", { count: summary.synced })}
            </Pill>
          )}
          {summary.configured > 0 && (
            <Pill data-mirror-summary-configured="">
              {t("settings-repositories.mirrors_summary_configured", { count: summary.configured })}
            </Pill>
          )}
          {summary.disabled > 0 && summary.synced === 0 && summary.failed === 0 && summary.configured === 0 && (
            <Pill data-mirror-summary-disabled="">
              {t("settings-repositories.mirrors_summary_disabled", { count: summary.disabled })}
            </Pill>
          )}
          {summary.diskBytes > 0 && (
            <span className="tabular-nums text-ink-3">{bytes(summary.diskBytes)}</span>
          )}
          {records.length === 0 && (
            <span className="text-ink-3">{t("settings-repositories.mirrors_summary_default")}</span>
          )}
        </span>
      </button>

      {open && (
        <div
          data-repo-mirrors-panel={repoId}
          className="mt-2 space-y-2.5 rounded-card bg-inset p-3 shadow-hairline"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="min-w-0 flex-1 text-xs leading-relaxed text-ink-3">
              {t("settings-repositories.mirrors_panel_hint")}
            </p>
            <Button
              size="sm"
              tone="quiet"
              icon="retry"
              busy={refreshingRepo}
              disabled={!hasOnlineMachines || refreshingRepo}
              data-repo-mirrors-refresh={repoId}
              onClick={() => onRefreshLiveAll(entries)}
            >
              {t("settings-repositories.mirrors_refresh_live")}
            </Button>
          </div>

          {entries.length === 0 ? (
            <p className="text-xs text-ink-3">{t("settings-repositories.mirrors_no_machines")}</p>
          ) : (
            <div className="space-y-2">
              {entries.map((entry) => {
                const key = `${repoId}:${entry.id}`;
                const machineBusy = busyKeys[key];
                const syncing = machineBusy === "sync";
                const refreshingOne = machineBusy === "live";
                const live = liveByMachine[entry.id];
                const record = entry.record;
                const mode = mirrorModeOf(record);
                const status = deriveMirrorStatus({
                  record,
                  live,
                  online: entry.online,
                  syncing,
                });
                const diskBytes = effectiveMirrorDiskBytes(record, live);
                const lastSyncedAt = effectiveMirrorSyncTime(record, live);
                const branch = formatDefaultRef(live?.default_ref || record?.last_default_ref);
                const oid = shortCommitOID(live?.head_commit || record?.last_head_commit);
                const interval = normalizeMirrorInterval(
                  record?.sync_interval_minutes || defaultPolicy?.sync_interval_minutes,
                );
                const hasCacheOrRecord = Boolean(record) || Boolean(live?.exists);
                const isPrewarm = !record || !record.enabled || (!lastSyncedAt && !live?.exists);

                return (
                  <div
                    key={entry.id}
                    data-mirror-machine={entry.id}
                    className="space-y-2 rounded-control bg-surface px-3 py-2.5 shadow-hairline"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                        <span className="truncate text-meta font-medium text-ink">{entry.name}</span>
                        <Pill tone={status.tone} data-mirror-status={status.kind}>
                          {t(`settings-repositories.mirror_status_${status.kind}`)}
                        </Pill>
                        {status.alsoOffline && (
                          <Pill data-mirror-offline-badge="">
                            {t("settings-repositories.mirror_status_offline")}
                          </Pill>
                        )}
                      </div>
                      {entry.online && (
                        <Button
                          size="sm"
                          tone="quiet"
                          icon="retry"
                          busy={refreshingOne}
                          disabled={Boolean(machineBusy)}
                          data-mirror-live-btn={entry.id}
                          onClick={() => onRefreshLiveOne(entry.id)}
                        >
                          {t("settings-repositories.mirror_check_live")}
                        </Button>
                      )}
                    </div>

                    <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-ink-3 tabular-nums">
                      <span>
                        {t("settings-repositories.mirror_meta_disk", {
                          value: diskBytes !== undefined ? bytes(diskBytes) : "—",
                        })}
                      </span>
                      <span title={lastSyncedAt ? whenExact(lastSyncedAt) : undefined}>
                        {lastSyncedAt
                          ? t("settings-repositories.mirror_meta_synced", { time: when(lastSyncedAt) })
                          : t("settings-repositories.mirror_meta_never_synced")}
                      </span>
                      {(branch || oid) && (
                        <span className="font-mono text-ink-2" data-mirror-ref="">
                          {[branch, oid].filter(Boolean).join(" · ")}
                        </span>
                      )}
                      {record?.enabled && record.auto_sync && isMeaningfulTime(record.next_sync_at) && (
                        <span title={whenExact(record.next_sync_at)}>
                          {t("settings-repositories.mirror_meta_interval", {
                            interval: formatMirrorIntervalLabel(interval),
                          })}
                        </span>
                      )}
                    </div>

                    {status.errorText && (
                      <p role="alert" data-mirror-error="" className="break-words text-xs text-red">
                        {status.errorText}
                      </p>
                    )}

                    <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <select
                          aria-label={t("settings-repositories.mirror_mode_aria", { machine: entry.name })}
                          data-mirror-mode={entry.id}
                          value={mode}
                          disabled={Boolean(machineBusy)}
                          className={cx(settingsFieldClass, "w-full sm:w-auto")}
                          onChange={(e) => {
                            const next = e.target.value;
                            if (next === "unconfigured") return;
                            onChangeMode(entry.id, next as PerMachineMirrorMode, interval);
                          }}
                        >
                          {mode === "unconfigured" && (
                            <option value="unconfigured">
                              {defaultModeWord
                                ? t("settings-repositories.mirror_mode_unconfigured_with_default", {
                                    policy: defaultModeWord,
                                  })
                                : t("settings-repositories.mirror_mode_unconfigured")}
                            </option>
                          )}
                          {PER_MACHINE_MIRROR_MODES.map((choice) => (
                            <option key={choice} value={choice}>
                              {t(`settings-repositories.mirror_mode_${choice}`)}
                            </option>
                          ))}
                        </select>

                        {mode === "auto_sync" && (
                          <MirrorIntervalPicker
                            value={interval}
                            disabled={Boolean(machineBusy)}
                            ariaLabel={t("settings-repositories.mirror_interval_aria", { machine: entry.name })}
                            dataAttr={{ "data-mirror-interval": entry.id }}
                            onChange={(minutes) => onChangeInterval(entry.id, minutes)}
                          />
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5">
                        <Button
                          size="sm"
                          tone="secondary"
                          busy={syncing}
                          disabled={!entry.online || Boolean(machineBusy)}
                          data-mirror-sync={entry.id}
                          onClick={() => onSync(entry.id, record)}
                        >
                          {t(
                            isPrewarm
                              ? "settings-repositories.mirror_action_prewarm"
                              : "settings-repositories.mirror_action_sync_now",
                          )}
                        </Button>

                        {hasCacheOrRecord && entry.online && (
                          <>
                            <Button
                              size="sm"
                              tone="quiet"
                              disabled={Boolean(machineBusy)}
                              data-mirror-clear={entry.id}
                              onClick={() =>
                                onRequestDelete({
                                  repoId,
                                  repoName,
                                  machineId: entry.id,
                                  machineName: entry.name,
                                  kind: "cache",
                                })
                              }
                            >
                              {t("settings-repositories.mirror_action_clear_cache")}
                            </Button>
                            {(!record || record.enabled || live?.exists) && (
                              <Button
                                size="sm"
                                tone="quiet"
                                disabled={Boolean(machineBusy)}
                                data-mirror-disable={entry.id}
                                onClick={() =>
                                  onRequestDelete({
                                    repoId,
                                    repoName,
                                    machineId: entry.id,
                                    machineName: entry.name,
                                    kind: "disable",
                                  })
                                }
                              >
                                {t("settings-repositories.mirror_action_free_disable")}
                              </Button>
                            )}
                          </>
                        )}

                        {record && !entry.online && (
                          <Button
                            size="sm"
                            tone="quiet"
                            disabled={Boolean(machineBusy)}
                            data-mirror-forget={entry.id}
                            onClick={() =>
                              onRequestDelete({
                                repoId,
                                repoName,
                                machineId: entry.id,
                                machineName: entry.name,
                                kind: "force",
                              })
                            }
                          >
                            {t("settings-repositories.mirror_action_forget_offline")}
                          </Button>
                        )}
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

/** Confirmation dialog for mirror cache removal, disablement, or offline record removal. */
export function RepoMirrorDeleteDialog({
  request,
  busy,
  error,
  onClose,
  onConfirm,
}: {
  request: MirrorDeleteRequest | null;
  busy: boolean;
  error: string;
  onClose: () => void;
  onConfirm: () => void;
}) {
  const kind = request?.kind ?? "cache";
  const titleKey =
    kind === "disable"
      ? "settings-repositories.mirror_delete_disable_title"
      : kind === "force"
        ? "settings-repositories.mirror_delete_forget_title"
        : "settings-repositories.mirror_delete_cache_title";
  const bodyKey =
    kind === "disable"
      ? "settings-repositories.mirror_delete_disable_hint"
      : kind === "force"
        ? "settings-repositories.mirror_delete_forget_hint"
        : "settings-repositories.mirror_delete_cache_hint";
  const confirmKey =
    kind === "disable"
      ? "settings-repositories.mirror_action_free_disable"
      : kind === "force"
        ? "settings-repositories.mirror_delete_forget_confirm"
        : "settings-repositories.mirror_action_clear_cache";

  return (
    <Dialog
      open={Boolean(request)}
      onClose={() => {
        if (!busy) onClose();
      }}
      title={t(titleKey)}
      footer={
        <>
          <Button disabled={busy} onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button tone="danger" busy={busy} disabled={busy} onClick={onConfirm}>
            {t(confirmKey)}
          </Button>
        </>
      }
    >
      {request && (
        <div className="space-y-2.5">
          <p className="text-meta font-medium text-ink">
            {request.repoName} · {request.machineName}
          </p>
          <p className="text-meta leading-relaxed text-ink-2">
            {t(bodyKey, { machine: request.machineName })}
          </p>
          {error && (
            <p role="alert" className="text-xs text-red">
              {error}
            </p>
          )}
        </div>
      )}
    </Dialog>
  );
}
