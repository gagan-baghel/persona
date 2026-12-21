import { Suspense, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { api, ApiError, credentialOwner, errorText, getToken, subscribeCredentialOwner } from "../../lib/api";
import { lazyPage } from "../../lib/lazy-page";
import { onDefaultManager, onManagerChoice, MANAGER_HEADER, shownManager } from "../../lib/manager-choice";
import { providerAgent, providerName, type ModelConfigurationBody, type ModelProvider, type ModelPurpose } from "../../lib/model-config";
import { permissionModesForLauncher, permissionModesForProvider, parseJumpTarget, resolvedModelDisplay, resolvedProviderDisplay, supportsField, unchangedPinnedOverrides } from "../../lib/model-config-execution";
import {
  captureProfileInput,
  clearModelProfiles,
  deactivateModelProfile,
  deleteModelProfile,
  LAUNCHER_MODEL_FIELDS,
  MAX_MODEL_PROFILES,
  MAX_PROFILE_DESCRIPTION,
  MAX_PROFILE_NAME,
  modelProfiles,
  modelRoles,
  parseProfileChange,
  PROFILE_CATEGORY_IDS,
  profileApplyDrift,
  rollbackModelProfile,
  saveModelProfile,
  switchModelProfile,
  type ModelProfile,
  type ModelProfileSaveInput,
  type ModelProfileTier,
  type ModelProfileTierCandidate,
  type ModelProfiles as Profiles,
} from "../../lib/model-profiles";
import { namedLauncher, namesFromProviders, providerIdNote, providerTitle, type Named } from "../../lib/provider-names";
import {
  evaluateProfileBlocked, evaluateTierBlocked, providerToLauncherName, type LauncherFleetSummary,
} from "../../lib/launcher-fleet-health";
import { effortTitle } from "../../lib/session-actions";
import { onHubEvent } from "../../lib/store";
import { t } from "../../i18n";
import { Button, Dialog, Loading, Pill, toast } from "../../ui/atoms";
import { suggestProfileId, validateNewProfile } from "./model-profile-create";
import { Group, Row, settingsInputClass } from "./SettingsParts";
import { formatOrchestratorSummary, isOrchestratorModelId } from "../../lib/orchestrator-models";

// Load the interactive profile editor only when the user chooses Edit, keeping Settings' initial chunk light.
const ModelProfileEditor = lazyPage(() => import("./ModelProfileEditor").then((m) => m.ModelProfileEditor));

// A dispatched write can outlive its view and credential. Admit at most one per manager, including across remounts,
// so a late server commit cannot silently undo a later action from this browser.
const pendingWrites = new Set<string>();
const writeListeners = new Set<() => void>();
const subscribeWrites = (listener: () => void) => { writeListeners.add(listener); return () => { writeListeners.delete(listener); }; };
const writesChanged = () => writeListeners.forEach((listener) => listener());
let managerGeneration = 0;
onManagerChoice(() => { managerGeneration++; });
onDefaultManager(() => { managerGeneration++; });
const profileContext = () => JSON.stringify([credentialOwner(), managerGeneration]);
const subscribeProfileContext = (listener: () => void) => {
  const stops = [subscribeCredentialOwner(listener), onManagerChoice(listener), onDefaultManager(listener)];
  return () => stops.forEach((stop) => stop());
};

type PermissionPreservationPlan =
  | { ok: true; changed: boolean; input: ModelProfileSaveInput }
  | { ok: false; reason: "unsupported" | "missing"; id: string };

const permissionValue = (value: { permission_mode?: string } | undefined) => value?.permission_mode ?? "";
const setPermissionValue = (value: { permission_mode?: string }, mode: string) => {
  if (mode) value.permission_mode = mode;
  else delete value.permission_mode;
};

function supportsPermissionValue(mode: string, providerId: string, providers: ModelProvider[], purpose?: ModelPurpose): boolean {
  if (!mode) return true;
  if (purpose?.kind === "api") return false;
  const provider = providers.find((item) => item.id === providerId);
  const agent = providerAgent(provider, providerId);
  // Claude always has all five modes on the hub; its advertised list is not a restriction.
  if (agent === "claude") return permissionModesForLauncher(undefined, agent).some((item) => item.id === mode);
  if (purpose && (purpose.id === "inbox.agent" || agent === "traex")) return permissionModesForProvider(purpose, provider, agent).some((item) => item.id === mode);
  if (provider?.permission_modes?.length) return provider.permission_modes.includes(mode);
  return permissionModesForLauncher(provider, agent).some((item) => item.id === mode);
}

function primaryCandidate(tier: ModelProfileTier | undefined): ModelProfileTierCandidate | undefined {
  if (!tier) return undefined;
  return tier.candidates?.[0] ?? tier;
}

/** Build the latest target with all current purpose and active Agent-preset permissions kept byte-for-byte. */
function planProfilePermissionPreservation(target: ModelProfile, liveTiers: ModelProfile["tiers"], catalog: ModelConfigurationBody, revision: number): PermissionPreservationPlan {
  const profile = structuredClone(target);
  let changed = false;
  const byId = new Map(catalog.purposes.map((p) => [p.id, p]));
  for (const [id, original] of Object.entries(profile.purposes ?? {})) {
    const current = byId.get(id);
    if (!current) return { ok: false, reason: "missing", id };
    const binding = { ...original };
    const mode = supportsField(current, "permission_mode") ? permissionValue(current.override) : "";
    const provider = binding.provider || profile.purposes_resolved?.[id]?.provider || current.effective?.provider || "";
    if (!supportsPermissionValue(mode, provider, catalog.providers, current)) return { ok: false, reason: "unsupported", id };
    if (permissionValue(binding) !== mode) changed = true;
    setPermissionValue(binding, mode);
    profile.purposes![id] = binding;
  }
  for (const [name, original] of Object.entries(profile.tiers ?? {})) {
    const activeTier = liveTiers?.[name];
    const tier = { ...original };
    if (original.candidates?.length) {
      const updated: ModelProfileTierCandidate[] = [];
      for (const [index, originalCandidate] of original.candidates.entries()) {
        const candidate = { ...originalCandidate };
        const activeCandidate = activeTier?.candidates?.[index] ?? (index === 0 ? primaryCandidate(activeTier) : undefined);
        const mode = permissionValue(activeCandidate);
        if (!supportsPermissionValue(mode, candidate.launcher ? `launcher.${candidate.launcher}` : "", catalog.providers)) {
          return { ok: false, reason: "unsupported", id: name };
        }
        if (permissionValue(candidate) !== mode) changed = true;
        setPermissionValue(candidate, mode);
        updated.push(candidate);
      }
      tier.candidates = updated;
      if (permissionValue(tier) !== permissionValue(updated[0])) changed = true;
      setPermissionValue(tier, permissionValue(updated[0]));
    } else {
      const mode = permissionValue(primaryCandidate(activeTier));
      if (!supportsPermissionValue(mode, tier.launcher ? `launcher.${tier.launcher}` : "", catalog.providers)) {
        return { ok: false, reason: "unsupported", id: name };
      }
      if (permissionValue(tier) !== mode) changed = true;
      setPermissionValue(tier, mode);
    }
    profile.tiers![name] = tier;
  }
  const input: ModelProfileSaveInput = { revision, name: profile.name, description: profile.description };
  if (target.purposes !== undefined) input.purposes = profile.purposes;
  if (target.launchers !== undefined) input.launchers = profile.launchers;
  if (target.tiers !== undefined) input.tiers = profile.tiers;
  return { ok: true, changed, input };
}

function livePermissionRevision(target: ModelProfile, purposes: ModelPurpose[]): [string, number, string][] {
  return Object.keys(target.purposes ?? {}).flatMap((id) => {
    const current = purposes.find((p) => p.id === id);
    return current ? [[id, current.revision, permissionValue(current.override)]] : [];
  });
}

function tierPermissions(target: ModelProfile, tiers: ModelProfile["tiers"]): string[][] {
  return Object.keys(target.tiers ?? {}).map((id) => {
    const tier = tiers?.[id];
    return tier?.candidates?.length ? tier.candidates.map(permissionValue) : [permissionValue(tier)];
  });
}

type ProfileRequestContext = { token: string; tokenOwner: string; isAuthContextCurrent: () => boolean; signal?: AbortSignal };

/** Applies the latest stored profile, not a stale row. The existing route replaces whole purpose bindings, so first
 * save an equivalent target whose purpose and Agent-preset permissions match the current policy. No repair writes run
 * after apply. A concurrent catalog revision or an unsupported preserved mode stops the apply before it can change it. */
async function applyProfilePreservingPermissions(manager: string, id: string, context: ProfileRequestContext, rolesSupported: boolean, purposes?: ModelPurpose[], onPrepared?: (prepared: Profiles) => void): Promise<Profiles> {
  const latest = await modelProfiles(manager, context);
  const target = latest.profiles.find((profile) => profile.id === id);
  if (!target) return switchModelProfile(id, manager, context); // the route returns its ordinary not-found error
  const needed = Object.keys(target.purposes ?? {}).length > 0 || Object.keys(target.tiers ?? {}).length > 0;
  if (!needed) return switchModelProfile(id, manager, context);
  const headers = manager ? { [MANAGER_HEADER]: manager } : undefined;
  const read = () => api<ModelConfigurationBody>("/model-config", { ...context, dedupe: false, headers });
  const readRoles = () => rolesSupported && Object.keys(target.tiers ?? {}).length > 0
    ? modelRoles(manager, { ...context, dedupe: false }) : null;
  const [body, roles] = await Promise.all([read(), readRoles()]);
  // A hub old enough not to return the permission catalog has no new policy field for this client to preserve.
  if (!Array.isArray(body.purposes) || !Array.isArray(body.providers)) return switchModelProfile(id, manager, context);
  const active = latest.profiles.find((profile) => profile.id === latest.active) ?? latest.profiles.find((profile) => profile.active);
  const liveTiers = roles?.roles ?? active?.tiers;
  const plan = planProfilePermissionPreservation(target, liveTiers, body, latest.revision ?? 0);
  if (!plan.ok) {
    if (plan.reason === "missing") throw new Error(t("settings-modelprofiles.conflict"));
    throw new Error(t("settings-modelprofiles.permission_preserve_unsupported", { name: purposeLabel(plan.id, purposes) }));
  }
  const before = livePermissionRevision(target, body.purposes);
  if (plan.changed) {
    const prepared = await saveModelProfile(id, plan.input, manager, context);
    onPrepared?.(prepared);
  }
  const [latestLive, latestRoles] = await Promise.all([read(), readRoles()]);
  const after = livePermissionRevision(target, latestLive.purposes);
  if (JSON.stringify(before) !== JSON.stringify(after) ||
      (roles && JSON.stringify(tierPermissions(target, liveTiers)) !== JSON.stringify(tierPermissions(target, latestRoles?.roles)))) {
    throw new Error(t("settings-modelprofiles.conflict"));
  }
  return switchModelProfile(id, manager, context);
}

function purposeLabel(id: string, purposes?: ModelPurpose[]): string {
  if (id === "agent.new") return t("newagent.title");
  const found = purposes?.find((p) => p.id === id);
  if (found?.name) return found.name;
  const fallback: Record<string, string> = {
    assistant: t("settings-modelprofiles.cat_assistant"),
    "agent.new": t("settings-modelprofiles.cat_agent_new"),
    kb: t("settings-modelprofiles.cat_kb"),
    "inbox.triage": t("settings-modelprofiles.cat_inbox_triage"),
    "agent.delegate": t("settings-modelprofiles.cat_agent_delegate"),
    translate: t("settings-modelprofiles.cat_translate"),
  };
  return fallback[id] ?? id;
}

function describeChange(
  change: string,
  profile: ModelProfile | undefined,
  purposes: ModelPurpose[] | undefined,
  providers: ModelProvider[] | undefined,
  names: Named[],
): { key: string; label: string; target?: string } {
  const parsed = parseProfileChange(change, purposes?.map((p) => p.id));
  if (parsed.kind === "purpose") {
    const label = purposeLabel(parsed.id, purposes);
    const binding = profile?.purposes && Object.prototype.hasOwnProperty.call(profile.purposes, parsed.id)
      ? profile.purposes[parsed.id]
      : undefined;
    const orchText = formatOrchestratorSummary(binding?.orchestrator, [], {
      planner: t("settings-modelconfiguration.orchestrator_planner_short"),
      executor: t("settings-modelconfiguration.orchestrator_executor_short"),
    });
    const resolved = profile?.purposes_resolved?.[parsed.id];
    const resolvedDetail = !binding?.provider && !binding?.model && resolved
      ? [
          resolvedProviderDisplay(resolved, providers),
          resolvedModelDisplay(resolved),
          !isOrchestratorModelId(resolved.model) && resolved.effort ? effortTitle(resolved.effort) : "",
        ].filter(Boolean).join(" · ")
      : "";
    const providerTarget = binding?.provider
      ? (providerName(binding.provider, providers) ?? binding.provider)
      : resolvedDetail
        ? t("settings-modelprofiles.purpose_follow_resolved", { detail: resolvedDetail })
        : t("settings-modelprofiles.purpose_follow_default");
    const target = binding
      ? [
          providerTarget,
          binding.model,
          orchText,
          !isOrchestratorModelId(binding.model) && binding.effort && effortTitle(binding.effort),
        ].filter(Boolean).join(" · ")
      : undefined;
    return { key: change, label, target };
  }
  if (parsed.kind === "launcher") {
    const l = namedLauncher(parsed.launcher, names);
    const label = `${providerTitle(l)} · ${t(`settings-modelprofiles.field_${parsed.field}`)}`;
    const raw = profile?.launchers?.[parsed.launcher]?.[parsed.field];
    const target = raw === undefined
      ? undefined
      : raw === ""
        ? t("settings-modelprofiles.clear_on_switch")
        : parsed.field === "effort"
          ? effortTitle(raw)
          : raw;
    return { key: change, label, target };
  }
  return { key: change, label: parsed.raw };
}

/** `providers` and `purposes`: the model configuration's, to name launchers/categories cleanly and share picker filtering (#5029). */
export function ModelProfiles({
  manager,
  providers,
  purposes,
  fleetHealth,
  rolesSupported = false,
  onChanged,
  onJump,
  onActiveProfileChange,
}: {
  manager?: string;
  providers?: ModelProvider[];
  purposes?: ModelPurpose[];
  fleetHealth?: ReadonlyMap<string, LauncherFleetSummary>;
  rolesSupported?: boolean;
  onChanged: () => void;
  onJump?: (target: string) => void;
  onActiveProfileChange?: (profile: ModelProfile | undefined) => void;
}) {
  const context = useSyncExternalStore(subscribeProfileContext, profileContext, profileContext);
  const owner = credentialOwner();
  const target = manager ?? shownManager();
  return (
    <ModelProfilesForOwner
      key={JSON.stringify([target, context])}
      manager={target}
      owner={owner}
      context={context}
      providers={providers}
      purposes={purposes}
      fleetHealth={fleetHealth}
      rolesSupported={rolesSupported}
      onChanged={onChanged}
      onJump={onJump}
      onActiveProfileChange={onActiveProfileChange}
    />
  );
}

function ModelProfilesForOwner({
  manager,
  owner,
  context,
  providers,
  purposes,
  fleetHealth,
  rolesSupported,
  onChanged,
  onJump,
  onActiveProfileChange,
}: {
  manager: string;
  owner: string;
  context: string;
  providers?: ModelProvider[];
  purposes?: ModelPurpose[];
  fleetHealth?: ReadonlyMap<string, LauncherFleetSummary>;
  rolesSupported: boolean;
  onChanged: () => void;
  onJump?: (target: string) => void;
  onActiveProfileChange?: (profile: ModelProfile | undefined) => void;
}) {
  const [data, setData] = useState<Profiles | null>(null);
  const [readError, setReadError] = useState("");
  const [actionError, setActionError] = useState("");
  const [conflict, setConflict] = useState(false);
  const [selected, setSelected] = useState<string | null>(null);
  const [editing, setEditing] = useState(false);
  const [confirmingApply, setConfirmingApply] = useState(false);
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const [creating, setCreating] = useState(false);
  const [createName, setCreateName] = useState("");
  const [createId, setCreateId] = useState("");
  const [createIdTouched, setCreateIdTouched] = useState(false);
  const [createDescription, setCreateDescription] = useState("");
  const [confirmingClearAll, setConfirmingClearAll] = useState(false);
  const [editRevision, setEditRevision] = useState(0);
  const [editSyncKey, setEditSyncKey] = useState(0);
  const [busyAction, setBusyAction] = useState<
    "apply" | "rollback" | "save" | "save-apply" | "capture" | "capture-apply" | "create" | "deactivate" | "delete" | "clear" | null
  >(null);
  const busy = useSyncExternalStore(subscribeWrites, () => pendingWrites.has(manager), () => false);
  const token = useRef(getToken()).current;
  const mounted = useRef(false);
  const readNumber = useRef(0);
  const readAbort = useRef<AbortController | null>(null);
  const interaction = useRef(0);
  const changed = useRef(onChanged);
  changed.current = onChanged;
  const activeProfileChanged = useRef(onActiveProfileChange);
  activeProfileChanged.current = onActiveProfileChange;
  const current = () => mounted.current && profileContext() === context && credentialOwner() === owner;
  const invalidateRead = () => { readNumber.current++; readAbort.current?.abort(); readAbort.current = null; };
  useLayoutEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; invalidateRead(); };
  }, []);
  const load = async () => {
    invalidateRead();
    const number = readNumber.current;
    const edit = interaction.current;
    const controller = new AbortController();
    readAbort.current = controller;
    const isCurrent = () => current() && number === readNumber.current;
    try {
      const result = await modelProfiles(manager, { token, tokenOwner: owner, isAuthContextCurrent: isCurrent, signal: controller.signal });
      if (isCurrent()) {
        setData(result);
        if (edit === interaction.current) setReadError("");
      }
      return result;
    } catch (e) {
      if (isCurrent() && edit === interaction.current && !(e instanceof ApiError && e.status === 404)) setReadError(errorText(e));
      return null;
    } finally {
      if (isCurrent()) readAbort.current = null;
    }
  };
  useEffect(() => {
    void load();
    let wasPending = pendingWrites.has(manager);
    const stopWrites = subscribeWrites(() => {
      const pending = pendingWrites.has(manager);
      // A write from this or a retired view may have committed after our last read.
      if (wasPending && !pending && current()) void load();
      wasPending = pending;
    });
    const stopEvents = onHubEvent("model_profile", () => {
      if (!current()) return;
      // Read after the pending write settles: an event read during it can precede its server commit.
      if (!pendingWrites.has(manager)) void load();
      changed.current();
    });
    return () => { stopWrites(); stopEvents(); invalidateRead(); };
  }, []);

  const apply = async (id?: string) => {
    if (!current() || pendingWrites.has(manager)) return;
    pendingWrites.add(manager);
    setBusyAction(id ? "apply" : "rollback");
    writesChanged();
    invalidateRead();
    const edit = ++interaction.current;
    setReadError(""); setActionError(""); setConflict(false);
    const reqContext = { token, tokenOwner: owner, isAuthContextCurrent: current };
    try {
      const result = await (id ? applyProfilePreservingPermissions(manager, id, reqContext, rolesSupported, purposes) : rollbackModelProfile(manager, reqContext));
      if (current()) {
        setData(result);
        if (edit === interaction.current) { setConfirmingApply(false); setEditing(false); setSelected(null); }
        changed.current();
      }
    } catch (e) {
      if (current() && edit === interaction.current) setActionError(errorText(e));
    } finally {
      pendingWrites.delete(manager);
      if (current()) setBusyAction(null);
      writesChanged();
    }
  };

  const save = async (id: string, input: ModelProfileSaveInput) => {
    if (!current() || pendingWrites.has(manager)) return;
    pendingWrites.add(manager);
    setBusyAction("save");
    writesChanged();
    invalidateRead();
    const edit = ++interaction.current;
    setReadError(""); setActionError(""); setConflict(false);
    const reqContext = { token, tokenOwner: owner, isAuthContextCurrent: current };
    try {
      const result = await saveModelProfile(id, input, manager, reqContext);
      if (current()) {
        setData(result);
        if (edit === interaction.current) {
          setEditRevision(result.revision ?? 0);
          setEditing(false);
        }
        toast(t("settings-modelprofiles.saved"), "ok");
        changed.current();
      }
    } catch (e) {
      if (current() && edit === interaction.current) {
        const isConflict = e instanceof ApiError && e.status === 409;
        setConflict(isConflict);
        setActionError(isConflict ? t("settings-modelprofiles.conflict") : errorText(e));
      }
    } finally {
      pendingWrites.delete(manager);
      if (current()) setBusyAction(null);
      writesChanged();
    }
  };

  const saveAndApply = async (id: string, input: ModelProfileSaveInput) => {
    if (!current() || pendingWrites.has(manager)) return;
    pendingWrites.add(manager);
    setBusyAction("save-apply");
    writesChanged();
    invalidateRead();
    const edit = ++interaction.current;
    setReadError(""); setActionError(""); setConflict(false);
    const reqContext = { token, tokenOwner: owner, isAuthContextCurrent: current };
    try {
      let saved: Profiles;
      try {
        saved = await saveModelProfile(id, input, manager, reqContext);
      } catch (e) {
        if (current() && edit === interaction.current) {
          const isConflict = e instanceof ApiError && e.status === 409;
          setConflict(isConflict);
          setActionError(isConflict ? t("settings-modelprofiles.conflict") : errorText(e));
        }
        return;
      }
      if (!current()) return;
      setData(saved);
      if (edit === interaction.current) setEditRevision(saved.revision ?? 0);
      let latestSaved = saved;
      try {
        const applied = await applyProfilePreservingPermissions(manager, id, reqContext, rolesSupported, purposes, (prepared) => {
          latestSaved = prepared;
          if (current()) {
            setData(prepared);
            if (edit === interaction.current) setEditRevision(prepared.revision ?? 0);
          }
        });
        if (current()) {
          setData(applied);
          if (edit === interaction.current) {
            setEditRevision(applied.revision ?? 0);
            setEditing(false);
            setSelected(null);
          }
          const appliedName = applied.profiles.find((p) => p.id === id)?.name || input.name;
          toast(t("settings-modelprofiles.saved_and_applied", { name: appliedName }), "ok");
          changed.current();
        }
      } catch (e) {
        if (current() && edit === interaction.current) {
          setEditRevision(latestSaved.revision ?? 0);
          setEditSyncKey((n) => n + 1);
          setActionError(t("settings-modelprofiles.apply_failed_after_save", { error: errorText(e) }));
          changed.current();
        }
      }
    } finally {
      pendingWrites.delete(manager);
      if (current()) setBusyAction(null);
      writesChanged();
    }
  };

  const capture = async (
    id: string,
    target: Pick<ModelProfile, "name" | "description">,
    options?: { keepEditing?: boolean; exitConfirm?: boolean },
  ) => {
    if (!current() || pendingWrites.has(manager)) return;
    pendingWrites.add(manager);
    setBusyAction("capture");
    writesChanged();
    invalidateRead();
    const edit = ++interaction.current;
    setReadError(""); setActionError(""); setConflict(false);
    const reqContext = { token, tokenOwner: owner, isAuthContextCurrent: current };
    const revision = options?.keepEditing ? editRevision : (data?.revision ?? 0);
    try {
      const result = await saveModelProfile(id, captureProfileInput(target, revision), manager, reqContext);
      if (current()) {
        setData(result);
        if (edit === interaction.current) {
          setEditRevision(result.revision ?? 0);
          if (options?.keepEditing) setEditSyncKey((n) => n + 1);
          if (options?.exitConfirm) setConfirmingApply(false);
        }
        toast(t("settings-modelprofiles.captured"), "ok");
        changed.current();
      }
    } catch (e) {
      if (current() && edit === interaction.current) {
        const isConflict = e instanceof ApiError && e.status === 409;
        setConflict(isConflict);
        setActionError(isConflict ? t("settings-modelprofiles.conflict_capture") : errorText(e));
      }
    } finally {
      pendingWrites.delete(manager);
      if (current()) setBusyAction(null);
      writesChanged();
    }
  };

  const captureActiveAndApply = async (activeTarget: ModelProfile, nextTarget: ModelProfile) => {
    if (!current() || pendingWrites.has(manager)) return;
    pendingWrites.add(manager);
    setBusyAction("capture-apply");
    writesChanged();
    invalidateRead();
    const edit = ++interaction.current;
    setReadError(""); setActionError(""); setConflict(false);
    const reqContext = { token, tokenOwner: owner, isAuthContextCurrent: current };
    try {
      let captured: Profiles;
      try {
        captured = await saveModelProfile(
          activeTarget.id,
          captureProfileInput(activeTarget, data?.revision ?? 0),
          manager,
          reqContext,
        );
      } catch (e) {
        if (current() && edit === interaction.current) {
          const isConflict = e instanceof ApiError && e.status === 409;
          setConflict(isConflict);
          setActionError(isConflict ? t("settings-modelprofiles.conflict_capture") : errorText(e));
        }
        return;
      }
      if (!current()) return;
      setData(captured);
      try {
        const applied = await applyProfilePreservingPermissions(manager, nextTarget.id, reqContext, rolesSupported, purposes);
        if (current()) {
          setData(applied);
          if (edit === interaction.current) {
            setConfirmingApply(false);
            setEditing(false);
            setSelected(null);
          }
          toast(t("settings-modelprofiles.captured_and_applied", { active: activeTarget.name, target: nextTarget.name }), "ok");
          changed.current();
        }
      } catch (e) {
        if (current() && edit === interaction.current) {
          setActionError(t("settings-modelprofiles.apply_failed_after_capture", { active: activeTarget.name, error: errorText(e) }));
          changed.current();
        }
      }
    } finally {
      pendingWrites.delete(manager);
      if (current()) setBusyAction(null);
      writesChanged();
    }
  };

  const isUnsupportedRouteError = (e: unknown) =>
    e instanceof ApiError && (e.status === 404 || e.status === 405);

  const resetCreateForm = () => {
    setCreateName("");
    setCreateId("");
    setCreateIdTouched(false);
    setCreateDescription("");
  };

  const openCreate = () => {
    if (busy) return;
    clearErrors();
    setSelected(null);
    setEditing(false);
    setConfirmingApply(false);
    setConfirmingDelete(false);
    setConfirmingClearAll(false);
    resetCreateForm();
    setCreating(true);
  };

  const openClearAll = () => {
    if (busy) return;
    clearErrors();
    setSelected(null);
    setEditing(false);
    setConfirmingApply(false);
    setConfirmingDelete(false);
    setCreating(false);
    setConfirmingClearAll(true);
  };

  const createProfile = async () => {
    if (!current() || pendingWrites.has(manager)) return;
    const existingIds = (data?.profiles ?? []).map((p) => p.id);
    const check = validateNewProfile(createName, createId, createDescription, existingIds);
    if (!check.ok) return;
    pendingWrites.add(manager);
    setBusyAction("create");
    writesChanged();
    invalidateRead();
    const edit = ++interaction.current;
    setReadError(""); setActionError(""); setConflict(false);
    const reqContext = { token, tokenOwner: owner, isAuthContextCurrent: current };
    try {
      const result = await saveModelProfile(
        check.id,
        captureProfileInput({ name: check.name, description: check.description }, data?.revision ?? 0),
        manager,
        reqContext,
      );
      if (current()) {
        setData(result);
        if (edit === interaction.current) {
          setCreating(false);
          resetCreateForm();
        }
        toast(t("settings-modelprofiles.created", { name: check.name }), "ok");
        changed.current();
      }
    } catch (e) {
      if (current() && edit === interaction.current) {
        if (e instanceof ApiError && e.status === 409) {
          const fresh = await load();
          if (current() && edit === interaction.current) {
            setConflict(!fresh);
            setActionError(t("settings-modelprofiles.conflict_create"));
          }
        } else {
          setActionError(errorText(e));
        }
      }
    } finally {
      pendingWrites.delete(manager);
      if (current()) setBusyAction(null);
      writesChanged();
    }
  };

  const deactivate = async () => {
    if (!current() || pendingWrites.has(manager)) return;
    pendingWrites.add(manager);
    setBusyAction("deactivate");
    writesChanged();
    invalidateRead();
    const edit = ++interaction.current;
    setReadError(""); setActionError(""); setConflict(false);
    const reqContext = { token, tokenOwner: owner, isAuthContextCurrent: current };
    try {
      const result = await deactivateModelProfile(manager, reqContext);
      if (current()) {
        setData(result);
        if (edit === interaction.current) {
          setConfirmingApply(false);
          setConfirmingDelete(false);
          setEditing(false);
          setSelected(null);
        }
        toast(t(rolesSupported ? "settings-collaborationroles.profile_deactivated" : "settings-modelprofiles.deactivated"), "ok");
        changed.current();
      }
    } catch (e) {
      if (current() && edit === interaction.current) {
        setActionError(isUnsupportedRouteError(e) ? t("settings-modelprofiles.unsupported_deactivate") : errorText(e));
      }
    } finally {
      pendingWrites.delete(manager);
      if (current()) setBusyAction(null);
      writesChanged();
    }
  };

  const removeProfile = async (target: ModelProfile) => {
    if (!current() || pendingWrites.has(manager)) return;
    pendingWrites.add(manager);
    setBusyAction("delete");
    writesChanged();
    invalidateRead();
    const edit = ++interaction.current;
    setReadError(""); setActionError(""); setConflict(false);
    const reqContext = { token, tokenOwner: owner, isAuthContextCurrent: current };
    try {
      const result = await deleteModelProfile(target.id, data?.revision, manager, reqContext);
      if (current()) {
        setData(result);
        if (edit === interaction.current) {
          setConfirmingDelete(false);
          setConfirmingApply(false);
          setEditing(false);
          setSelected(null);
        }
        toast(t("settings-modelprofiles.deleted", { name: target.name }), "ok");
        changed.current();
      }
    } catch (e) {
      if (current() && edit === interaction.current) {
        if (e instanceof ApiError && e.status === 409) {
          const fresh = await load();
          if (current() && edit === interaction.current) {
            setConflict(!fresh);
            setActionError(t("settings-modelprofiles.conflict_delete"));
          }
        } else if (e instanceof ApiError && e.status === 405) {
          setActionError(t("settings-modelprofiles.unsupported_delete"));
        } else if (e instanceof ApiError && e.status === 404) {
          const fresh = await load();
          if (current() && edit === interaction.current) {
            const stillExists = fresh?.profiles.some((p) => p.id === target.id) ?? true;
            setActionError(stillExists ? t("settings-modelprofiles.unsupported_delete") : errorText(e));
          }
        } else {
          setActionError(errorText(e));
        }
      }
    } finally {
      pendingWrites.delete(manager);
      if (current()) setBusyAction(null);
      writesChanged();
    }
  };

  const clearAll = async () => {
    if (!current() || pendingWrites.has(manager)) return;
    pendingWrites.add(manager);
    setBusyAction("clear");
    writesChanged();
    invalidateRead();
    const edit = ++interaction.current;
    setReadError(""); setActionError(""); setConflict(false);
    const reqContext = { token, tokenOwner: owner, isAuthContextCurrent: current };
    try {
      const result = await clearModelProfiles(data?.revision, manager, reqContext);
      if (current()) {
        setData(result);
        if (edit === interaction.current) {
          setConfirmingClearAll(false);
          setConfirmingDelete(false);
          setConfirmingApply(false);
          setEditing(false);
          setSelected(null);
        }
        toast(t(rolesSupported ? "settings-collaborationroles.profiles_cleared" : "settings-modelprofiles.cleared_all"), "ok");
        changed.current();
      }
    } catch (e) {
      if (current() && edit === interaction.current) {
        if (e instanceof ApiError && e.status === 409) {
          const fresh = await load();
          if (current() && edit === interaction.current) {
            setConflict(!fresh);
            setActionError(t("settings-modelprofiles.conflict_clear"));
          }
        } else if (isUnsupportedRouteError(e)) {
          setActionError(t("settings-modelprofiles.unsupported_clear"));
        } else {
          setActionError(errorText(e));
        }
      }
    } finally {
      pendingWrites.delete(manager);
      if (current()) setBusyAction(null);
      writesChanged();
    }
  };

  const reloadForEdit = async () => {
    clearErrors();
    const fresh = await load();
    if (fresh && current()) {
      setEditRevision(fresh.revision ?? 0);
      setEditSyncKey((n) => n + 1);
    }
  };

  const reloadForDetail = async () => {
    clearErrors();
    await load();
  };

  const clearErrors = () => { interaction.current++; setReadError(""); setActionError(""); setConflict(false); };
  const closeDialog = () => {
    if (busy) return;
    setConfirmingApply(false);
    setConfirmingDelete(false);
    setEditing(false);
    setSelected(null);
    clearErrors();
  };
  const closeCreateDialog = () => {
    if (busy) return;
    setCreating(false);
    resetCreateForm();
    clearErrors();
  };
  const closeClearAllDialog = () => {
    if (busy) return;
    setConfirmingClearAll(false);
    clearErrors();
  };
  const startEditing = () => {
    clearErrors();
    setConfirmingApply(false);
    setConfirmingDelete(false);
    setEditRevision(data?.revision ?? 0);
    setEditSyncKey((n) => n + 1);
    setEditing(true);
  };

  const error = actionError || readError;
  const profiles = data?.profiles ?? [];
  const hasProfiles = profiles.length > 0;
  const hasRollbacks = Boolean(data?.rollback || (data?.rollbacks?.length ?? 0) > 0);
  const canClearAll = hasProfiles || hasRollbacks;
  const existingIds = profiles.map((p) => p.id);
  const createValidation = validateNewProfile(createName, createId, createDescription, existingIds);
  const profile = profiles.find((p) => p.id === selected);
  const activeProfile = data?.active ? profiles.find((p) => p.id === data.active) : undefined;
  useEffect(() => {
    activeProfileChanged.current?.(activeProfile);
  }, [activeProfile]);
  const drift = profile ? profileApplyDrift(profile, activeProfile) : null;
  const pinnedOverrides = unchangedPinnedOverrides(purposes ?? [], profile?.purposes);
  const dialogOpen = Boolean(profile || creating || confirmingClearAll);
  const tiers = Object.entries(profile?.tiers ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const purposeEntries = Object.entries(profile?.purposes ?? {}).sort(([a], [b]) => {
    const ai = (PROFILE_CATEGORY_IDS as readonly string[]).indexOf(a);
    const bi = (PROFILE_CATEGORY_IDS as readonly string[]).indexOf(b);
    if (ai >= 0 && bi >= 0) return ai - bi;
    if (ai >= 0) return -1;
    if (bi >= 0) return 1;
    return a.localeCompare(b);
  });
  const launcherEntries = Object.entries(profile?.launchers ?? {}).sort(([a], [b]) => a.localeCompare(b));
  const names = namesFromProviders(providers);
  const describedTargetChanges = (drift?.targetChanges ?? []).map((change) => describeChange(change, profile, purposes, providers, names));
  const describedActiveDrift = (drift?.activeDrift ?? []).map((change) => describeChange(change, undefined, purposes, providers, names));

  const requestApply = () => {
    if (!profile || busy) return;
    if (drift?.hasDrift) {
      clearErrors();
      setConfirmingApply(true);
      return;
    }
    void apply(profile.id);
  };

  if (!data && !error) return null; // old hubs do not expose profiles

  const errorBanner = error ? (
    <div className="flex flex-wrap items-center justify-between gap-2">
      <p role="alert" data-testid="profile-action-error" className="min-w-0 flex-1 text-label text-red">{error}</p>
      {conflict && (
        <Button tone="secondary" size="sm" disabled={busy} onClick={() => void reloadForDetail()}>
          {t("settings-modelprofiles.reload")}
        </Button>
      )}
    </div>
  ) : null;

  const dialogTitle = !profile
    ? ""
    : editing
      ? t("settings-modelprofiles.edit_title", { name: profile.name })
      : confirmingDelete
        ? t("settings-modelprofiles.confirm_delete_title", { name: profile.name })
        : confirmingApply
          ? t("settings-modelprofiles.confirm_apply_title", { name: profile.name })
          : profile.name;

  const dialogFooter = !profile || editing ? undefined : confirmingDelete ? (
    <div data-testid="profile-delete-confirm-footer" className="flex w-full flex-col gap-2">
      {errorBanner}
      <div className="flex items-center justify-end gap-2">
        <Button
          tone="quiet"
          disabled={busy}
          onClick={() => { setConfirmingDelete(false); clearErrors(); }}
        >
          {t("common.cancel")}
        </Button>
        <Button
          tone="danger"
          testId="profile-delete-confirm"
          busy={busyAction === "delete"}
          disabled={busy}
          onClick={() => void removeProfile(profile)}
        >
          {t("settings-modelprofiles.delete_confirm")}
        </Button>
      </div>
    </div>
  ) : confirmingApply ? (
    <div data-testid="profile-confirm-footer" className="flex w-full flex-col gap-2">
      {errorBanner}
      <div className="flex flex-col gap-1.5">
        {drift?.canCaptureActiveFirst && activeProfile ? (
          drift.hasActiveDrift ? (
            <>
              <Button
                tone="primary"
                className="w-full"
                testId="profile-capture-and-apply"
                busy={busyAction === "capture-apply"}
                disabled={busy}
                onClick={() => void captureActiveAndApply(activeProfile, profile)}
              >
                <span className="truncate">{t("settings-modelprofiles.capture_active_first", { name: activeProfile.name })}</span>
              </Button>
              <Button
                tone="secondary"
                className="w-full"
                testId="profile-apply-direct"
                busy={busyAction === "apply"}
                disabled={busy}
                onClick={() => void apply(profile.id)}
              >
                {t("settings-modelprofiles.apply_directly")}
              </Button>
            </>
          ) : (
            <>
              <Button
                tone="primary"
                className="w-full"
                testId="profile-apply-direct"
                busy={busyAction === "apply"}
                disabled={busy}
                onClick={() => void apply(profile.id)}
              >
                {t("settings-modelprofiles.apply_directly")}
              </Button>
              <Button
                tone="secondary"
                className="w-full"
                testId="profile-capture-and-apply"
                busy={busyAction === "capture-apply"}
                disabled={busy}
                onClick={() => void captureActiveAndApply(activeProfile, profile)}
              >
                <span className="truncate">{t("settings-modelprofiles.capture_active_first", { name: activeProfile.name })}</span>
              </Button>
            </>
          )
        ) : profile.active ? (
          <>
            <Button
              tone="primary"
              className="w-full"
              testId="profile-confirm-capture"
              busy={busyAction === "capture"}
              disabled={busy}
              onClick={() => void capture(profile.id, profile, { exitConfirm: true })}
            >
              {t("settings-modelprofiles.capture_from_current")}
            </Button>
            <Button
              tone="secondary"
              className="w-full"
              testId="profile-apply-direct"
              busy={busyAction === "apply"}
              disabled={busy}
              onClick={() => void apply(profile.id)}
            >
              {t("settings-modelprofiles.apply_directly")}
            </Button>
          </>
        ) : (
          <Button
            tone="primary"
            className="w-full"
            testId="profile-apply-direct"
            busy={busyAction === "apply"}
            disabled={busy}
            onClick={() => void apply(profile.id)}
          >
            {t("settings-modelprofiles.apply_directly")}
          </Button>
        )}
        <Button
          tone="quiet"
          className="w-full"
          disabled={busy}
          onClick={() => { setConfirmingApply(false); clearErrors(); }}
        >
          {t("common.cancel")}
        </Button>
      </div>
    </div>
  ) : (
    <div className="flex w-full flex-col gap-2">
      {errorBanner}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Button
          tone="quiet"
          className="text-red enabled:hover:text-red"
          testId="profile-delete-button"
          disabled={busy}
          onClick={() => { clearErrors(); setConfirmingDelete(true); }}
        >
          {t("settings-modelprofiles.delete")}
        </Button>
        <div className="flex items-center gap-2">
          <Button tone="quiet" disabled={busy} onClick={closeDialog}>{t("common.cancel")}</Button>
          <Button tone="secondary" disabled={busy} onClick={startEditing}>{t("settings-modelprofiles.edit")}</Button>
          <Button tone="primary" busy={busyAction === "apply"} disabled={busy} onClick={requestApply}>{t("settings-modelprofiles.apply")}</Button>
        </div>
      </div>
    </div>
  );

  const groupRight = (canClearAll || hasProfiles) ? (
    <div className="flex items-center gap-1">
      {canClearAll && (
        <Button
          tone="quiet"
          size="sm"
          testId="profile-clear-all-button"
          disabled={busy}
          onClick={openClearAll}
        >
          {t("settings-modelprofiles.clear_all")}
        </Button>
      )}
      {hasProfiles && (
        <Button
          tone="secondary"
          size="sm"
          icon="plus"
          testId="profile-create-button"
          disabled={busy || profiles.length >= MAX_MODEL_PROFILES}
          onClick={openCreate}
        >
          {t("settings-modelprofiles.new_profile")}
        </Button>
      )}
    </div>
  ) : undefined;

  const optionalProfilesHint = t("settings-collaborationroles.optional_profiles");
  const deactivateHint = t(rolesSupported ? "settings-collaborationroles.profile_deactivate" : "settings-modelprofiles.deactivate_hint");
  const groupFooter = hasProfiles ? [
    t("settings-modelprofiles.footer"),
    data && !data.active && (rolesSupported ? optionalProfilesHint : t("settings-modelprofiles.none_active")),
  ].filter(Boolean).join(" ") : undefined;

  return <>
    <Group anchor="model-profiles" title={t("settings-modelprofiles.title")} right={groupRight} footer={groupFooter}>
      {data && !hasProfiles ? (
        <Row
          label={t("settings-modelprofiles.empty_title")}
          hint={rolesSupported ? optionalProfilesHint : t("settings-modelprofiles.empty_hint")}
          wrapHint
          stackOnNarrow
        >
          <Button
            tone="primary"
            size="sm"
            icon="plus"
            testId="profile-create-button"
            disabled={busy}
            onClick={openCreate}
          >
            {t("settings-modelprofiles.create")}
          </Button>
        </Row>
      ) : (
        profiles.map((p) => {
          const healthState = fleetHealth ? evaluateProfileBlocked(p, fleetHealth) : "ok";
          return (
            <Row key={p.id} label={p.name} hint={p.description} onClick={() => { setSelected(p.id); setEditing(false); setConfirmingApply(false); setConfirmingDelete(false); clearErrors(); }}>
              {healthState === "all_blocked" && (
                <Pill tone="red" size="sm" data-profile-health="blocked">
                  {t("settings-modelprofiles.channel_unavailable")}
                </Pill>
              )}
              {healthState === "some_blocked" && (
                <Pill tone="orange" size="sm" data-profile-health="partial">
                  {t("settings-modelprofiles.some_channels_unavailable")}
                </Pill>
              )}
              {p.active && <Pill>{t("settings-modelprofiles.active")}</Pill>}
              {!p.active && p.trial && (
                <span className="shrink-0 whitespace-nowrap text-submeta text-ink-3">
                  {t("settings-modelprofiles.trial_summary", {
                    days: p.trial.days,
                    dispatches: p.trial.dispatches,
                    would_switch: p.trial.would_switch,
                  })}
                </span>
              )}
            </Row>
          );
        })
      )}
      {data?.active && (
        <Row
          label={t("settings-modelprofiles.deactivate_row_title", { name: activeProfile?.name ?? data.active })}
          hint={deactivateHint}
          wrapHint
          stackOnNarrow
        >
          <Button
            tone="secondary"
            size="sm"
            testId="profile-deactivate-row-button"
            busy={busyAction === "deactivate"}
            disabled={busy}
            onClick={() => void deactivate()}
          >
            {t("settings-modelprofiles.deactivate")}
          </Button>
        </Row>
      )}
      {data?.rollback && (
        <Row label={t("settings-modelprofiles.rollback")} hint={data.rollback.to || t("settings-modelprofiles.custom")}>
          <Button tone="quiet" busy={busyAction === "rollback"} disabled={busy} onClick={() => void apply()}>{t("settings-modelprofiles.rollback")}</Button>
        </Row>
      )}
    </Group>
    {!dialogOpen && error && <p role="alert" className="mb-4 text-meta text-red">{error}</p>}
    <Dialog
      open={!!profile}
      width={editing ? 560 : 480}
      title={dialogTitle}
      onClose={closeDialog}
      footer={dialogFooter}
    >
      {profile && editing ? (
        <Suspense fallback={<Loading />}>
          <ModelProfileEditor
            manager={manager}
            profile={profile}
            revision={editRevision}
            syncKey={editSyncKey}
            purposes={purposes}
            providers={providers}
            rolesSupported={rolesSupported}
            busy={busy}
            saving={busyAction === "save"}
            savingAndApplying={busyAction === "save-apply"}
            capturing={busyAction === "capture"}
            error={error}
            conflict={conflict}
            onSave={(input) => save(profile.id, input)}
            onSaveAndApply={(input) => saveAndApply(profile.id, input)}
            onCapture={() => capture(profile.id, profile, { keepEditing: true })}
            onDelete={() => { clearErrors(); setEditing(false); setConfirmingDelete(true); }}
            onReload={reloadForEdit}
            onCancel={() => { setEditing(false); clearErrors(); }}
          />
        </Suspense>
      ) : profile && confirmingDelete ? (
        <div data-testid="model-profile-delete-confirm" className="flex flex-col gap-3">
          <p className="text-label leading-relaxed text-ink-2">
            {profile.active
              ? t(rolesSupported ? "settings-collaborationroles.profile_delete_active" : "settings-modelprofiles.confirm_delete_active", { name: profile.name })
              : t("settings-modelprofiles.confirm_delete_inactive", { name: profile.name })}
          </p>
        </div>
      ) : profile && confirmingApply ? (
        <div data-testid="model-profile-apply-confirm" className="flex flex-col gap-3">
          {describedTargetChanges.length > 0 ? (
            <>
              <p className="text-label leading-relaxed text-ink-2">
                {profile.active
                  ? t("settings-modelprofiles.confirm_reapply_intro", { name: profile.name })
                  : t("settings-modelprofiles.confirm_apply_intro", { name: profile.name })}
              </p>
              <ul data-testid="profile-apply-drift-list" className="flex flex-col gap-1.5">
                {describedTargetChanges.map(({ key, label, target }) => (
                  <li key={key} className="flex items-baseline justify-between gap-2 rounded-control bg-field px-3 py-2 text-label">
                    <span className="shrink-0 font-medium text-ink">{label}</span>
                    {target && <span className="min-w-0 truncate text-right text-ink-3">{target}</span>}
                  </li>
                ))}
              </ul>
            </>
          ) : activeProfile && describedActiveDrift.length > 0 ? (
            <p className="text-label leading-relaxed text-ink-2">
              {t("settings-modelprofiles.confirm_switch_active_drift_only", { active: activeProfile.name, target: profile.name })}
            </p>
          ) : null}

          {drift?.canCaptureActiveFirst && activeProfile && (
            drift.hasActiveDrift ? (
              <div data-testid="profile-active-drift-notice" className="flex flex-col gap-2 rounded-control bg-inset px-3 py-2.5 text-label text-ink-2">
                <p className="leading-relaxed">
                  {t("settings-modelprofiles.confirm_active_drift", { active: activeProfile.name })}
                </p>
                <ul className="flex flex-wrap gap-1.5">
                  {describedActiveDrift.map(({ key, label }) => (
                    <li key={key} className="rounded-control bg-field px-2 py-0.5 text-submeta text-ink-2">{label}</li>
                  ))}
                </ul>
              </div>
            ) : (
              <p className="text-submeta text-ink-3">
                {t("settings-modelprofiles.confirm_capture_active_hint", { active: activeProfile.name })}
              </p>
            )
          )}

          {pinnedOverrides.length > 0 && (
            <p data-testid="profile-apply-pinned-notice" className="rounded-control bg-inset px-3 py-2 text-submeta text-ink-2">
              {t("settings-modelprofiles.apply_pinned_notice", { names: pinnedOverrides.map((p) => p.name).join(" · ") })}
            </p>
          )}
        </div>
      ) : profile ? (
        <>
          {profile.description && <p className="mb-3 text-label text-ink-3">{profile.description}</p>}
          {profile.active && (
            <div data-testid="model-profile-active-banner" className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-control bg-inset px-3 py-2.5 text-label text-ink-2">
              <div className="min-w-0 flex-1">
                <div className="mb-1 flex items-center gap-2">
                  <Pill>{t("settings-modelprofiles.active")}</Pill>
                </div>
                <p className="leading-relaxed">{deactivateHint}</p>
              </div>
              <Button
                tone="secondary"
                size="sm"
                testId="profile-deactivate-button"
                busy={busyAction === "deactivate"}
                disabled={busy}
                onClick={() => void deactivate()}
              >
                {t("settings-modelprofiles.deactivate")}
              </Button>
            </div>
          )}
          <p className="mb-2 text-label text-ink-3">{t("settings-modelprofiles.changes", { count: profile.changes.length })}</p>
          {describedTargetChanges.length > 0 && (
            <ul data-testid="model-profile-changes" className="mb-3 flex flex-wrap gap-1.5">
              {describedTargetChanges.map(({ key, label }) => (
                <li key={key} className="rounded-control bg-field px-2 py-0.5 text-submeta text-ink-2">{label}</li>
              ))}
            </ul>
          )}
          {!profile.active && profile.trial && (
            <div data-testid="model-profile-trial" className="mb-4 rounded-control bg-inset px-3 py-2 text-label">
              <p className="text-ink">
                {t("settings-modelprofiles.trial_summary", {
                  days: profile.trial.days,
                  dispatches: profile.trial.dispatches,
                  would_switch: profile.trial.would_switch,
                })}
              </p>
              <p className="mt-0.5 text-submeta text-ink-3">{t("settings-modelprofiles.trial_definition")}</p>
            </div>
          )}
          <div className="mb-4 flex flex-col gap-2 rounded-control bg-inset px-3 py-2.5 text-label text-ink-2">
            <p className="leading-relaxed">
              {profile.active && profile.changes.length > 0
                ? t("settings-modelprofiles.active_drift")
                : t(rolesSupported ? "settings-collaborationroles.profile_capture" : "settings-modelprofiles.capture_hint")}
            </p>
            <div>
              <Button
                tone="secondary"
                size="sm"
                testId="profile-capture-button"
                busy={busyAction === "capture"}
                disabled={busy}
                onClick={() => void capture(profile.id, profile)}
              >
                {t("settings-modelprofiles.capture_from_current")}
              </Button>
            </div>
          </div>

          <p className="mb-1.5 text-label font-semibold text-ink-2">{t(rolesSupported ? "settings-collaborationroles.title" : "settings-modelprofiles.tiers")}</p>
          {tiers.length ? (
            <ul data-testid="model-profile-tiers" className="mb-4 flex flex-col gap-1.5">
              {tiers.map(([name, x]) => {
                // the launcher by its display name, its startup ID after it in small mono (#5029); an rc alias by its ID
                const multiCandidates = x.candidates && x.candidates.length > 1 ? x.candidates : null;
                const tr = profile.tiers_resolved?.[name];
                const label = rolesSupported ? `@${x.display_name || name}` : name;
                const tierBlocked = fleetHealth
                  ? evaluateTierBlocked(x.candidates, x.launcher || x.channel || providerToLauncherName(tr?.provider), fleetHealth)
                  : false;
                const renderCandidate = (c: { launcher: string; model?: string; effort?: string; orchestrator?: { planner?: string; executor?: string }; speed?: string }, isPrimary = false) => {
                  const l = namedLauncher(c.launcher, names);
                  const id = providerIdNote(l);
                  const speed = c.speed === "fast" || c.speed === "ultrafast" ? c.speed : "";
                  const resolvedModel = !c.model && isPrimary ? resolvedModelDisplay(tr) : "";
                  const modelText = c.model || (resolvedModel ? t("settings-modelprofiles.purpose_follow_resolved", { detail: resolvedModel }) : "");
                  const isOrch = isOrchestratorModelId(c.model || (isPrimary ? tr?.model : ""));
                  const orchText = formatOrchestratorSummary(c.orchestrator ?? (isPrimary ? tr?.orchestrator : undefined), [], {
                    planner: t("settings-modelconfiguration.orchestrator_planner_short"),
                    executor: t("settings-modelconfiguration.orchestrator_executor_short"),
                  });
                  const effortText = isOrch ? "" : (c.effort || (isPrimary && tr?.effort ? effortTitle(tr.effort) : ""));
                  return (
                    <>
                      {providerTitle(l)}
                      {id && <> <span className="font-mono text-submeta">{id}</span></>}
                      {[modelText, orchText, effortText, speed].filter(Boolean).map((v) => ` · ${v}`).join("")}
                    </>
                  );
                };
                return (
                  <li key={name} className="rounded-control bg-field px-3 py-2 text-label">
                    {multiCandidates ? (
                      <>
                        <div className="flex min-w-0 flex-wrap items-baseline gap-2">
                          <span className="min-w-0 break-words font-mono text-ink">{label}</span>
                          {tierBlocked && (
                            <Pill tone="red" size="sm" data-tier-health="blocked">
                              {t("settings-modelprofiles.channel_unavailable")}
                            </Pill>
                          )}
                          {x.aliases && x.aliases.length > 0 && (
                            <span data-testid="model-profile-tier-aliases" className="text-submeta text-ink-3">
                              {t("settings-modelprofiles.tier_aliases_inline", { aliases: x.aliases.join(", ") })}
                            </span>
                          )}
                        </div>
                        <ol className="mt-1 flex flex-col gap-0.5 text-ink-3">
                          {multiCandidates.map((cand, ci) => (
                            <li key={ci} className="min-w-0 [overflow-wrap:anywhere]">
                              <span className="mr-1.5 font-mono text-submeta text-ink-2">{ci + 1}.</span>
                              {renderCandidate(cand, ci === 0)}
                            </li>
                          ))}
                        </ol>
                      </>
                    ) : (
                      <>
                        <div className="flex min-w-0 flex-wrap items-baseline gap-2">
                          <span className="min-w-0 break-words font-mono text-ink">{label}</span>
                          {tierBlocked && (
                            <Pill tone="red" size="sm" data-tier-health="blocked">
                              {t("settings-modelprofiles.channel_unavailable")}
                            </Pill>
                          )}
                          <span className="min-w-0 [overflow-wrap:anywhere] text-ink-3">
                            {renderCandidate(x, true)}
                          </span>
                        </div>
                        {x.aliases && x.aliases.length > 0 && (
                          <p data-testid="model-profile-tier-aliases" className="mt-0.5 text-submeta text-ink-3">
                            {t("settings-modelprofiles.tier_aliases_inline", { aliases: x.aliases.join(", ") })}
                          </p>
                        )}
                      </>
                    )}
                    {tr?.origin_label && <p className="mt-0.5 text-submeta text-ink-3">{tr.origin_label}</p>}
                    {tr?.warning && <p className="mt-0.5 text-submeta text-red">{tr.warning}</p>}
                    {x.description && <p className="mt-0.5 text-ink-2">{x.description}</p>}
                  </li>
                );
              })}
            </ul>
          ) : (
            <p className="mb-4 text-label text-ink-3">{t(rolesSupported ? "settings-collaborationroles.profile_empty" : "settings-modelprofiles.no_tiers")}</p>
          )}

          <p className="mb-1.5 text-label font-semibold text-ink-2">{t("settings-modelprofiles.purposes_section")}</p>
          {purposeEntries.length ? (
            <ul data-testid="model-profile-purposes" className="mb-4 flex flex-col gap-1.5">
              {purposeEntries.map(([id, b]) => {
                const pr = profile.purposes_resolved?.[id];
                const resolvedDetail = pr
                  ? [
                      !b.provider ? resolvedProviderDisplay(pr, providers) : "",
                      !b.model ? resolvedModelDisplay(pr) : "",
                      !isOrchestratorModelId(pr.model) && !b.effort && pr.effort ? effortTitle(pr.effort) : "",
                    ].filter(Boolean).join(" · ")
                  : "";
                const providerLabel = b.provider
                  ? (providerName(b.provider, providers) ?? b.provider)
                  : resolvedDetail
                    ? t("settings-modelprofiles.purpose_follow_resolved", { detail: resolvedDetail })
                    : t("settings-modelprofiles.purpose_follow_default");
                const isOrch = isOrchestratorModelId(b.model || pr?.model);
                const orchText = formatOrchestratorSummary(b.orchestrator ?? pr?.orchestrator, [], {
                  planner: t("settings-modelconfiguration.orchestrator_planner_short"),
                  executor: t("settings-modelconfiguration.orchestrator_executor_short"),
                });
                const summary = [
                  providerLabel,
                  b.model || (b.provider && pr ? resolvedModelDisplay(pr) : ""),
                  orchText,
                  !isOrch && ((b.effort && effortTitle(b.effort)) || (b.provider && pr?.effort ? effortTitle(pr.effort) : "")),
                ].filter(Boolean).join(" · ");
                const target = pr?.warning_target || pr?.jump_target;
                const parsedTarget = parseJumpTarget(target);
                return (
                  <li key={id} className="rounded-control bg-field px-3 py-2 text-label">
                    <div className="flex items-baseline justify-between gap-2">
                      <span className="shrink-0 font-medium text-ink">{purposeLabel(id, purposes)}</span>
                      <span className="min-w-0 truncate text-right text-ink-3">{summary}</span>
                    </div>
                    {pr?.origin_label && <p className="mt-0.5 text-submeta text-ink-3">{pr.origin_label}</p>}
                    {pr?.warning && (
                      <div className="mt-1 flex flex-wrap items-center gap-2 text-submeta text-red">
                        <span>{pr.warning}</span>
                        {onJump && parsedTarget && (
                          <button
                            type="button"
                            onClick={() => { closeDialog(); onJump(target!); }}
                            className="shrink-0 whitespace-nowrap font-medium text-accent-ink hover:underline"
                          >
                            {t(parsedTarget.kind === "purpose" ? "settings-modelconfiguration.jump_purpose" : parsedTarget.kind === "providers" ? "settings-modelconfiguration.jump_providers" : "settings-modelconfiguration.jump_agent", parsedTarget.kind === "agent" ? { agent: parsedTarget.tab } : undefined)}
                          </button>
                        )}
                      </div>
                    )}
                  </li>
                );
              })}
            </ul>
          ) : (
            <p className="mb-4 text-label text-ink-3">{t("settings-modelprofiles.no_purposes")}</p>
          )}

          <p className="mb-1.5 text-label font-semibold text-ink-2">{t("settings-modelprofiles.launchers_section")}</p>
          {launcherEntries.length ? (
            <ul data-testid="model-profile-launchers" className="mb-2 flex flex-col gap-1.5">
              {launcherEntries.map(([name, fields]) => {
                const l = namedLauncher(name, names);
                const id = providerIdNote(l);
                const items = LAUNCHER_MODEL_FIELDS.filter((f) => fields[f] !== undefined).map((f) => ({
                  field: f,
                  value: fields[f]!,
                }));
                return (
                  <li key={name} className="rounded-control bg-field px-3 py-2 text-label">
                    <div className="font-medium text-ink">
                      {providerTitle(l)}
                      {id && <> <span className="font-mono text-submeta text-ink-3">{id}</span></>}
                    </div>
                    <div className="mt-1 flex flex-col gap-0.5 text-submeta text-ink-3">
                      {items.map(({ field, value }) => (
                        <div key={field} className="flex items-baseline justify-between gap-2">
                          <span>{t(`settings-modelprofiles.field_${field}`)}</span>
                          <span className="min-w-0 truncate font-mono text-ink-2">
                            {value === "" ? t("settings-modelprofiles.clear_on_switch") : field === "effort" ? effortTitle(value) : value}
                          </span>
                        </div>
                      ))}
                    </div>
                  </li>
                );
              })}
            </ul>
          ) : (
            <p className="mb-2 text-label text-ink-3">{t("settings-modelprofiles.no_launchers")}</p>
          )}
        </>
      ) : null}
    </Dialog>
    <Dialog
      open={creating}
      width={480}
      title={t("settings-modelprofiles.create_title")}
      onClose={closeCreateDialog}
      footer={
        <div data-testid="profile-create-footer" className="flex w-full flex-col gap-2">
          {errorBanner}
          <div className="flex items-center justify-end gap-2">
            <Button tone="quiet" disabled={busy} onClick={closeCreateDialog}>
              {t("common.cancel")}
            </Button>
            <Button
              tone="primary"
              testId="profile-create-submit"
              busy={busyAction === "create"}
              disabled={busy || !createValidation.ok}
              onClick={() => void createProfile()}
            >
              {t("settings-modelprofiles.create")}
            </Button>
          </div>
        </div>
      }
    >
      <div data-testid="model-profile-create-dialog" className="flex flex-col gap-3">
        <p className="rounded-control bg-inset px-3 py-2.5 text-label leading-relaxed text-ink-2">
          {t(rolesSupported ? "settings-collaborationroles.profile_create" : "settings-modelprofiles.create_note")}
        </p>
        <label className="block">
          <span className="mb-1 block text-label font-medium text-ink-2">{t("settings-modelprofiles.name")}</span>
          <input
            aria-label={t("settings-modelprofiles.name")}
            className={settingsInputClass}
            value={createName}
            maxLength={MAX_PROFILE_NAME}
            disabled={busy}
            placeholder={t("settings-modelprofiles.name_placeholder")}
            onChange={(e) => {
              const nextName = e.target.value;
              setCreateName(nextName);
              if (!createIdTouched) {
                setCreateId(nextName.trim() ? suggestProfileId(nextName, existingIds) : "");
              }
            }}
          />
        </label>
        <label className="block">
          <span className="mb-1 block text-label font-medium text-ink-2">{t("settings-modelprofiles.profile_id")}</span>
          <input
            aria-label={t("settings-modelprofiles.profile_id")}
            className={`${settingsInputClass} font-mono`}
            value={createId}
            maxLength={32}
            disabled={busy}
            spellCheck={false}
            autoComplete="off"
            placeholder={t("settings-modelprofiles.profile_id_placeholder")}
            onChange={(e) => {
              setCreateId(e.target.value);
              setCreateIdTouched(true);
            }}
          />
          {!createValidation.ok && createValidation.idError && (createId.trim().length > 0 || createIdTouched) ? (
            <span role="alert" data-testid="profile-create-id-error" className="mt-1 block text-submeta text-red">
              {createValidation.idError}
            </span>
          ) : (
            <span className="mt-1 block text-submeta text-ink-3">{t("settings-modelprofiles.profile_id_hint")}</span>
          )}
        </label>
        <label className="block">
          <span className="mb-1 block text-label font-medium text-ink-2">{t("settings-modelprofiles.description")}</span>
          <input
            aria-label={t("settings-modelprofiles.description")}
            className={settingsInputClass}
            value={createDescription}
            maxLength={MAX_PROFILE_DESCRIPTION}
            disabled={busy}
            placeholder={t("settings-modelprofiles.description_placeholder")}
            onChange={(e) => setCreateDescription(e.target.value)}
          />
        </label>
      </div>
    </Dialog>
    <Dialog
      open={confirmingClearAll}
      width={480}
      title={t("settings-modelprofiles.confirm_clear_all_title")}
      onClose={closeClearAllDialog}
      footer={
        <div data-testid="profile-clear-all-footer" className="flex w-full flex-col gap-2">
          {errorBanner}
          <div className="flex items-center justify-end gap-2">
            <Button tone="quiet" disabled={busy} onClick={closeClearAllDialog}>
              {t("common.cancel")}
            </Button>
            <Button
              tone="danger"
              testId="profile-clear-all-confirm"
              busy={busyAction === "clear"}
              disabled={busy}
              onClick={() => void clearAll()}
            >
              {t("settings-modelprofiles.clear_all_confirm")}
            </Button>
          </div>
        </div>
      }
    >
      <div data-testid="model-profile-clear-all-confirm" className="flex flex-col gap-3">
        <p className="text-label leading-relaxed text-ink-2">
          {hasProfiles
            ? t(rolesSupported ? "settings-collaborationroles.profile_clear" : "settings-modelprofiles.confirm_clear_all_body", { count: profiles.length })
            : t("settings-modelprofiles.confirm_clear_all_rollbacks_only")}
        </p>
      </div>
    </Dialog>
  </>;
}
