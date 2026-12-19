// Lazy-loaded Settings v2 Admission Gate subpage (#26889).
// Consumes GET/PUT /api/v1/assistant/admission without duplicating server defaults or policy.
import "./admission.css";
import { useCallback, useEffect, useId, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { credentialOwner, errorText, subscribeCredentialOwner } from "../../lib/api";
import { useStore } from "../../lib/store";
import { Button, IconButton, Loading, Pill, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { Tabs, type TabItem } from "../../ui/Tabs";
import { scrollBehavior } from "../../ui/stream/motion";
import { ConfigurationManager } from "../settings/ConfigurationManager";
import { Group, RowFailed, SettingsHint, settingsInputClass } from "../settings/SettingsParts";
import {
  buildValidatedSettings,
  createWindowDraft,
  emptyMachineDraft,
  fetchAdmissionView,
  formatBytesAsGiB,
  isAdmissionConflictError,
  isOvernightWindow,
  ISO_WEEKDAYS,
  machineHasOverrides,
  MAX_WINDOWS_PER_LEVEL,
  saveAdmissionSettings,
  serializeDraftForCompare,
  settingsToDraft,
  type AdmissionDefaults,
  type AdmissionDraft,
  type AdmissionFieldKey,
  type AdmissionMachineView,
  type AdmissionValidationIssue,
  type AdmissionView,
  type IsoWeekday,
  type MachineDraft,
  type ThresholdDraft,
  type WindowDraft,
} from "./admission-api";

export interface AdmissionSettingsPageProps {
  manager?: string;
}

export function AdmissionSettingsPage({ manager }: AdmissionSettingsPageProps) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  return (
    <ConfigurationManager manager={manager}>
      {(target) => <AdmissionSettingsInner key={`${target}:${owner}`} manager={target} />}
    </ConfigurationManager>
  );
}

function fieldLabel(field: AdmissionFieldKey): string {
  switch (field) {
    case "min_memory_bytes":
      return t("settings-admission.field_memory_gib");
    case "max_claude_procs":
      return t("settings-admission.field_procs");
    case "load_per_core":
      return t("settings-admission.field_load");
    case "max_swap_percent":
      return t("settings-admission.field_swap");
    case "min_free_disk_bytes":
      return t("settings-admission.field_disk_gib");
    case "timezone":
      return t("settings-admission.field_timezone");
    case "start":
      return t("settings-admission.window_start");
    case "end":
      return t("settings-admission.window_end");
  }
}

function issueMessage(issue: AdmissionValidationIssue): string {
  switch (issue.code) {
    case "positive":
      return t("settings-admission.err_positive", { field: fieldLabel(issue.field) });
    case "positive_int":
      return t("settings-admission.err_positive_int", { field: fieldLabel(issue.field) });
    case "swap_range":
      return t("settings-admission.err_swap_range", { field: fieldLabel(issue.field) });
    case "clock_time":
      return t("settings-admission.err_clock_time", { field: fieldLabel(issue.field) });
    case "same_time":
      return t("settings-admission.err_same_time", { value: issue.value });
    case "timezone":
      return t("settings-admission.err_timezone", { field: fieldLabel(issue.field), value: issue.value });
    case "dup_window_name":
      return t("settings-admission.err_dup_window_name", { name: issue.name });
    case "max_windows":
      return t("settings-admission.err_max_windows", { max: issue.max });
    case "overlap":
      return t("settings-admission.err_overlap", { a: issue.a, b: issue.b });
  }
}

function weekdayLabel(day: IsoWeekday): string {
  switch (day) {
    case 1:
      return t("settings-admission.day_1");
    case 2:
      return t("settings-admission.day_2");
    case 3:
      return t("settings-admission.day_3");
    case 4:
      return t("settings-admission.day_4");
    case 5:
      return t("settings-admission.day_5");
    case 6:
      return t("settings-admission.day_6");
    case 7:
      return t("settings-admission.day_7");
  }
}

function timezoneSourceLabel(source?: string): string {
  switch (source) {
    case "window":
      return t("settings-admission.tz_source_window");
    case "machine":
      return t("settings-admission.tz_source_machine");
    case "node":
      return t("settings-admission.tz_source_node");
    case "settings":
      return t("settings-admission.tz_source_settings");
    case "assistant":
      return t("settings-admission.tz_source_assistant");
    case "utc":
      return t("settings-admission.tz_source_utc");
    default:
      return source || t("settings-admission.tz_source_utc");
  }
}

function defaultMemoryForMachine(defaults: AdmissionDefaults, machine?: AdmissionMachineView): number {
  if (machine?.is_hub) return defaults.hub_min_memory_bytes;
  if (machine?.os === "darwin") return defaults.darwin_min_memory_bytes;
  return defaults.min_memory_bytes;
}

function defaultProcsForMachine(defaults: AdmissionDefaults, machine?: AdmissionMachineView): number {
  if (machine?.is_hub) return defaults.hub_max_claude_procs;
  return defaults.max_claude_procs;
}

function suggestNextWindow(existing: readonly WindowDraft[]): WindowDraft {
  if (existing.length === 0) {
    return createWindowDraft({ name: "workday", start: "09:00", end: "18:00" });
  }
  const hasNight = existing.some((w) => isOvernightWindow(w.start, w.end));
  if (!hasNight && existing.length === 1 && existing[0].start === "09:00" && existing[0].end === "18:00") {
    return createWindowDraft({ name: "overnight", start: "18:00", end: "09:00" });
  }
  return createWindowDraft({ name: "", start: "22:00", end: "08:00" });
}

function AdmissionSettingsInner({ manager }: { manager: string }) {
  const readOnly = useStore((s) => s.readOnlySession);
  const [view, setView] = useState<AdmissionView | null>(null);
  const [draft, setDraft] = useState<AdmissionDraft>(() => settingsToDraft(null));
  const [savedSnapshot, setSavedSnapshot] = useState<string>(() => serializeDraftForCompare(settingsToDraft(null)));
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [saving, setSaving] = useState(false);
  const [loadError, setLoadError] = useState("");
  const [saveError, setSaveError] = useState("");
  const [conflict, setConflict] = useState(false);
  const [selectedMachineId, setSelectedMachineId] = useState<string>("");

  const mountedRef = useRef(true);
  const loadGenRef = useRef(0);
  const activeAbortRef = useRef<AbortController | null>(null);
  const machineSectionRef = useRef<HTMLDivElement>(null);
  const tabsId = useId();

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      activeAbortRef.current?.abort();
    };
  }, []);

  const applyView = useCallback((next: AdmissionView) => {
    const nextDraft = settingsToDraft(next.settings);
    setView(next);
    setDraft(nextDraft);
    setSavedSnapshot(serializeDraftForCompare(nextDraft));
    setConflict(false);
    setSaveError("");
    setLoadError("");
    setSelectedMachineId((cur) => {
      const ids = [
        ...next.machines.map((m) => m.id),
        ...Object.keys(nextDraft.machines).filter((id) => !next.machines.some((m) => m.id === id)),
      ];
      if (cur && ids.includes(cur)) return cur;
      return ids[0] ?? "";
    });
  }, []);

  const load = useCallback(
    async (mode: "initial" | "refresh" | "reload") => {
      activeAbortRef.current?.abort();
      const controller = new AbortController();
      activeAbortRef.current = controller;
      const gen = ++loadGenRef.current;

      if (mode === "initial") setLoading(true);
      else setRefreshing(true);
      setLoadError("");

      try {
        const next = await fetchAdmissionView(manager, { signal: controller.signal, dedupe: false });
        if (!mountedRef.current || controller.signal.aborted || gen !== loadGenRef.current) return;
        applyView(next);
      } catch (err) {
        if (!mountedRef.current || controller.signal.aborted || gen !== loadGenRef.current) return;
        setLoadError(errorText(err));
      } finally {
        if (mountedRef.current && gen === loadGenRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [manager, applyView],
  );

  useEffect(() => {
    void load("initial");
  }, [load]);

  const validation = useMemo(() => buildValidatedSettings(view?.settings, draft), [view?.settings, draft]);
  const dirty = useMemo(() => serializeDraftForCompare(draft) !== savedSnapshot, [draft, savedSnapshot]);

  const machineEntries = useMemo(() => {
    const live = view?.machines ?? [];
    const liveMap = new Map<string, AdmissionMachineView>(live.map((m) => [m.id, m]));
    const extraIds = Object.keys(draft.machines).filter((id) => !liveMap.has(id)).sort();
    return [
      ...live.map((m) => ({ id: m.id, label: m.name || m.id, live: m as AdmissionMachineView | undefined })),
      ...extraIds.map((id) => ({ id, label: id, live: undefined })),
    ];
  }, [view?.machines, draft.machines]);

  const activeMachineId = machineEntries.some((m) => m.id === selectedMachineId)
    ? selectedMachineId
    : (machineEntries[0]?.id ?? "");
  const activeMachineMeta = machineEntries.find((m) => m.id === activeMachineId);
  const activeMachineDraft: MachineDraft = activeMachineId
    ? (draft.machines[activeMachineId] ?? emptyMachineDraft())
    : emptyMachineDraft();

  const updateGlobal = useCallback((updater: (cur: MachineDraft) => MachineDraft) => {
    setSaveError("");
    setDraft((prev) => ({ ...prev, global: updater(prev.global) }));
  }, []);

  const updateMachine = useCallback((machineId: string, updater: (cur: MachineDraft) => MachineDraft) => {
    setSaveError("");
    setDraft((prev) => {
      const current = prev.machines[machineId] ?? emptyMachineDraft();
      return {
        ...prev,
        machines: {
          ...prev.machines,
          [machineId]: updater(current),
        },
      };
    });
  }, []);

  const clearMachineOverrides = useCallback((machineId: string) => {
    setSaveError("");
    setDraft((prev) => {
      const nextMachines = { ...prev.machines };
      delete nextMachines[machineId];
      return { ...prev, machines: nextMachines };
    });
  }, []);

  const handleDiscard = () => {
    if (!view || saving) return;
    const reset = settingsToDraft(view.settings);
    setDraft(reset);
    setSavedSnapshot(serializeDraftForCompare(reset));
    setSaveError("");
    setConflict(false);
  };

  const handleSave = async () => {
    if (!view || saving || readOnly || !dirty) return;
    const { settings, issues } = buildValidatedSettings(view.settings, draft);
    if (issues.length > 0) return;

    const gen = ++loadGenRef.current;
    const controller = new AbortController();
    activeAbortRef.current = controller;
    setSaving(true);
    setSaveError("");
    setConflict(false);

    try {
      const updated = await saveAdmissionSettings(manager, view.revision, settings, controller.signal);
      if (!mountedRef.current || controller.signal.aborted || gen !== loadGenRef.current) return;
      applyView(updated);
      toast(t("settings-admission.saved"), "ok");
    } catch (err) {
      if (!mountedRef.current || controller.signal.aborted || gen !== loadGenRef.current) return;
      if (isAdmissionConflictError(err)) {
        setConflict(true);
      } else {
        setSaveError(t("settings-admission.save_failed", { error: errorText(err) }));
      }
    } finally {
      if (mountedRef.current && gen === loadGenRef.current) {
        setSaving(false);
      }
    }
  };

  const handleCustomizeMachine = (machineId: string) => {
    setSelectedMachineId(machineId);
    machineSectionRef.current?.scrollIntoView?.({ behavior: scrollBehavior(), block: "start" });
  };

  if (loading && !view) {
    return (
      <div className="sv2-admission-page px-1 py-4" data-settings-v2-page="automation-admission">
        <Loading />
      </div>
    );
  }

  if (loadError && !view) {
    return (
      <div className="sv2-admission-page" data-settings-v2-page="automation-admission">
        <Group title={t("settings-admission.title")} anchor="admission-error">
          <RowFailed
            text={t("settings-admission.load_failed", { error: loadError })}
            retry={t("settings-admission.refresh")}
            onRetry={() => void load("initial")}
          />
        </Group>
      </div>
    );
  }

  if (!view) return null;

  const globalIssues = validation.issues.filter((i) => i.scope === "global");
  const machineIssues = activeMachineId ? validation.issues.filter((i) => i.scope === activeMachineId) : [];

  const machineTabs: TabItem<string>[] = machineEntries.map((entry) => ({
    id: entry.id,
    label: entry.label,
    testId: `admission-machine-tab-${entry.id}`,
    trailing: machineHasOverrides(draft.machines[entry.id]) ? (
      <Pill tone="green">{t("settings-admission.badge_configured")}</Pill>
    ) : undefined,
  }));

  return (
    <div className="sv2-admission-page" data-settings-v2-page="automation-admission" data-admission-revision={view.revision}>
      <div className="sv2-admission-banner" data-admission-guidance="">
        <Icon name="shield" size={16} className="mt-0.5 shrink-0 text-accent-ink" />
        <p className="min-w-0 flex-1">{t("settings-admission.guidance")}</p>
      </div>

      {readOnly && (
        <div className="sv2-admission-banner" data-admission-readonly="">
          <Icon name="lock" size={15} className="mt-0.5 shrink-0 text-ink-3" />
          <p className="min-w-0 flex-1">{t("settings-admission.readonly_notice")}</p>
        </div>
      )}

      {conflict && (
        <div className="sv2-admission-conflict" role="alert" data-admission-conflict="">
          <div className="sv2-admission-conflict-copy">
            <div className="sv2-admission-conflict-title">
              <Icon name="shieldAlert" size={15} className="sv2-admission-conflict-icon" />
              <span>{t("settings-admission.conflict_title")}</span>
            </div>
            <p className="sv2-admission-conflict-body">{t("settings-admission.conflict_body")}</p>
          </div>
          <Button
            size="sm"
            tone="secondary"
            icon="retry"
            busy={refreshing}
            disabled={refreshing}
            testId="admission-reload-btn"
            onClick={() => void load("reload")}
          >
            {t("settings-admission.reload_latest")}
          </Button>
        </div>
      )}

      {/* 1. Live effective thresholds per computer */}
      <Group
        title={t("settings-admission.section_machines")}
        anchor="admission-machines"
        footer={t("settings-admission.section_machines_footer")}
        right={
          <Button
            size="sm"
            tone="secondary"
            icon="retry"
            busy={refreshing}
            disabled={refreshing || saving}
            testId="admission-refresh-btn"
            onClick={() => void load("refresh")}
          >
            {t("settings-admission.refresh")}
          </Button>
        }
      >
        {view.machines.length === 0 ? (
          <SettingsHint>{t("settings-admission.machines_empty")}</SettingsHint>
        ) : (
          view.machines.map((m) => {
            const hasCustom = machineHasOverrides(draft.machines[m.id]);
            const displayName = m.name || m.id;
            return (
              <div key={m.id} className="sv2-admission-machine" data-admission-machine={m.id}>
                <div className="sv2-admission-machine-head">
                  <div className="sv2-admission-machine-id">
                    <Icon name="machine" size={14} className="shrink-0 text-ink-2" />
                    <span className="sv2-admission-machine-name">{displayName}</span>
                    {m.is_hub && <Pill>{t("settings-admission.badge_hub")}</Pill>}
                    {m.os && <Pill>{m.os}</Pill>}
                    {m.active_window ? (
                      <Pill tone="green" wrap>
                        {t("settings-admission.badge_window", { name: m.active_window })}
                      </Pill>
                    ) : (
                      <Pill>{t("settings-admission.badge_static")}</Pill>
                    )}
                    {hasCustom && <Pill tone="orange">{t("settings-admission.badge_configured")}</Pill>}
                  </div>
                  <Button
                    size="sm"
                    tone="quiet"
                    testId={`admission-customize-${m.id}`}
                    onClick={() => handleCustomizeMachine(m.id)}
                  >
                    {t("settings-admission.customize_machine")}
                  </Button>
                </div>

                <div className="sv2-admission-machine-meta" data-admission-machine-tz={m.id}>
                  <span>{m.timezone || "UTC"}</span>
                  <span>·</span>
                  <span>{timezoneSourceLabel(m.timezone_source)}</span>
                </div>

                <div className="sv2-admission-metrics">
                  <MetricTile
                    label={t("settings-admission.metric_memory")}
                    value={formatBytesAsGiB(m.effective.min_memory_bytes) || t("settings-admission.not_set")}
                  />
                  <MetricTile
                    label={t("settings-admission.metric_procs")}
                    value={String(m.effective.max_claude_procs)}
                  />
                  <MetricTile
                    label={t("settings-admission.metric_load")}
                    value={String(m.effective.load_per_core)}
                  />
                  <MetricTile
                    label={t("settings-admission.metric_swap")}
                    value={`${m.effective.max_swap_percent}%`}
                  />
                  <MetricTile
                    label={t("settings-admission.metric_disk")}
                    value={
                      m.effective.min_free_disk_bytes > 0
                        ? formatBytesAsGiB(m.effective.min_free_disk_bytes)
                        : t("settings-admission.not_set")
                    }
                  />
                </div>
              </div>
            );
          })
        )}
      </Group>

      {/* 2. Global static floor & time windows */}
      <Group
        title={t("settings-admission.section_global")}
        anchor="admission-global"
        footer={t("settings-admission.section_global_footer")}
      >
        <ThresholdFieldsGrid
          scope="global"
          draft={draft.global}
          disabled={readOnly || saving}
          placeholders={{
            minMemoryGiB: t("settings-admission.default_placeholder", {
              value: formatBytesAsGiB(view.defaults.min_memory_bytes),
            }),
            maxProcs: t("settings-admission.default_placeholder", {
              value: String(view.defaults.max_claude_procs),
            }),
            loadPerCore: t("settings-admission.default_placeholder", {
              value: String(view.defaults.load_per_core),
            }),
            maxSwapPercent: t("settings-admission.default_placeholder", {
              value: `${view.defaults.max_swap_percent}%`,
            }),
            minFreeDiskGiB: t("settings-admission.default_none_placeholder"),
          }}
          issues={globalIssues.filter((i) => !i.windowId)}
          onChange={(patch) => updateGlobal((cur) => ({ ...cur, ...patch }))}
          timezone={{
            value: draft.global.timezone,
            placeholder: t("settings-admission.field_timezone_placeholder"),
            hint: t("settings-admission.field_timezone_hint"),
            onChange: (timezone) => updateGlobal((cur) => ({ ...cur, timezone })),
          }}
        />
        <WindowListEditor
          scope="global"
          windows={draft.global.windows}
          disabled={readOnly || saving}
          issues={globalIssues}
          onChange={(windows) => updateGlobal((cur) => ({ ...cur, windows }))}
        />
      </Group>

      {/* 3. Per-computer overrides */}
      <div ref={machineSectionRef}>
        <Group
          title={t("settings-admission.section_machines_override")}
          anchor="admission-per-machine"
          footer={t("settings-admission.section_machines_override_footer")}
        >
          {machineEntries.length === 0 ? (
            <SettingsHint>{t("settings-admission.machine_override_empty")}</SettingsHint>
          ) : (
            <>
              <div className="sv2-admission-tabs-bar">
                <Tabs
                  label={t("settings-admission.machine_tabs_label")}
                  idBase={tabsId}
                  value={activeMachineId}
                  onChange={setSelectedMachineId}
                  items={machineTabs}
                  end={
                    machineHasOverrides(activeMachineDraft) ? (
                      <Button
                        size="sm"
                        tone="quiet"
                        disabled={readOnly || saving}
                        testId="admission-clear-machine-btn"
                        onClick={() => clearMachineOverrides(activeMachineId)}
                      >
                        {t("settings-admission.clear_machine_overrides")}
                      </Button>
                    ) : undefined
                  }
                />
              </div>

              <ThresholdFieldsGrid
                scope={`machine-${activeMachineId}`}
                draft={activeMachineDraft}
                disabled={readOnly || saving}
                placeholders={{
                  minMemoryGiB: t("settings-admission.default_placeholder", {
                    value: formatBytesAsGiB(defaultMemoryForMachine(view.defaults, activeMachineMeta?.live)),
                  }),
                  maxProcs: t("settings-admission.default_placeholder", {
                    value: String(defaultProcsForMachine(view.defaults, activeMachineMeta?.live)),
                  }),
                  loadPerCore: t("settings-admission.default_placeholder", {
                    value: String(view.defaults.load_per_core),
                  }),
                  maxSwapPercent: t("settings-admission.default_placeholder", {
                    value: `${view.defaults.max_swap_percent}%`,
                  }),
                  minFreeDiskGiB: t("settings-admission.inherit_placeholder"),
                }}
                issues={machineIssues.filter((i) => !i.windowId)}
                onChange={(patch) => updateMachine(activeMachineId, (cur) => ({ ...cur, ...patch }))}
                timezone={{
                  value: activeMachineDraft.timezone,
                  placeholder: t("settings-admission.inherit_tz_placeholder"),
                  hint: t("settings-admission.machine_tz_hint"),
                  onChange: (timezone) => updateMachine(activeMachineId, (cur) => ({ ...cur, timezone })),
                }}
              />

              <WindowListEditor
                scope={`machine-${activeMachineId}`}
                windows={activeMachineDraft.windows}
                disabled={readOnly || saving}
                issues={machineIssues}
                onChange={(windows) => updateMachine(activeMachineId, (cur) => ({ ...cur, windows }))}
              />
            </>
          )}
        </Group>
      </div>

      {saveError && <SettingsHint alert>{saveError}</SettingsHint>}
      {loadError && view && <SettingsHint alert>{t("settings-admission.load_failed", { error: loadError })}</SettingsHint>}

      {/* Save / discard footer */}
      <div className="sv2-admission-savebar" data-admission-savebar="">
        <div className="sv2-admission-savebar-status">
          {validation.issues.length > 0 ? (
            <Pill tone="orange" wrap>
              {t("settings-admission.status_errors", { count: validation.issues.length })}
            </Pill>
          ) : dirty ? (
            <Pill tone="orange">{t("settings-admission.status_dirty")}</Pill>
          ) : (
            <Pill>{t("settings-admission.status_clean", { rev: view.revision })}</Pill>
          )}
        </div>
        <div className="sv2-admission-savebar-actions">
          <Button
            size="sm"
            tone="secondary"
            disabled={!dirty || saving}
            testId="admission-discard-btn"
            onClick={handleDiscard}
          >
            {t("settings-admission.discard")}
          </Button>
          <Button
            size="sm"
            tone="primary"
            busy={saving}
            disabled={!dirty || saving || readOnly || validation.issues.length > 0}
            testId="admission-save-btn"
            onClick={() => void handleSave()}
          >
            {t("settings-admission.save")}
          </Button>
        </div>
      </div>
    </div>
  );
}

function MetricTile({ label, value }: { label: string; value: string }) {
  return (
    <div className="sv2-admission-metric">
      <div className="sv2-admission-metric-label">{label}</div>
      <div className="sv2-admission-metric-value">{value}</div>
    </div>
  );
}

function ThresholdFieldsGrid({
  scope,
  draft,
  placeholders,
  disabled,
  issues,
  onChange,
  timezone,
}: {
  scope: string;
  draft: ThresholdDraft;
  placeholders: ThresholdDraft;
  disabled: boolean;
  issues: AdmissionValidationIssue[];
  onChange: (patch: Partial<ThresholdDraft>) => void;
  timezone: {
    value: string;
    placeholder: string;
    hint: string;
    onChange: (tz: string) => void;
  };
}) {
  const issueFor = (field: AdmissionFieldKey) =>
    issues.find((i) => "field" in i && i.field === field);

  const memErr = issueFor("min_memory_bytes");
  const procsErr = issueFor("max_claude_procs");
  const loadErr = issueFor("load_per_core");
  const swapErr = issueFor("max_swap_percent");
  const diskErr = issueFor("min_free_disk_bytes");
  const tzErr = issueFor("timezone");

  return (
    <div className="sv2-admission-form-grid" data-admission-thresholds={scope}>
      <label className="sv2-admission-field">
        <span className="sv2-admission-field-label">{t("settings-admission.field_memory_gib")}</span>
        <input
          type="text"
          inputMode="decimal"
          value={draft.minMemoryGiB}
          placeholder={placeholders.minMemoryGiB}
          disabled={disabled}
          aria-invalid={Boolean(memErr) || undefined}
          data-admission-input={`${scope}-min-memory`}
          className={`${settingsInputClass} tabular-nums`}
          onChange={(e) => onChange({ minMemoryGiB: e.target.value })}
        />
        {memErr && (
          <span className="sv2-admission-field-error" role="alert">
            {issueMessage(memErr)}
          </span>
        )}
      </label>

      <label className="sv2-admission-field">
        <span className="sv2-admission-field-label">{t("settings-admission.field_procs")}</span>
        <input
          type="text"
          inputMode="numeric"
          value={draft.maxProcs}
          placeholder={placeholders.maxProcs}
          disabled={disabled}
          aria-invalid={Boolean(procsErr) || undefined}
          data-admission-input={`${scope}-max-procs`}
          className={`${settingsInputClass} tabular-nums`}
          onChange={(e) => onChange({ maxProcs: e.target.value })}
        />
        {procsErr && (
          <span className="sv2-admission-field-error" role="alert">
            {issueMessage(procsErr)}
          </span>
        )}
      </label>

      <label className="sv2-admission-field">
        <span className="sv2-admission-field-label">{t("settings-admission.field_load")}</span>
        <input
          type="text"
          inputMode="decimal"
          value={draft.loadPerCore}
          placeholder={placeholders.loadPerCore}
          disabled={disabled}
          aria-invalid={Boolean(loadErr) || undefined}
          data-admission-input={`${scope}-load-per-core`}
          className={`${settingsInputClass} tabular-nums`}
          onChange={(e) => onChange({ loadPerCore: e.target.value })}
        />
        {loadErr && (
          <span className="sv2-admission-field-error" role="alert">
            {issueMessage(loadErr)}
          </span>
        )}
      </label>

      <label className="sv2-admission-field">
        <span className="sv2-admission-field-label">{t("settings-admission.field_swap")}</span>
        <input
          type="text"
          inputMode="decimal"
          value={draft.maxSwapPercent}
          placeholder={placeholders.maxSwapPercent}
          disabled={disabled}
          aria-invalid={Boolean(swapErr) || undefined}
          data-admission-input={`${scope}-max-swap`}
          className={`${settingsInputClass} tabular-nums`}
          onChange={(e) => onChange({ maxSwapPercent: e.target.value })}
        />
        {swapErr && (
          <span className="sv2-admission-field-error" role="alert">
            {issueMessage(swapErr)}
          </span>
        )}
      </label>

      <label className="sv2-admission-field">
        <span className="sv2-admission-field-label">{t("settings-admission.field_disk_gib")}</span>
        <input
          type="text"
          inputMode="decimal"
          value={draft.minFreeDiskGiB}
          placeholder={placeholders.minFreeDiskGiB}
          disabled={disabled}
          aria-invalid={Boolean(diskErr) || undefined}
          data-admission-input={`${scope}-min-disk`}
          className={`${settingsInputClass} tabular-nums`}
          onChange={(e) => onChange({ minFreeDiskGiB: e.target.value })}
        />
        {diskErr && (
          <span className="sv2-admission-field-error" role="alert">
            {issueMessage(diskErr)}
          </span>
        )}
      </label>

      <label className="sv2-admission-field">
        <span className="sv2-admission-field-label">{t("settings-admission.field_timezone")}</span>
        <input
          type="text"
          value={timezone.value}
          placeholder={timezone.placeholder}
          disabled={disabled}
          aria-invalid={Boolean(tzErr) || undefined}
          data-admission-input={`${scope}-timezone`}
          className={settingsInputClass}
          onChange={(e) => timezone.onChange(e.target.value)}
        />
        {tzErr ? (
          <span className="sv2-admission-field-error" role="alert">
            {issueMessage(tzErr)}
          </span>
        ) : (
          <span className="sv2-admission-field-hint">{timezone.hint}</span>
        )}
      </label>
    </div>
  );
}

function WindowListEditor({
  scope,
  windows,
  disabled,
  issues,
  onChange,
}: {
  scope: string;
  windows: WindowDraft[];
  disabled: boolean;
  issues: AdmissionValidationIssue[];
  onChange: (next: WindowDraft[]) => void;
}) {
  const levelIssues = issues.filter((i) => !i.windowId && i.code === "max_windows");

  const addWindow = () => {
    if (disabled || windows.length >= MAX_WINDOWS_PER_LEVEL) return;
    onChange([...windows, suggestNextWindow(windows)]);
  };

  const updateWindow = (id: string, patch: Partial<WindowDraft>) => {
    onChange(windows.map((w) => (w.id === id ? { ...w, ...patch } : w)));
  };

  const removeWindow = (id: string) => {
    onChange(windows.filter((w) => w.id !== id));
  };

  const toggleDay = (w: WindowDraft, day: IsoWeekday) => {
    const exists = w.days.includes(day);
    const nextDays = exists ? w.days.filter((d) => d !== day) : [...w.days, day].sort((a, b) => a - b);
    updateWindow(w.id, { days: nextDays });
  };

  return (
    <div className="sv2-admission-windows-wrap" data-admission-windows={scope}>
      <div className="sv2-admission-windows-head">
        <div>
          <div className="sv2-admission-windows-title">{t("settings-admission.windows_heading")}</div>
          <p className="sv2-admission-field-hint">{t("settings-admission.windows_hint")}</p>
        </div>
        <Button
          size="sm"
          tone="secondary"
          icon="plus"
          disabled={disabled || windows.length >= MAX_WINDOWS_PER_LEVEL}
          testId={`admission-add-window-${scope}`}
          onClick={addWindow}
        >
          {t("settings-admission.add_window")}
        </Button>
      </div>

      {levelIssues.map((issue, idx) => (
        <p key={idx} className="sv2-admission-field-error" role="alert">
          {issueMessage(issue)}
        </p>
      ))}

      {windows.length === 0 ? (
        <p className="sv2-admission-field-hint">{t("settings-admission.windows_empty")}</p>
      ) : (
        windows.map((w, idx) => {
          const wIssues = issues.filter((i) => i.windowId === w.id);
          const overnight = isOvernightWindow(w.start.trim(), w.end.trim());

          return (
            <div
              key={w.id}
              className="sv2-admission-window-card"
              data-admission-window={`${scope}-${idx}`}
              data-invalid={wIssues.length > 0 ? "true" : undefined}
            >
              <div className="sv2-admission-window-top">
                <label className="sv2-admission-field sv2-admission-window-name">
                  <span className="sv2-admission-field-label">{t("settings-admission.window_name")}</span>
                  <input
                    type="text"
                    value={w.name}
                    placeholder={t("settings-admission.window_name_placeholder")}
                    disabled={disabled}
                    data-admission-window-field={`${scope}-${idx}-name`}
                    className={settingsInputClass}
                    onChange={(e) => updateWindow(w.id, { name: e.target.value })}
                  />
                </label>

                <label className="sv2-admission-field sv2-admission-window-time">
                  <span className="sv2-admission-field-label">{t("settings-admission.window_start")}</span>
                  <input
                    type="text"
                    inputMode="numeric"
                    maxLength={5}
                    value={w.start}
                    placeholder="09:00"
                    disabled={disabled}
                    data-admission-window-field={`${scope}-${idx}-start`}
                    className={`${settingsInputClass} tabular-nums`}
                    onChange={(e) => updateWindow(w.id, { start: e.target.value })}
                  />
                </label>

                <label className="sv2-admission-field sv2-admission-window-time">
                  <span className="sv2-admission-field-label">{t("settings-admission.window_end")}</span>
                  <input
                    type="text"
                    inputMode="numeric"
                    maxLength={5}
                    value={w.end}
                    placeholder="18:00"
                    disabled={disabled}
                    data-admission-window-field={`${scope}-${idx}-end`}
                    className={`${settingsInputClass} tabular-nums`}
                    onChange={(e) => updateWindow(w.id, { end: e.target.value })}
                  />
                </label>

                <div className="sv2-admission-window-actions">
                  {overnight && (
                    <Pill tone="green" wrap>
                      <span data-admission-overnight="">{t("settings-admission.window_overnight_badge")}</span>
                    </Pill>
                  )}
                  <IconButton
                    icon="x"
                    label={t("settings-admission.remove_window")}
                    disabled={disabled}
                    onClick={() => removeWindow(w.id)}
                  />
                </div>
              </div>

              <div className="sv2-admission-field">
                <span className="sv2-admission-field-label">{t("settings-admission.window_days")}</span>
                <div className="sv2-admission-days" role="group" aria-label={t("settings-admission.window_days")}>
                  {ISO_WEEKDAYS.map((day) => {
                    const selected = w.days.includes(day);
                    return (
                      <button
                        key={day}
                        type="button"
                        aria-pressed={selected}
                        disabled={disabled}
                        data-admission-day={`${scope}-${idx}-${day}`}
                        className="sv2-admission-day-btn touch-hit"
                        onClick={() => toggleDay(w, day)}
                      >
                        {weekdayLabel(day)}
                      </button>
                    );
                  })}
                </div>
                <span className="sv2-admission-field-hint">{t("settings-admission.window_days_hint")}</span>
              </div>

              <label className="sv2-admission-field">
                <span className="sv2-admission-field-label">{t("settings-admission.window_timezone")}</span>
                <input
                  type="text"
                  value={w.timezone}
                  placeholder={t("settings-admission.inherit_tz_placeholder")}
                  disabled={disabled}
                  data-admission-window-field={`${scope}-${idx}-timezone`}
                  className={settingsInputClass}
                  onChange={(e) => updateWindow(w.id, { timezone: e.target.value })}
                />
              </label>

              <p className="sv2-admission-field-hint">{t("settings-admission.window_limits_hint")}</p>

              <div className="sv2-admission-window-limits">
                <label className="sv2-admission-field">
                  <span className="sv2-admission-field-label">{t("settings-admission.field_memory_gib")}</span>
                  <input
                    type="text"
                    inputMode="decimal"
                    value={w.minMemoryGiB}
                    placeholder={t("settings-admission.inherit_placeholder")}
                    disabled={disabled}
                    data-admission-window-field={`${scope}-${idx}-min-memory`}
                    className={`${settingsInputClass} tabular-nums`}
                    onChange={(e) => updateWindow(w.id, { minMemoryGiB: e.target.value })}
                  />
                </label>

                <label className="sv2-admission-field">
                  <span className="sv2-admission-field-label">{t("settings-admission.field_procs")}</span>
                  <input
                    type="text"
                    inputMode="numeric"
                    value={w.maxProcs}
                    placeholder={t("settings-admission.inherit_placeholder")}
                    disabled={disabled}
                    data-admission-window-field={`${scope}-${idx}-max-procs`}
                    className={`${settingsInputClass} tabular-nums`}
                    onChange={(e) => updateWindow(w.id, { maxProcs: e.target.value })}
                  />
                </label>

                <label className="sv2-admission-field">
                  <span className="sv2-admission-field-label">{t("settings-admission.field_load")}</span>
                  <input
                    type="text"
                    inputMode="decimal"
                    value={w.loadPerCore}
                    placeholder={t("settings-admission.inherit_placeholder")}
                    disabled={disabled}
                    data-admission-window-field={`${scope}-${idx}-load-per-core`}
                    className={`${settingsInputClass} tabular-nums`}
                    onChange={(e) => updateWindow(w.id, { loadPerCore: e.target.value })}
                  />
                </label>

                <label className="sv2-admission-field">
                  <span className="sv2-admission-field-label">{t("settings-admission.field_swap")}</span>
                  <input
                    type="text"
                    inputMode="decimal"
                    value={w.maxSwapPercent}
                    placeholder={t("settings-admission.inherit_placeholder")}
                    disabled={disabled}
                    data-admission-window-field={`${scope}-${idx}-max-swap`}
                    className={`${settingsInputClass} tabular-nums`}
                    onChange={(e) => updateWindow(w.id, { maxSwapPercent: e.target.value })}
                  />
                </label>

                <label className="sv2-admission-field">
                  <span className="sv2-admission-field-label">{t("settings-admission.field_disk_gib")}</span>
                  <input
                    type="text"
                    inputMode="decimal"
                    value={w.minFreeDiskGiB}
                    placeholder={t("settings-admission.inherit_placeholder")}
                    disabled={disabled}
                    data-admission-window-field={`${scope}-${idx}-min-disk`}
                    className={`${settingsInputClass} tabular-nums`}
                    onChange={(e) => updateWindow(w.id, { minFreeDiskGiB: e.target.value })}
                  />
                </label>
              </div>

              {wIssues.length > 0 && (
                <div className="flex flex-col gap-1" role="alert" data-admission-window-errors={`${scope}-${idx}`}>
                  {wIssues.map((issue, errIdx) => (
                    <span key={errIdx} className="sv2-admission-field-error">
                      {issueMessage(issue)}
                    </span>
                  ))}
                </div>
              )}
            </div>
          );
        })
      )}

      {windows.length >= MAX_WINDOWS_PER_LEVEL && (
        <p className="sv2-admission-field-hint">
          {t("settings-admission.windows_limit", { max: MAX_WINDOWS_PER_LEVEL })}
        </p>
      )}
    </div>
  );
}
