// Multi-assistant scope switcher bar for assistant-scoped Settings v2 categories (#23352, #23508).
// Hidden automatically in single-assistant mode to keep everyday UI uncluttered.
// In multi-assistant mode, provides an explicit opt-in portable settings copy
// dialog wired to #23400 (POST /api/v1/assistant/settings/copy/preview and /copy via X-Persona-Manager).
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, ApiError, errorText } from "../../lib/api";
import { chooseManager, MANAGER_HEADER, useShownManager } from "../../lib/manager-choice";
import { multiManager, statusLine, useRoster, type Manager } from "../../lib/managers";
import { AssistantAvatar } from "../../ui/AssistantAvatar";
import { Button, Dialog, Loading, Pill, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { onSegmentKey } from "../../ui/Segmented";

export const PORTABLE_COPY_KEYS = [
  "main_tasks_quiet",
  "supervised_tasks_quiet_unread",
  "main_background_folded",
  "recent_task_chats",
  "idle_auto_compact",
] as const;

export type PortableCopyKey = (typeof PORTABLE_COPY_KEYS)[number];
export type SettingsCopyStatus = "ok" | "offline" | "conflict" | "denied" | "unknown";

export interface SettingsCopyValue {
  key: PortableCopyKey;
  value: boolean;
}

export interface SettingsCopyTargetResult {
  manager: string;
  status: SettingsCopyStatus;
  revision?: string;
  changed_keys?: PortableCopyKey[];
}

export interface SettingsCopyResult {
  source: string;
  source_revision: string;
  source_values: SettingsCopyValue[];
  targets: SettingsCopyTargetResult[];
}

const SETTINGS_COPY_MAX_TARGETS = 16;

const PORTABLE_KEY_LABEL: Record<PortableCopyKey, string> = {
  main_tasks_quiet: "settings-v2.copy_key_main_tasks_quiet",
  supervised_tasks_quiet_unread: "settings-v2.copy_key_supervised_tasks_quiet_unread",
  main_background_folded: "settings-v2.copy_key_main_background_folded",
  recent_task_chats: "settings-v2.copy_key_recent_task_chats",
  idle_auto_compact: "settings-v2.copy_key_idle_auto_compact",
};

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === "AbortError";
}

function normalizeStatus(status: string): SettingsCopyStatus {
  if (status === "ok" || status === "offline" || status === "conflict" || status === "denied") return status;
  return "unknown";
}

function keyLabel(key: PortableCopyKey): string {
  return t(PORTABLE_KEY_LABEL[key]);
}

function isCopyUnavailable(err: unknown): boolean {
  return err instanceof ApiError && (err.status === 404 || err.code === "settings_v2_disabled");
}

function copyErrorMessage(err: unknown): string {
  if (isCopyUnavailable(err)) return t("settings-v2.copy_unavailable");
  if (err instanceof ApiError && err.status === 409) return t("settings-v2.copy_source_conflict");
  return errorText(err);
}

export function AssistantScopeBar({ assistantScoped }: { assistantScoped?: boolean }) {
  const roster = useRoster();
  const currentId = useShownManager();
  const [copyOpen, setCopyOpen] = useState(false);

  if (!assistantScoped || !roster || !multiManager(roster)) return null;

  const current = roster.managers.find((m) => m.id === currentId) ?? roster.managers[0];
  if (!current) return null;

  const others = roster.managers.filter((m) => m.id !== current.id);

  return (
    <>
      <div data-settings-scope-bar="" className="sv2-scope-bar">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="sv2-scope-label">{t("settings-v2.scope_configuring")}</span>
          {/* whose settings these are: an assistant picked in a radio group (#24539: not a tab bar) */}
          <div className="flex flex-wrap items-center gap-1" role="radiogroup" aria-label={t("settings-nav.switch_label")}>
            {roster.managers.map((m, i) => {
              const active = m.id === current.id;
              const st = statusLine(m);
              return (
                <button
                  key={m.id}
                  type="button"
                  role="radio"
                  aria-checked={active}
                  tabIndex={active ? 0 : -1}
                  onClick={() => chooseManager(m.id === roster.default ? null : m.id)}
                  onKeyDown={(e) => onSegmentKey(e, i, roster.managers.length, (j) => {
                    const next = roster.managers[j]!;
                    chooseManager(next.id === roster.default ? null : next.id);
                  })}
                  className="sv2-scope-pill"
                >
                  <AssistantAvatar
                    id={m.id}
                    name={m.name}
                    isDefault={m.id === roster.default}
                    size={16}
                    status={st.tone}
                    ring="ring-inset"
                  />
                  <span className="sv2-scope-name truncate">{m.name}</span>
                  {!m.online && <span className="sv2-scope-offline">{t("settings-v2.scope_offline")}</span>}
                </button>
              );
            })}
          </div>
        </div>
        {others.length > 0 && (
          <Button
            size="sm"
            tone="secondary"
            icon="copy"
            testId="settings-copy-open"
            onClick={() => setCopyOpen(true)}
          >
            {t("settings-v2.copy_to_others")}
          </Button>
        )}
      </div>

      {copyOpen && others.length > 0 && (
        <SettingsCopyDialog
          key={current.id}
          source={current}
          targets={others.slice(0, SETTINGS_COPY_MAX_TARGETS)}
          truncatedTargets={Math.max(0, others.length - SETTINGS_COPY_MAX_TARGETS)}
          defaultManagerId={roster.default}
          onClose={() => setCopyOpen(false)}
        />
      )}
    </>
  );
}

function SettingsCopyDialog({
  source,
  targets,
  truncatedTargets,
  defaultManagerId,
  onClose,
}: {
  source: Manager;
  targets: readonly Manager[];
  truncatedTargets: number;
  defaultManagerId?: string;
  onClose: () => void;
}) {
  const [selectedKeys, setSelectedKeys] = useState<PortableCopyKey[]>(() => [...PORTABLE_COPY_KEYS]);
  const [selectedTargets, setSelectedTargets] = useState<string[]>([]);
  const [preview, setPreview] = useState<SettingsCopyResult | null>(null);
  const [sourceValues, setSourceValues] = useState<Partial<Record<PortableCopyKey, boolean>>>({});
  const [previewLoading, setPreviewLoading] = useState(true);
  const [previewError, setPreviewError] = useState("");
  const [applying, setApplying] = useState(false);
  const [applyError, setApplyError] = useState("");
  const [needsRefresh, setNeedsRefresh] = useState(false);
  const [receipts, setReceipts] = useState<SettingsCopyTargetResult[] | null>(null);

  const previewSeqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);
  const initializedTargetsRef = useRef(false);

  const targetIdsKey = targets.map((m) => m.id).join(",");
  const targetNameById = useMemo(
    () => new Map<string, string>(targets.map((m) => [m.id, m.name])),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [targetIdsKey],
  );

  const runPreview = useCallback(
    async (keys: PortableCopyKey[], resetTargetSelection: boolean) => {
      abortRef.current?.abort();
      const seq = ++previewSeqRef.current;
      if (keys.length === 0 || targets.length === 0) {
        setPreview(null);
        setPreviewLoading(false);
        setPreviewError("");
        return;
      }

      const controller = new AbortController();
      abortRef.current = controller;

      setPreviewLoading(true);
      setPreviewError("");
      setApplyError("");
      setNeedsRefresh(false);

      try {
        const res = await api<SettingsCopyResult>("/assistant/settings/copy/preview", {
          method: "POST",
          headers: { [MANAGER_HEADER]: source.id },
          json: {
            keys,
            targets: targets.map((m) => ({ manager: m.id })),
          },
          signal: controller.signal,
        });
        if (previewSeqRef.current !== seq) return;
        setPreview(res);
        setSourceValues((prev) => {
          const next = { ...prev };
          for (const item of res.source_values ?? []) {
            next[item.key] = item.value;
          }
          return next;
        });
        if (resetTargetSelection || !initializedTargetsRef.current) {
          initializedTargetsRef.current = true;
          const withChanges = (res.targets ?? [])
            .filter((item) => normalizeStatus(item.status) === "ok" && (item.changed_keys?.length ?? 0) > 0)
            .map((item) => item.manager);
          setSelectedTargets(withChanges);
        }
      } catch (err) {
        if (isAbortError(err) || previewSeqRef.current !== seq) return;
        setPreview(null);
        if (isCopyUnavailable(err)) setSourceValues({});
        setPreviewError(copyErrorMessage(err));
      } finally {
        if (previewSeqRef.current === seq) setPreviewLoading(false);
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [source.id, targetIdsKey],
  );

  useEffect(() => {
    void runPreview(selectedKeys, false);
    return () => {
      abortRef.current?.abort();
    };
    // Initial preview on mount; subsequent updates trigger via toggleKey / refresh.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [runPreview]);

  const previewByTarget = useMemo(() => {
    const map = new Map<string, SettingsCopyTargetResult>();
    for (const item of preview?.targets ?? []) {
      map.set(item.manager, item);
    }
    return map;
  }, [preview]);

  const diffCountByKey = useMemo(() => {
    const counts = new Map<PortableCopyKey, number>();
    for (const item of preview?.targets ?? []) {
      if (normalizeStatus(item.status) !== "ok") continue;
      for (const k of item.changed_keys ?? []) {
        counts.set(k, (counts.get(k) ?? 0) + 1);
      }
    }
    return counts;
  }, [preview]);

  const toggleKey = (key: PortableCopyKey) => {
    const next = selectedKeys.includes(key)
      ? selectedKeys.filter((k) => k !== key)
      : PORTABLE_COPY_KEYS.filter((k) => k === key || selectedKeys.includes(k));
    setSelectedKeys(next);
    setReceipts(null);
    setApplyError("");
    void runPreview(next, false);
  };

  const toggleTarget = (id: string) => {
    setSelectedTargets((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
    setReceipts(null);
    setApplyError("");
  };

  const runApply = async () => {
    if (!preview || previewLoading || applying || selectedKeys.length === 0 || selectedTargets.length === 0) return;
    setApplying(true);
    setApplyError("");
    setReceipts(null);
    setNeedsRefresh(false);

    try {
      const requestTargets = selectedTargets.map((id) => {
        const rev = previewByTarget.get(id)?.revision;
        return rev ? { manager: id, revision: rev } : { manager: id };
      });
      const res = await api<SettingsCopyResult>("/assistant/settings/copy", {
        method: "POST",
        headers: { [MANAGER_HEADER]: source.id },
        json: {
          keys: selectedKeys,
          source_revision: preview.source_revision,
          targets: requestTargets,
        },
      });
      const results = (res.targets ?? []).map((item) => ({
        ...item,
        status: normalizeStatus(item.status),
      }));
      setReceipts(results);
      const hasConflict = results.some((r) => r.status === "conflict" || r.status === "unknown");
      setNeedsRefresh(hasConflict);
      const okCount = results.filter((r) => r.status === "ok").length;
      toast(
        t("settings-v2.copy_toast_done", { ok: okCount, total: results.length }),
        okCount > 0 ? "ok" : "info",
      );
    } catch (err) {
      if (isCopyUnavailable(err)) {
        ++previewSeqRef.current;
        abortRef.current?.abort();
        setPreview(null);
        setSourceValues({});
        setPreviewLoading(false);
        setPreviewError(copyErrorMessage(err));
      } else {
        setApplyError(copyErrorMessage(err));
        if (err instanceof ApiError && err.status === 409) setNeedsRefresh(true);
      }
    } finally {
      setApplying(false);
    }
  };

  const canApply =
    !previewLoading &&
    !applying &&
    preview !== null &&
    selectedKeys.length > 0 &&
    selectedTargets.length > 0;

  return (
    <Dialog
      open
      onClose={onClose}
      width={540}
      title={t("settings-v2.copy_dialog_title", { source: source.name })}
      footer={
        <>
          {needsRefresh && (
            <Button
              tone="secondary"
              size="sm"
              icon="retry"
              testId="settings-copy-refresh"
              disabled={previewLoading || applying}
              onClick={() => {
                setReceipts(null);
                void runPreview(selectedKeys, false);
              }}
            >
              {t("settings-v2.copy_refresh_preview")}
            </Button>
          )}
          <Button tone="quiet" onClick={onClose}>
            {t("settings-v2.copy_close")}
          </Button>
          <Button
            tone="primary"
            testId="settings-copy-apply"
            busy={applying}
            disabled={!canApply}
            onClick={() => void runApply()}
          >
            {t("settings-v2.copy_apply")}
          </Button>
        </>
      }
    >
      <div className="space-y-4 text-meta" data-settings-copy-dialog="">
        {previewError ? (
          <div className="sv2-copy-alert" role="alert" data-settings-copy-error="">
            <div className="flex items-start justify-between gap-3">
              <span className="min-w-0 flex-1">{previewError}</span>
              <Button
                size="sm"
                tone="secondary"
                icon="retry"
                onClick={() => void runPreview(selectedKeys, true)}
              >
                {t("settings-hubsettings.retry")}
              </Button>
            </div>
          </div>
        ) : null}

        <div>
          <div className="sv2-copy-section-head">
            <span>{t("settings-v2.copy_step_keys")}</span>
            {previewLoading && <span className="text-submeta text-ink-3">{t("settings-v2.copy_previewing")}</span>}
          </div>
          <div className="sv2-copy-list" data-settings-copy-keys="">
            {PORTABLE_COPY_KEYS.map((key) => {
              const checked = selectedKeys.includes(key);
              const val = sourceValues[key];
              const diffCount = checked ? (diffCountByKey.get(key) ?? 0) : 0;
              return (
                <label key={key} className="sv2-copy-item" data-settings-copy-key={key}>
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={applying}
                    onChange={() => toggleKey(key)}
                    className="sv2-copy-check"
                  />
                  <span className="min-w-0 flex-1 text-ink">{keyLabel(key)}</span>
                  <div className="flex shrink-0 items-center gap-1.5">
                    {typeof val === "boolean" && (
                      <Pill tone={val ? "accent" : undefined}>
                        {t(val ? "settings-v2.copy_value_on" : "settings-v2.copy_value_off")}
                      </Pill>
                    )}
                    {checked && preview && !previewLoading && (
                      <span className="text-submeta text-ink-3">
                        {diffCount > 0
                          ? t("settings-v2.copy_key_diff_count", { count: diffCount })
                          : t("settings-v2.copy_key_all_match")}
                      </span>
                    )}
                  </div>
                </label>
              );
            })}
          </div>
        </div>

        <div>
          <div className="sv2-copy-section-head">
            <span>{t("settings-v2.copy_step_targets")}</span>
            {truncatedTargets > 0 && (
              <span className="text-submeta text-ink-3">
                {t("settings-v2.copy_targets_limit", { max: SETTINGS_COPY_MAX_TARGETS })}
              </span>
            )}
          </div>
          {previewLoading && !preview && !previewError ? (
            <div className="sv2-copy-loading">
              <Loading />
            </div>
          ) : (
            <div className="sv2-copy-list" data-settings-copy-targets="">
              {targets.map((m) => {
                const checked = selectedTargets.includes(m.id);
                const info = previewByTarget.get(m.id);
                const status = info ? normalizeStatus(info.status) : m.online ? undefined : "offline";
                const changed = info?.changed_keys ?? [];
                const st = statusLine(m);
                return (
                  <label key={m.id} className="sv2-copy-item" data-settings-copy-target={m.id}>
                    <input
                      type="checkbox"
                      checked={checked}
                      disabled={applying}
                      onChange={() => toggleTarget(m.id)}
                      className="sv2-copy-check"
                    />
                    <AssistantAvatar
                      id={m.id}
                      name={m.name}
                      isDefault={m.id === defaultManagerId}
                      size={18}
                      status={st.tone}
                      ring="ring-inset"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="truncate font-medium text-ink">{m.name}</div>
                      {status === "ok" && changed.length > 0 && (
                        <div className="truncate text-submeta text-ink-3">
                          {changed.map((k) => keyLabel(k)).join(" · ")}
                        </div>
                      )}
                    </div>
                    <PreviewTargetBadge status={status} changedCount={changed.length} />
                  </label>
                );
              })}
            </div>
          )}
        </div>

        {applyError && (
          <div className="sv2-copy-alert" role="alert" data-settings-copy-apply-error="">
            {applyError}
          </div>
        )}

        {receipts && (
          <div data-settings-copy-receipts="">
            <div className="sv2-copy-section-head">
              <span>{t("settings-v2.copy_receipts_title")}</span>
            </div>
            <div className="sv2-copy-list">
              {receipts.map((r) => (
                <CopyReceiptRow
                  key={r.manager}
                  result={r}
                  name={targetNameById.get(r.manager) ?? r.manager}
                />
              ))}
            </div>
          </div>
        )}

        <p className="flex items-start gap-1.5 text-submeta leading-snug text-ink-3">
          <Icon name="shield" size={13} className="mt-0.5 shrink-0" />
          <span>{t("settings-v2.copy_isolation_note")}</span>
        </p>
      </div>
    </Dialog>
  );
}

function PreviewTargetBadge({
  status,
  changedCount,
}: {
  status: SettingsCopyStatus | undefined;
  changedCount: number;
}) {
  if (!status) return null;
  if (status === "ok") {
    return changedCount > 0 ? (
      <Pill tone="accent">{t("settings-v2.copy_preview_changes", { count: changedCount })}</Pill>
    ) : (
      <Pill tone="green">{t("settings-v2.copy_preview_match")}</Pill>
    );
  }
  if (status === "offline") return <Pill tone="orange">{t("settings-v2.copy_status_offline")}</Pill>;
  if (status === "conflict") return <Pill tone="orange">{t("settings-v2.copy_status_conflict")}</Pill>;
  if (status === "denied") return <Pill tone="red">{t("settings-v2.copy_status_denied")}</Pill>;
  return <Pill tone="orange">{t("settings-v2.copy_status_unknown")}</Pill>;
}

function CopyReceiptRow({ result, name }: { result: SettingsCopyTargetResult; name: string }) {
  const status = normalizeStatus(result.status);
  const changed = result.changed_keys ?? [];

  let badge: string;
  let tone: "green" | "orange" | "red";
  if (status === "ok") {
    tone = "green";
    badge =
      changed.length > 0
        ? t("settings-v2.copy_receipt_ok", { count: changed.length })
        : t("settings-v2.copy_receipt_unchanged");
  } else if (status === "offline") {
    tone = "orange";
    badge = t("settings-v2.copy_receipt_offline");
  } else if (status === "conflict") {
    tone = "orange";
    badge = t("settings-v2.copy_receipt_conflict");
  } else if (status === "denied") {
    tone = "red";
    badge = t("settings-v2.copy_receipt_denied");
  } else {
    tone = "orange";
    badge = t("settings-v2.copy_receipt_unknown");
  }

  return (
    <div className="sv2-copy-receipt" data-settings-copy-receipt={result.manager} data-status={status}>
      <Icon
        name={status === "ok" ? "check" : "warning"}
        size={14}
        className={status === "ok" ? "shrink-0 text-green" : status === "denied" ? "shrink-0 text-red" : "shrink-0 text-orange"}
      />
      <div className="min-w-0 flex-1">
        <div className="truncate font-medium text-ink">{name}</div>
        {status === "ok" && changed.length > 0 && (
          <div className="truncate text-submeta text-ink-3">{changed.map((k) => keyLabel(k)).join(" · ")}</div>
        )}
      </div>
      <Pill tone={tone}>{badge}</Pill>
    </div>
  );
}
