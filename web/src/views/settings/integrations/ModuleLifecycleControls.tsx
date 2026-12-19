// Built-in module lifecycle controls, read-only feature contributions, and per-browser
// display preference toggle for the unified Integration Detail view (#28451 PR 3).
// Lives strictly inside the lazy Settings › Integrations boundary (0 B first-screen cost).
import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from "react";
import { moduleById, type ModuleDescriptor } from "../../../core/module-host";
import { moduleSwitchedOff, subscribeModuleSwitches } from "../../../core/module-switch";
import { setModuleSwitchedOff } from "../../../core/module-switch-write";
import { t } from "../../../i18n";
import { ApiError, errorText } from "../../../lib/api";
import type { CapabilityContribution, CapabilityModuleLifecycle } from "../../../lib/capabilities-catalog-wire";
import { loadRoster, managerOf, useRoster } from "../../../lib/managers";
import { useManagerModules } from "../../../lib/settings/use-manager-modules";
import { Button, cx, Pill, Spinner, toast } from "../../../ui/atoms";
import { Icon, type IconName } from "../../../ui/icons";
import { Row, SettingsHint, Switch } from "../SettingsParts";
import type { IntegrationDetailModel } from "./detailModel";
import { DisclosureRow } from "./primitives";

export interface EffectiveModuleLifecycle {
  moduleId: string;
  enabled: boolean;
  loaded: boolean;
  compiled: boolean;
  hotReload: boolean;
  restartRequired: boolean;
  reason?: string;
}

interface PendingLifecycleOverride {
  manager: string;
  base: CapabilityModuleLifecycle;
  enabled: boolean;
  loaded: boolean;
  restartRequired: boolean;
}

export interface DetailModuleLifecycleController {
  lifecycle: EffectiveModuleLifecycle | null;
  saving: boolean;
  saveError: string;
  conflictNotice: string;
  restartPhase: ReturnType<typeof useManagerModules>["restartPhase"];
  restartError: string | null;
  isRestarting: boolean;
  assistantName: string;
  toggle: (nextOn: boolean) => Promise<void>;
  restart: () => Promise<void>;
  clearRestartError: () => void;
}

/**
 * Manages built-in module switching (`PUT /api/v1/assistant/modules`) and assistant restart
 * for a detail view whose target resource carries `module_lifecycle`.
 * Never initiates background GETs when `model.moduleLifecycle` is absent.
 */
export function useDetailModuleLifecycle(
  manager: string,
  model?: IntegrationDetailModel,
): DetailModuleLifecycleController {
  const serverLifecycle = model?.moduleLifecycle;
  const roster = useRoster();
  const assistantName = managerOf(roster, manager)?.name || manager;

  const {
    savingModule,
    restartPhase,
    restartError,
    isRestarting,
    latestView,
    setEnabled,
    restart: runRestart,
    clearRestartError,
  } = useManagerModules(manager, undefined, { autoLoad: false });

  const [override, setOverride] = useState<PendingLifecycleOverride | null>(null);
  const [saveError, setSaveError] = useState("");
  const [conflictNotice, setConflictNotice] = useState("");
  const prevRestartPhase = useRef(restartPhase);
  const prevManager = useRef(manager);

  useEffect(() => {
    if (prevManager.current !== manager) {
      prevManager.current = manager;
      setOverride(null);
      setSaveError("");
      setConflictNotice("");
    }
  }, [manager]);

  useEffect(() => {
    const prev = prevRestartPhase.current;
    prevRestartPhase.current = restartPhase;
    if (prev !== "restarted" && restartPhase === "restarted") {
      setOverride(null);
      model?.refresh();
      void loadRoster();
    }
  }, [restartPhase, model]);

  const activeOverride = override && serverLifecycle && override.manager === manager && override.base === serverLifecycle
    ? override
    : null;

  const moduleId = serverLifecycle?.module_id ?? "";
  const saving = Boolean(moduleId && savingModule === moduleId);

  const lifecycle: EffectiveModuleLifecycle | null = serverLifecycle
    ? {
        moduleId: serverLifecycle.module_id,
        compiled: serverLifecycle.compiled,
        hotReload: serverLifecycle.hot_reload,
        enabled: activeOverride ? activeOverride.enabled : serverLifecycle.enabled,
        loaded: activeOverride ? activeOverride.loaded : serverLifecycle.loaded,
        // Never report restart_required for uncompiled modules.
        restartRequired: serverLifecycle.compiled
          ? (activeOverride ? activeOverride.restartRequired : serverLifecycle.restart_required)
          : false,
        reason: serverLifecycle.reason,
      }
    : null;

  const toggle = useCallback(async (nextOn: boolean) => {
    if (!serverLifecycle || !serverLifecycle.compiled || saving || isRestarting) return;
    const id = serverLifecycle.module_id;
    setSaveError("");
    setConflictNotice("");
    setOverride({
      manager,
      base: serverLifecycle,
      enabled: nextOn,
      loaded: serverLifecycle.loaded,
      restartRequired: serverLifecycle.compiled && !serverLifecycle.hot_reload && nextOn !== serverLifecycle.loaded,
    });
    try {
      const ok = await setEnabled(id, nextOn);
      if (!ok) {
        setOverride(null);
        return;
      }
      const receipt = latestView();
      const loadedNow = receipt ? receipt.loaded.includes(id) : (serverLifecycle.hot_reload ? nextOn : serverLifecycle.loaded);
      const needsRestart = serverLifecycle.compiled && !serverLifecycle.hot_reload && nextOn !== loadedNow &&
        (receipt?.restart_required ?? true);
      setOverride({
        manager,
        base: serverLifecycle,
        enabled: nextOn,
        loaded: loadedNow,
        restartRequired: needsRestart,
      });
      if (!needsRestart && loadedNow === nextOn) {
        toast(t(nextOn ? "settings-integrations.module_hot_enabled" : "settings-integrations.module_hot_disabled"), "ok");
      }
      model?.refresh();
      void loadRoster();
    } catch (error) {
      setOverride(null);
      if (error instanceof ApiError && error.status === 409) {
        setConflictNotice(t("settings-features.manager_modules_conflict_refreshed"));
        model?.refresh();
      } else {
        const msg = errorText(error);
        setSaveError(msg);
        toast(msg, "error");
      }
    }
  }, [serverLifecycle, saving, isRestarting, manager, setEnabled, latestView, model]);

  const restart = useCallback(async () => {
    setSaveError("");
    setConflictNotice("");
    await runRestart();
  }, [runRestart]);

  return {
    lifecycle,
    saving,
    saveError,
    conflictNotice,
    restartPhase,
    restartError,
    isRestarting,
    assistantName,
    toggle,
    restart,
    clearRestartError,
  };
}

/** Inline pending-restart / restarting / error strip bound to the owning assistant. */
export function ModuleRestartStrip({
  ctl,
  standalone = false,
}: {
  ctl: DetailModuleLifecycleController;
  /** When true, wraps in a standalone inset card beneath the Hero; when false, renders inside the Hero action strip. */
  standalone?: boolean;
}) {
  const [confirmOpen, setConfirmOpen] = useState(false);
  const { lifecycle, restartPhase, restartError, isRestarting, assistantName, restart, clearRestartError } = ctl;

  useEffect(() => {
    if (!lifecycle?.restartRequired && !isRestarting) {
      setConfirmOpen(false);
    }
  }, [lifecycle?.restartRequired, isRestarting]);

  if (!lifecycle || !lifecycle.compiled) return null;
  const showRestart = lifecycle.restartRequired || isRestarting || restartPhase === "timeout" || Boolean(restartError);
  const showRestarted = !lifecycle.restartRequired && restartPhase === "restarted";
  if (!showRestart && !showRestarted) return null;

  const badge = isRestarting ? (
    <Pill tone="orange">{t("settings-labs.manager_restart_restarting_badge")}</Pill>
  ) : showRestarted ? (
    <Pill tone="green">{t("settings-labs.manager_restart_done_badge")}</Pill>
  ) : (
    <Pill tone="orange">{t("settings-integrations.restart_pending_badge")}</Pill>
  );

  const hint = confirmOpen
    ? t("settings-labs.manager_restart_confirm_hint", { name: assistantName })
    : isRestarting
      ? t("settings-labs.manager_restart_waiting_hint", { name: assistantName })
      : showRestarted
        ? t("settings-labs.manager_restart_done_hint", { name: assistantName })
        : restartPhase === "timeout"
          ? t("settings-labs.manager_restart_timeout", { name: assistantName })
          : lifecycle.enabled && !lifecycle.loaded
            ? t("settings-integrations.module_enable_restart_hint", { name: assistantName })
            : t("settings-integrations.module_disable_restart_hint", { name: assistantName });

  const content = (
    <div
      data-module-restart-banner
      data-restart-required={lifecycle.restartRequired ? "true" : "false"}
      data-restart-phase={restartPhase}
      className="flex flex-col gap-2"
    >
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-label font-medium text-ink">
              {t("settings-labs.manager_restart_title", { name: assistantName })}
            </span>
            {badge}
          </div>
          <p aria-live="polite" className="mt-0.5 text-submeta leading-snug text-ink-2">
            {hint}
          </p>
        </div>

        {showRestart && (
          <div
            className="flex shrink-0 items-center gap-1.5 self-end sm:self-center"
            onKeyDown={(e) => {
              if (e.key !== "Escape" || !confirmOpen || isRestarting) return;
              e.preventDefault();
              e.stopPropagation();
              setConfirmOpen(false);
            }}
          >
            {confirmOpen ? (
              <>
                <Button
                  size="sm"
                  tone="quiet"
                  className="whitespace-nowrap"
                  testId="detail-module-restart-cancel"
                  disabled={isRestarting}
                  onClick={() => setConfirmOpen(false)}
                >
                  {t("common.cancel")}
                </Button>
                <Button
                  size="sm"
                  tone="danger"
                  className="whitespace-nowrap"
                  testId="detail-module-restart-confirm"
                  busy={restartPhase === "requesting"}
                  onClick={() => void restart().then(() => setConfirmOpen(false))}
                >
                  {t("settings-labs.manager_restart_confirm")}
                </Button>
              </>
            ) : (
              <Button
                size="sm"
                tone="accent"
                icon="retry"
                className="whitespace-nowrap"
                testId="detail-module-restart-button"
                busy={isRestarting}
                disabled={isRestarting}
                onClick={() => {
                  clearRestartError();
                  setConfirmOpen(true);
                }}
              >
                {t("settings-labs.manager_restart_action")}
              </Button>
            )}
          </div>
        )}
      </div>

      {restartError && (
        <p role="alert" data-testid="detail-module-restart-error" className="text-submeta leading-snug text-red">
          {restartError}
        </p>
      )}
    </div>
  );

  if (!standalone) return content;

  return (
    <div
      className={cx(
        "mb-6 rounded-card px-4 py-3 shadow-hairline",
        showRestarted ? "bg-green-tint" : "bg-orange-tint",
      )}
    >
      {content}
    </div>
  );
}

/** Management card row for fused built-in resources (services/extensions/connectors carrying module_lifecycle). */
export function ModuleLifecycleManagementRow({
  ctl,
}: {
  ctl: DetailModuleLifecycleController;
}) {
  const { lifecycle, saving, saveError, conflictNotice, isRestarting, toggle } = ctl;
  if (!lifecycle) return null;

  const badge = !lifecycle.compiled ? (
    <Pill>{t("settings-integrations.module_uncompiled_badge")}</Pill>
  ) : lifecycle.restartRequired ? (
    <Pill tone="orange">{t("settings-integrations.restart_pending_badge")}</Pill>
  ) : lifecycle.loaded ? (
    <Pill tone="green">{t("settings-labs.personal_todos_status_active")}</Pill>
  ) : (
    <Pill>{t("settings-labs.module_status_off")}</Pill>
  );

  const hint = !lifecycle.compiled
    ? (lifecycle.reason || t("settings-integrations.module_uncompiled_hint"))
    : lifecycle.restartRequired
      ? (lifecycle.enabled ? t("settings-labs.module_saved_on_pending_restart") : t("settings-labs.module_saved_off_pending_restart"))
      : lifecycle.reason
        ? lifecycle.reason
        : lifecycle.hotReload
          ? t("settings-integrations.module_hot_reload_hint")
          : t("settings-integrations.module_cold_reload_hint");

  return (
    <div data-module-lifecycle-row={lifecycle.moduleId} className="divide-y divide-line">
      <div className="flex items-start justify-between gap-3 px-4 py-3">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-meta font-medium text-ink">{t("settings-integrations.builtin_capability_control")}</span>
            {badge}
          </div>
          <p className="mt-0.5 text-submeta leading-snug text-ink-3">{hint}</p>
        </div>
        {lifecycle.compiled && (
          <div className="flex shrink-0 items-center gap-2 pt-0.5" aria-busy={saving || undefined}>
            {saving && <Spinner size={12} />}
            <Switch
              on={lifecycle.enabled}
              disabled={saving || isRestarting}
              label={t("settings-integrations.builtin_capability_control")}
              onChange={(nextOn) => void toggle(nextOn)}
            />
          </div>
        )}
      </div>
      {conflictNotice && <SettingsHint alert>{conflictNotice}</SettingsHint>}
      {saveError && <SettingsHint alert>{saveError}</SettingsHint>}
    </div>
  );
}

// ── Read-only Feature Contributions ────────────────────────────────────────────────────────

const CONTRIBUTION_POINT_META: Record<string, { icon: IconName; labelKey: string }> = {
  mcp_tools: { icon: "sparkles", labelKey: "settings-integrations.contrib_mcp_tools" },
  tools: { icon: "sparkles", labelKey: "settings-integrations.contrib_tools" },
  hub_routes: { icon: "link", labelKey: "settings-integrations.contrib_hub_routes" },
  api: { icon: "link", labelKey: "settings-integrations.contrib_api" },
  shell_places: { icon: "grid", labelKey: "settings-integrations.contrib_shell_places" },
  ui: { icon: "layers", labelKey: "settings-integrations.contrib_ui" },
  background_jobs: { icon: "loop", labelKey: "settings-integrations.contrib_background_jobs" },
  schedules: { icon: "clock", labelKey: "settings-integrations.contrib_schedules" },
  skills: { icon: "bolt", labelKey: "settings-integrations.contrib_skills" },
  settings: { icon: "gear", labelKey: "settings-integrations.contrib_settings" },
  prompt_sections: { icon: "book", labelKey: "settings-integrations.contrib_prompt_sections" },
  chat_card_kinds: { icon: "layers", labelKey: "settings-integrations.contrib_chat_card_kinds" },
  composer_actions: { icon: "plus", labelKey: "settings-integrations.contrib_composer_actions" },
  chat_accessories: { icon: "chat", labelKey: "settings-integrations.contrib_chat_accessories" },
  channel: { icon: "chat", labelKey: "settings-integrations.contrib_channels" },
  channel_kinds: { icon: "chat", labelKey: "settings-integrations.contrib_channels" },
  connectors: { icon: "plug", labelKey: "settings-integrations.contrib_connectors" },
  node_programs: { icon: "machine", labelKey: "settings-integrations.contrib_node_programs" },
  push_categories: { icon: "bell", labelKey: "settings-integrations.contrib_notifications" },
  notification_categories: { icon: "bell", labelKey: "settings-integrations.contrib_notifications" },
  db_migrations: { icon: "archive", labelKey: "settings-integrations.contrib_storage" },
  i18n_namespaces: { icon: "web", labelKey: "settings-integrations.contrib_i18n" },
  frame_handlers: { icon: "activity", labelKey: "settings-integrations.contrib_realtime" },
  transcription: { icon: "mic", labelKey: "settings-integrations.contrib_transcription" },
  tts: { icon: "volume", labelKey: "settings-integrations.contrib_tts" },
  voice: { icon: "voice", labelKey: "settings-integrations.contrib_voice" },
  theme: { icon: "sun", labelKey: "settings-integrations.contrib_themes" },
  themes: { icon: "sun", labelKey: "settings-integrations.contrib_themes" },
};

function contributionPointDisplay(point: string): { icon: IconName; label: string } {
  if (Object.prototype.hasOwnProperty.call(CONTRIBUTION_POINT_META, point)) {
    const meta = CONTRIBUTION_POINT_META[point]!;
    return { icon: meta.icon, label: t(meta.labelKey) };
  }
  const readable = point.replace(/[_-]+/g, " ").trim();
  const label = readable ? readable.charAt(0).toUpperCase() + readable.slice(1) : point;
  return { icon: "tag", label };
}

/** Read-only declared capability contributions disclosure; clearly separates declaration from live runtime availability. */
export function FeatureContributionsRow({
  contributions,
  inactive = false,
  defaultOpen = false,
}: {
  contributions?: readonly CapabilityContribution[];
  inactive?: boolean;
  defaultOpen?: boolean;
}) {
  if (!contributions?.length) return null;
  const totalItems = contributions.reduce((sum, entry) => sum + entry.count, 0);

  return (
    <DisclosureRow
      icon="layers"
      anchor="feature-contributions"
      title={t("settings-integrations.feature_contributions_title")}
      summary={t("settings-integrations.feature_contributions_summary", {
        points: contributions.length,
        count: totalItems,
      })}
      badge={(
        <Pill size="sm" tone={inactive ? undefined : "accent"}>
          {t(inactive ? "settings-integrations.contributions_declared_inactive_badge" : "settings-integrations.contributions_declared_badge")}
        </Pill>
      )}
      defaultOpen={defaultOpen}
    >
      <div data-capability-contributions className="divide-y divide-line">
        <div className="px-4 py-2.5 text-submeta leading-relaxed text-ink-3">
          {t(inactive
            ? "settings-integrations.feature_contributions_inactive_hint"
            : "settings-integrations.feature_contributions_declared_hint")}
        </div>
        {contributions.map((entry) => {
          const meta = contributionPointDisplay(entry.point);
          return (
            <div
              key={entry.point}
              data-contribution-point={entry.point}
              className="flex flex-col gap-1.5 px-4 py-2.5"
            >
              <div className="flex items-center justify-between gap-2">
                <span className="flex min-w-0 items-center gap-2 text-meta text-ink">
                  <Icon name={meta.icon} size={13} className="shrink-0 text-ink-3" />
                  <span className="truncate">{meta.label}</span>
                </span>
                <Pill size="sm">{entry.count}</Pill>
              </div>
              {!!entry.names?.length && (
                <div className="flex flex-wrap gap-1.5 pl-5">
                  {entry.names.map((name) => (
                    <span
                      key={name}
                      title={name}
                      className="max-w-full rounded-control bg-surface px-2 py-0.5 font-mono text-submeta break-all text-ink-2 shadow-hairline"
                    >
                      {name}
                    </span>
                  ))}
                </div>
              )}
            </div>
          );
        })}
      </div>
    </DisclosureRow>
  );
}

// ── Per-Browser Interface Visibility Preference (`persona.modules.off`) ────────────────────

/** Resolves the registered Web module descriptor for a detail page, or undefined when none is compiled in. */
export function resolveWebModuleDescriptor(model?: IntegrationDetailModel): ModuleDescriptor | undefined {
  const id = model?.moduleLifecycle?.module_id ?? (model?.ref.kind === "builtin_module" ? model.ref.id : undefined);
  return id ? moduleById(id) : undefined;
}

/** Reactive read of whether a registered Web module is hidden in this browser (`persona.modules.off`). */
export function useBrowserModuleHidden(moduleId: string | undefined): boolean {
  return useSyncExternalStore(
    subscribeModuleSwitches,
    () => (moduleId ? moduleSwitchedOff(moduleId) : false),
    () => false,
  );
}

/**
 * Lightweight per-browser visibility toggle inside the bottom Management card.
 * Only rendered for modules with a registered Web descriptor in this build (10 normal + 1 standalone).
 * Writes `persona.modules.off` with same-tab and cross-tab updates. The sidebar projects the saved
 * layout using the modules visible in this browser.
 */
export function BrowserDisplayRow({
  descriptor,
}: {
  descriptor: ModuleDescriptor;
}) {
  const hidden = useBrowserModuleHidden(descriptor.id);
  const [storageError, setStorageError] = useState("");

  const onToggle = (nextHidden: boolean) => {
    setStorageError("");
    if (!setModuleSwitchedOff(descriptor.id, nextHidden)) {
      const msg = t("settings-labs.save_failed");
      setStorageError(msg);
      toast(msg, "error");
    }
  };

  return (
    <div data-browser-display-preference={descriptor.id} className="divide-y divide-line">
      <Row
        icon={hidden ? "eyeOff" : "eye"}
        label={t("settings-integrations.hide_in_browser_title")}
        hint={t("settings-integrations.hide_in_browser_hint")}
        wrapHint
      >
        <Switch
          on={hidden}
          label={t("settings-integrations.hide_in_browser_title")}
          onChange={onToggle}
        />
      </Row>
      {storageError && <SettingsHint alert>{storageError}</SettingsHint>}
    </div>
  );
}
