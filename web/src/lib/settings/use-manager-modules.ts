import { useEffect, useMemo, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { ApiError, credentialOwner, errorText, isAbort, subscribeCredentialOwner } from "../api";
import { sameManager, shownManager } from "../manager-choice";
import { currentRoster, loadRoster, managerOf, subscribeRoster, type Manager } from "../managers";
import { isOpen, onHubEvent, reconnectNow, refreshAssistant } from "../store";
import {
  getAssistantModules,
  isAssistantModulesUnsupported,
  isModuleSavedEnabled,
  restartManager,
  restartManagerError,
  setAssistantModuleState,
  type AssistantModulesView,
} from "./manager-modules";

const RESTART_POLL_MS = 1_500;
const RESTART_TIMEOUT_MS = 45_000;
const POST_RECONNECT_RETRY_MS = 500;

type ModuleRead =
  | { status: "loading" | "unsupported"; view: null; loadError: null }
  | { status: "error"; view: null; loadError: string }
  | { status: "ready"; view: AssistantModulesView; loadError: string | null };

type RestartPhase = "idle" | "requesting" | "restarting" | "restarted" | "timeout";

interface Snapshot {
  read: ModuleRead;
  change: { id: string; enabled?: boolean } | null;
  restartPhase: RestartPhase;
  restartError: string | null;
}

export interface ManagerModuleSetting {
  /** Includes the optimistic value while a save is in flight. */
  enabled: boolean;
  loaded: boolean;
  pendingRestart: boolean;
  saving: boolean;
}

function restarting(phase: RestartPhase): boolean {
  return phase === "requesting" || phase === "restarting";
}

function waitForReconnect(manager: string, before: Manager | null, startedAt: number, signal: AbortSignal) {
  return new Promise<boolean>((resolve) => {
    let sawOffline = before?.online === false;
    const inspect = () => {
      const record = managerOf(currentRoster(), manager);
      if (record?.online === false) sawOffline = true;
      if (!record?.online) return;
      const changedSince = before?.since && record.since && before.since !== record.since;
      if (sawOffline || changedSince || (record.since && Date.parse(record.since) >= startedAt)) finish(true);
    };
    const finish = (connected: boolean) => {
      clearInterval(poll);
      clearTimeout(timeout);
      unsubscribe();
      signal.removeEventListener("abort", abort);
      resolve(connected);
    };
    const abort = () => finish(false);
    const poll = setInterval(() => void loadRoster(), RESTART_POLL_MS);
    const timeout = setTimeout(() => finish(false), RESTART_TIMEOUT_MS);
    const unsubscribe = subscribeRoster(inspect);
    signal.addEventListener("abort", abort, { once: true });
    inspect();
  });
}

function managerModuleControl(manager: string) {
  let snapshot: Snapshot = {
    read: { status: "loading", view: null, loadError: null },
    change: null,
    restartPhase: "idle",
    restartError: null,
  };
  let connection: AbortController | undefined;
  let readVersion = 0;
  const listeners = new Set<() => void>();
  const update = (patch: Partial<Snapshot>) => {
    snapshot = { ...snapshot, ...patch };
    listeners.forEach((listener) => listener());
  };
  const accept = (view: AssistantModulesView) => update({ read: { status: "ready", view, loadError: null } });

  async function load(afterReconnect = false): Promise<AssistantModulesView | null> {
    const signal = connection?.signal;
    if (!signal || signal.aborted) return null;
    const version = ++readVersion;
    const read = () => getAssistantModules(manager, { signal, dedupe: false });
    try {
      const view = await read().catch(async (error: unknown) => {
        if (!afterReconnect || signal.aborted ||
          !(error instanceof ApiError && error.status === 503 && error.code === "assistant_offline")) throw error;
        // The roster can come back before the Manager's settings route is ready.
        await new Promise<void>((resolve) => setTimeout(resolve, POST_RECONNECT_RETRY_MS));
        if (signal.aborted) throw error;
        return read();
      });
      if (signal.aborted) return null;
      // An overlapping read may still serve its caller, but cannot overwrite a newer read or save.
      if (version === readVersion) accept(view);
      return view;
    } catch (error) {
      if (signal.aborted || version !== readVersion || isAbort(error)) return null;
      if (isAssistantModulesUnsupported(error)) {
        update({ read: { status: "unsupported", view: null, loadError: null } });
      } else {
        const { view } = snapshot.read;
        const loadError = errorText(error);
        update({ read: view ? { status: "ready", view, loadError } : { status: "error", view: null, loadError } });
      }
      return null;
    }
  }

  async function setEnabled(id: string, enabled: boolean, { optimistic = true } = {}): Promise<boolean> {
    const signal = connection?.signal;
    if (!signal || signal.aborted || snapshot.change || restarting(snapshot.restartPhase)) return false;
    update({ change: { id, enabled: optimistic ? enabled : undefined }, restartPhase: "idle" });
    try {
      const view = await setAssistantModuleState(manager, id, enabled ? "enabled" : "disabled", signal);
      if (signal.aborted) return false;
      readVersion++;
      accept(view);
      return true;
    } catch (error) {
      if (signal.aborted || isAbort(error)) return false;
      if (error instanceof ApiError && error.status === 409) {
        update({ change: { id } });
        await load();
      }
      if (signal.aborted) return false;
      throw error;
    } finally {
      if (!signal.aborted) update({ change: null });
    }
  }

  async function finishRestart(before: Manager | null, startedAt: number, signal: AbortSignal) {
    const connected = await waitForReconnect(manager, before, startedAt, signal);
    if (signal.aborted) return;
    const view = await load(connected);
    if (signal.aborted) return;
    if (!connected && (!view || view !== snapshot.read.view || view.restart_required)) {
      update({ restartPhase: "timeout" });
      return;
    }
    if (sameManager(manager, shownManager())) void refreshAssistant().catch(() => {});
    if (isOpen()) reconnectNow();
    update({ restartPhase: "restarted", restartError: null });
  }

  // Resolves when the request is accepted or refused. The phase then tracks the Manager's reconnect.
  async function restart() {
    const signal = connection?.signal;
    if (!signal || signal.aborted || restarting(snapshot.restartPhase)) return;
    const before = managerOf(currentRoster(), manager);
    const startedAt = Date.now();
    update({ restartPhase: "requesting", restartError: null });
    try {
      const response = await restartManager(manager, signal);
      if (signal.aborted) return;
      if (!response?.ok) {
        update({ restartPhase: "idle", restartError: t("settings-labs.manager_restart_err_restart_unsupported") });
        return;
      }
      update({ restartPhase: "restarting" });
      void finishRestart(before, startedAt, signal);
    } catch (error) {
      if (!signal.aborted && !isAbort(error)) update({ restartPhase: "idle", restartError: restartManagerError(error) });
    }
  }

  return {
    snapshot: () => snapshot,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
    connect(watchSettings = true) {
      if (!manager) return;
      const controller = new AbortController();
      connection = controller;
      const unsubscribe = watchSettings
        ? onHubEvent("assistant_settings", (event) => {
            if (event.manager === manager) void load();
          })
        : () => {};
      return () => {
        controller.abort();
        unsubscribe();
      };
    },
    reload: () => load(),
    setEnabled,
    restart,
    clearRestartError: () => update({ restartError: null }),
  };
}

/** Loads and controls the named Manager. A change to refreshKey reloads its configuration. */
export function useManagerModules(manager: string, refreshKey?: boolean, opts?: { autoLoad?: boolean }) {
  const autoLoad = opts?.autoLoad ?? true;
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const control = useMemo(() => managerModuleControl(manager), [manager, owner]);
  const { read, change, restartPhase, restartError } = useSyncExternalStore(control.subscribe, control.snapshot, control.snapshot);
  useEffect(() => control.connect(autoLoad), [control, autoLoad]);
  useEffect(() => {
    if (autoLoad) void control.reload();
  }, [control, refreshKey, autoLoad]);

  return {
    ...read,
    getModule(id: string): ManagerModuleSetting | null {
      if (!read.view) return null;
      const saving = change?.id === id;
      const enabled = (saving ? change.enabled : undefined) ?? isModuleSavedEnabled(read.view, id);
      const loaded = read.view.loaded.includes(id);
      return { enabled, loaded, pendingRestart: enabled !== loaded, saving };
    },
    savingModule: change?.id ?? null,
    restartRequired: read.view?.restart_required === true,
    restartPhase,
    restartError,
    isRestarting: restarting(restartPhase),
    reload: control.reload,
    latestView: () => control.snapshot().read.view,
    setEnabled: control.setEnabled,
    restart: control.restart,
    clearRestartError: control.clearRestartError,
  };
}
