// Self-contained default coding launcher health banner for Settings pages that do not own model-config state.
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../i18n";
import { ApiError, credentialOwner, errorText, subscribeCredentialOwner } from "../lib/api";
import { evaluateDefaultLauncherHealth, launcherToProviderId, providerToLauncherName } from "../lib/launcher-fleet-health";
import { machineBelongsToManager, sameManager, useKnownDefault, useShownManager } from "../lib/manager-choice";
import { providerAgent, type ModelConfigurationBody, type ModelPurpose } from "../lib/model-config";
import { chooseProvider, draftFor, modelConfiguration, modelPatch, saveModelPurpose } from "../lib/model-config-execution";
import { useStore } from "../lib/store";
import { toast } from "../ui/atoms";
import {
  DefaultLauncherHealthNote,
  launcherDisplayName,
  notifyDefaultLauncherSwitched,
  onDefaultLauncherSwitched,
  useLauncherFleetHealth,
} from "./DefaultLauncherHealthNote";

/** Settings › Agents, standalone AgentSettings, and Settings › Models non-uses subpages. */
export function DefaultLauncherHealthBanner({
  manager,
  agent,
  enabled = true,
  className,
}: {
  manager?: string;
  /** When given (standalone AgentSettings), only displays if the default coding launcher runs on this agent kind. */
  agent?: string;
  enabled?: boolean;
  className?: string;
}) {
  const shown = useShownManager();
  const targetManager = manager ?? shown;
  const defaultManager = useKnownDefault();
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const allMachines = useStore((s) => s.machines);
  const machines = useMemo(
    () => allMachines.filter((m) => machineBelongsToManager(m, targetManager || undefined)),
    [allMachines, targetManager, defaultManager],
  );
  const hasOnline = useMemo(() => machines.some((m) => m.online), [machines]);

  const [catalog, setCatalog] = useState<ModelConfigurationBody | null>(null);
  const [switching, setSwitching] = useState(false);
  const [switchError, setSwitchError] = useState("");
  const [reloadTick, setReloadTick] = useState(0);
  const mountedRef = useRef(true);
  const genRef = useRef(0);
  const switchingRef = useRef(false);
  const switchIdRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  useEffect(() => {
    setCatalog(null);
    setSwitchError("");
    genRef.current += 1;
    switchIdRef.current += 1;
    switchingRef.current = false;
    setSwitching(false);
  }, [targetManager, owner]);

  useEffect(() => {
    return onDefaultLauncherSwitched((changedManager) => {
      if (!targetManager || !changedManager || sameManager(changedManager, targetManager)) {
        setReloadTick((n) => n + 1);
      }
    });
  }, [targetManager]);

  useEffect(() => {
    if (!enabled || !hasOnline) return;
    const gen = ++genRef.current;
    const snapOwner = owner;
    void modelConfiguration(targetManager || undefined).then(
      (body) => {
        if (!mountedRef.current || genRef.current !== gen || credentialOwner() !== snapOwner) return;
        setCatalog(body);
      },
      () => {
        // Older hubs or tests without /model-config stay silent.
      },
    );
  }, [enabled, hasOnline, targetManager, owner, reloadTick]);

  const { fleet, k1, reload: reloadHealth } = useLauncherFleetHealth({
    machines,
    manager: targetManager || undefined,
    providers: catalog?.providers,
    k1: catalog,
    enabled: enabled && hasOnline,
  });

  const codingPurpose: ModelPurpose | undefined = useMemo(
    () => catalog?.purposes?.find((p) => p.id === "agent.new"),
    [catalog],
  );

  const report = useMemo(() => {
    if (!catalog || !codingPurpose) return null;
    const providerId = codingPurpose.effective?.provider || codingPurpose.override?.provider;
    const launcher = providerToLauncherName(providerId);
    if (!launcher) return null;
    if (agent) {
      const provider = catalog.providers.find((p) => p.id === providerId);
      const effectiveAgent = providerAgent(provider, providerId);
      if (effectiveAgent !== agent && launcher !== agent) return null;
    }
    return evaluateDefaultLauncherHealth({
      currentLauncher: launcher,
      fleet,
      providers: catalog.providers,
      allowedProviderIds: codingPurpose.provider_ids,
      k1,
    });
  }, [catalog, codingPurpose, agent, fleet, k1]);

  const handleSwitch = useCallback(async (fallbackLauncher: string) => {
    if (!codingPurpose || switchingRef.current) return;
    const gen = genRef.current;
    const switchId = ++switchIdRef.current;
    const snapOwner = owner;
    switchingRef.current = true;
    setSwitching(true);
    setSwitchError("");
    try {
      const nextDraft = chooseProvider(draftFor(codingPurpose), launcherToProviderId(fallbackLauncher));
      const patch = modelPatch(codingPurpose, nextDraft);
      await saveModelPurpose(codingPurpose, patch, targetManager || undefined);
      if (!mountedRef.current || genRef.current !== gen || credentialOwner() !== snapOwner) return;
      notifyDefaultLauncherSwitched(targetManager);
      setReloadTick((n) => n + 1);
      reloadHealth();
      toast(
        t("settings-modelconfiguration.fleet_switched", {
          name: launcherDisplayName(fallbackLauncher, catalog?.providers),
        }),
        "ok",
      );
    } catch (e) {
      if (!mountedRef.current || genRef.current !== gen || credentialOwner() !== snapOwner) return;
      const msg = e instanceof ApiError && e.status === 409
        ? t("settings-modelconfiguration.conflict")
        : errorText(e);
      setSwitchError(msg);
      toast(msg, "error");
      if (e instanceof ApiError && e.status === 409) setReloadTick((n) => n + 1);
    } finally {
      if (switchIdRef.current === switchId) {
        switchingRef.current = false;
        if (mountedRef.current) setSwitching(false);
      }
    }
  }, [codingPurpose, owner, targetManager, reloadHealth, catalog?.providers]);

  return (
    <DefaultLauncherHealthNote
      report={report}
      providers={catalog?.providers}
      switching={switching}
      error={switchError}
      onRecover={handleSwitch}
      className={className}
    />
  );
}
