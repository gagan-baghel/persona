// Interactive editor for a ModelProfile (name, description, purpose bindings, managed launcher overrides,
// and Agent presets/tiers). Lazy-loaded from ModelProfiles so it stays out of Settings' initial chunk.
import { useEffect, useMemo, useRef, useState } from "react";
import { agentId } from "../../lib/agent-kind";
import { RouteAxisFields } from "../../ui/RouteAxisFields";
import { t } from "../../i18n";
import { api } from "../../lib/api";
import { launcherBindingState, useCanonicalLauncherBinding } from "../../lib/launcher-model-binding";
import { takesEffort } from "../../lib/launcher-models";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import type { ModelBinding, ModelProvider, ModelPurpose, ResolvedBinding } from "../../lib/model-config";
import { chooseProvider, effortOffered, modelConfiguration, resolvedEffortFallback, resolvedModelDisplay, resolvedProviderDisplay } from "../../lib/model-config-execution";
import { OrchestratorPickers } from "./OrchestratorPickers";
import { formatOrchestratorSummary, isOrchestratorModelId, resolveOrchestratorRoleDefaults } from "../../lib/orchestrator-models";
import {
  draftToProfileInput,
  isProfileDraftDirty,
  profileDraftProblems,
  profileDraftTierCount,
  profileLauncherAgent,
  profileLauncherEfforts,
  profilePurposeEfforts,
  profileToDraft,
  type CandidateDraftEntry,
  type LauncherDraftEntry,
  type ProfileDraft,
  type PurposeDraftEntry,
  type TierDraftEntry,
} from "../../lib/model-profile-editor";
import {
  LAUNCHER_EXTRA_MODEL_FIELDS,
  MAX_MODEL_TIERS,
  MAX_PROFILE_DESCRIPTION,
  MAX_PROFILE_NAME,
  MAX_TIER_CANDIDATES,
  MAX_TIER_DESCRIPTION,
  modelProfileCandidates,
  type LauncherModelField,
  type ModelProfile,
  type ModelProfileCandidates,
  type ModelProfileCandidateStatus,
  type ModelProfileSaveInput,
} from "../../lib/model-profiles";
import { namedLauncher, namesFromProviders, providerIdNote, providerLabel, providerTitle, type Named } from "../../lib/provider-names";
import type { ProviderView } from "../../lib/providers";
import { effortTitle } from "../../lib/session-actions";
import { Button, cx, Switch } from "../../ui/atoms";
import { DisclosureSection } from "../../ui/DisclosureSection";
import { useAnyBlocked } from "../../lib/execution";
import { ExecutionCheck } from "../execution/ExecutionCheck";
import {
  ApiModelSelect,
  LauncherModelSelect,
  pickerInputClass,
  ProfileEffortSelect,
  ProviderSelect,
  useDiscoveredApiModels,
  useLauncherModels,
} from "./ModelBindingPickers";

interface ManagedLauncherInfo extends ProviderView {
  source?: string;
}

const UNSET_EFFORT = "__unset__";

function fallbackCategoryPurpose(id: string): ModelPurpose {
  const isLauncher = id === "assistant" || id === "agent.new";
  return {
    id,
    category_id: id,
    name: categoryTitle(id),
    group: "",
    kind: isLauncher ? "launcher" : "api",
    override: {},
    effective: {},
    revision: 0,
    fields: ["provider", "model", "effort"],
  };
}

export function categoryTitle(id: string, purposes?: ModelPurpose[]): string {
  if (id === "agent.new") return t("newagent.title");
  const found = purposes?.find((p) => p.id === id);
  if (found?.name) return found.name;
  const map: Record<string, string> = {
    assistant: t("settings-modelprofiles.cat_assistant"),
    "agent.new": t("settings-modelprofiles.cat_agent_new"),
    kb: t("settings-modelprofiles.cat_kb"),
    "inbox.triage": t("settings-modelprofiles.cat_inbox_triage"),
    "agent.delegate": t("settings-modelprofiles.cat_agent_delegate"),
    translate: t("settings-modelprofiles.cat_translate"),
  };
  return map[id] ?? id;
}

export function ModelProfileEditor({
  manager,
  profile,
  revision,
  syncKey = 0,
  purposes: propPurposes,
  providers: propProviders,
  rolesSupported,
  busy,
  saving,
  savingAndApplying,
  capturing,
  error,
  conflict,
  onSave,
  onSaveAndApply,
  onCapture,
  onDelete,
  onReload,
  onCancel,
}: {
  manager: string;
  profile: ModelProfile;
  revision: number;
  syncKey?: number;
  purposes?: ModelPurpose[];
  providers?: ModelProvider[];
  rolesSupported?: boolean;
  busy: boolean;
  saving?: boolean;
  savingAndApplying?: boolean;
  capturing?: boolean;
  error: string;
  conflict: boolean;
  onSave: (input: ModelProfileSaveInput) => Promise<void>;
  onSaveAndApply?: (input: ModelProfileSaveInput) => Promise<void>;
  onCapture?: () => Promise<void>;
  onDelete?: () => void;
  onReload: () => Promise<void>;
  onCancel: () => void;
}) {
  const [fetchedPurposes, setFetchedPurposes] = useState<ModelPurpose[] | undefined>(undefined);
  const [fetchedProviders, setFetchedProviders] = useState<ModelProvider[] | undefined>(undefined);
  const [managedLaunchers, setManagedLaunchers] = useState<ManagedLauncherInfo[]>([]);
  const [candidateStatus, setCandidateStatus] = useState<ModelProfileCandidates | null>(null);
  const [addingLauncher, setAddingLauncher] = useState("");
  const tierCounter = useRef(0);

  const purposes = propPurposes ?? fetchedPurposes ?? [];
  const providers = propProviders ?? fetchedProviders ?? [];

  // Fetch /model-config only when the parent did not already pass purposes and providers.
  useEffect(() => {
    if (propPurposes && propProviders) return;
    let alive = true;
    modelConfiguration(manager)
      .then((res) => {
        if (!alive) return;
        if (!propPurposes) setFetchedPurposes(res.purposes ?? []);
        if (!propProviders) setFetchedProviders(res.providers ?? []);
      })
      .catch(() => {});
    return () => {
      alive = false;
    };
  }, [manager, propPurposes, propProviders]);

  // Fetch managed launchers (source === "persona") for the Launcher overrides section; never returns credentials.
  useEffect(() => {
    const controller = new AbortController();
    api<{ launchers?: ManagedLauncherInfo[] }>("/launchers", {
      signal: controller.signal,
      headers: manager ? { [MANAGER_HEADER]: manager } : undefined,
    })
      .then((res) => {
        if (controller.signal.aborted) return;
        const managed = (res.launchers ?? []).filter((l) => l.source === "persona");
        setManagedLaunchers(managed);
      })
      .catch(() => {});
    return () => controller.abort();
  }, [manager]);

  // Fetch per-candidate headroom and recent efficiency stats; hidden cleanly when an older hub returns 404.
  useEffect(() => {
    const controller = new AbortController();
    modelProfileCandidates(profile.id, manager, { signal: controller.signal })
      .then((res) => {
        if (!controller.signal.aborted) setCandidateStatus(res);
      })
      .catch(() => {
        if (!controller.signal.aborted) setCandidateStatus(null);
      });
    return () => controller.abort();
  }, [profile.id, manager]);

  const catalogIds = useMemo(() => purposes.map((p) => p.id), [purposes]);
  const loadedKey = `${profile.id}:${revision}:${syncKey}`;
  const initialDraft = useMemo(() => profileToDraft(profile, catalogIds), [profile, loadedKey]);
  const [draft, setDraft] = useState<ProfileDraft>(() => initialDraft);

  // Reset the draft only when opening a different profile or after an explicit reload/capture bumps revision/syncKey.
  const prevKey = useRef(loadedKey);
  useEffect(() => {
    if (prevKey.current !== loadedKey) {
      prevKey.current = loadedKey;
      setDraft(profileToDraft(profile, catalogIds));
    }
  }, [loadedKey, profile, catalogIds]);

  const providerNames = useMemo<Named[]>(() => {
    const list = namesFromProviders(providers);
    for (const l of managedLaunchers) {
      if (!list.some((x) => x.name === l.name)) {
        list.push(l.display_name ? { name: l.name, display_name: l.display_name } : { name: l.name });
      }
    }
    return list;
  }, [providers, managedLaunchers]);

  const launcherProviders = useMemo(
    () =>
      providers.filter(
        (p) => p.kind === "launcher" && p.id.startsWith("launcher.") && !p.hidden,
      ),
    [providers],
  );

  const launcherKinds = useMemo<Record<string, "launcher" | "api" | undefined>>(() => {
    const map: Record<string, "launcher" | "api" | undefined> = {};
    for (const l of managedLaunchers) map[l.name] = l.kind ?? "launcher";
    for (const p of providers) {
      if (p.id.startsWith("launcher.")) {
        const name = p.id.slice("launcher.".length);
        if (!(name in map)) map[name] = p.kind === "api" ? "api" : "launcher";
      }
    }
    return map;
  }, [managedLaunchers, providers]);

  const availableManagedToAdd = useMemo(() => {
    const used = new Set(Object.keys(draft.launchers));
    if (managedLaunchers.length > 0) {
      return managedLaunchers.filter((l) => !used.has(l.name));
    }
    // Fallback when /launchers has not loaded or on mock setups without /launchers: managed-like providers excluding built-in claude.
    return providers
      .filter((p) => p.id.startsWith("launcher.") && p.id !== "launcher.claude" && (p.kind === "launcher" || p.kind === "api"))
      .map((p): ManagedLauncherInfo => ({
        name: p.id.slice("launcher.".length),
        display_name: p.name !== p.id.slice("launcher.".length) ? p.name : undefined,
        kind: p.kind === "api" ? "api" : "launcher",
        agent: p.agent,
        api: p.api,
        model: p.model,
        models: p.models,
      }))
      .filter((l) => !used.has(l.name));
  }, [managedLaunchers, providers, draft.launchers]);

  const managedAgents = useMemo(() => new Map(managedLaunchers.map(({ name, agent }) => [name, agent])), [managedLaunchers]);
  const problems = useMemo(() => profileDraftProblems(draft, launcherKinds, providers, purposes, managedAgents),
    [draft, launcherKinds, providers, purposes, managedAgents]);
  const dirty = useMemo(() => isProfileDraftDirty(draft, initialDraft), [draft, initialDraft]);
  // a candidate whose four dimensions the hub blocks (views/execution/ExecutionCheck.tsx) keeps the preset from saving
  const execBlocked = useAnyBlocked(PROFILE_EXECUTION_SCOPE);
  const canSave = !busy && !conflict && problems.length === 0 && !execBlocked;
  const tierCount = profileDraftTierCount(draft);

  const updatePurpose = (id: string, patch: Partial<PurposeDraftEntry>) => {
    setDraft((prev) => ({
      ...prev,
      purposes: {
        ...prev.purposes,
        [id]: { ...prev.purposes[id], ...patch },
      },
    }));
  };

  const updateLauncher = (name: string, next: LauncherDraftEntry) => {
    setDraft((prev) => ({
      ...prev,
      launchers: { ...prev.launchers, [name]: next },
    }));
  };

  const removeLauncher = (name: string) => {
    setDraft((prev) => {
      const launchers = { ...prev.launchers };
      delete launchers[name];
      return { ...prev, launchers };
    });
  };

  const addLauncherOverride = (name: string) => {
    if (!name) return;
    const info = availableManagedToAdd.find((l) => l.name === name);
    setDraft((prev) => ({
      ...prev,
      launchers: {
        ...prev.launchers,
        [name]: info?.model ? { model: info.model } : {},
      },
    }));
    setAddingLauncher("");
  };

  const addTier = () => {
    if (tierCount >= MAX_MODEL_TIERS) return;
    const defaultLauncher =
      launcherProviders[0]?.id.slice("launcher.".length) ??
      managedLaunchers.find((l) => l.kind !== "api")?.name ??
      "claude";
    const id = ++tierCounter.current;
    const key = `new-tier-${id}`;
    setDraft((prev) => ({
      ...prev,
      tiers: [
        ...prev.tiers,
        {
          key,
          name: "",
          description: "",
          candidates: [
            {
              key: `${key}-cand-0`,
              launcher: defaultLauncher,
              model: "",
              effort: "",
              permission_mode: "",
              speed: "",
            },
          ],
        },
      ],
    }));
  };

  const updateTier = (key: string, patch: Partial<TierDraftEntry>) => {
    setDraft((prev) => ({
      ...prev,
      tiers: prev.tiers.map((item) => (item.key === key ? { ...item, ...patch } : item)),
    }));
  };

  const removeTier = (key: string) => {
    setDraft((prev) => ({
      ...prev,
      tiers: prev.tiers.filter((item) => item.key !== key),
    }));
  };

  const handleSave = () => {
    if (!canSave) return;
    void onSave(draftToProfileInput(draft, revision));
  };

  const handleSaveAndApply = () => {
    if (!canSave || !onSaveAndApply) return;
    void onSaveAndApply(draftToProfileInput(draft, revision));
  };

  const chatEffortKnown = providers.some((p) => p.chat_effort === true);
  const purposeIds = Object.keys(draft.purposes);
  const launcherNames = Object.keys(draft.launchers).sort((a, b) => a.localeCompare(b));

  return (
    <div data-testid="model-profile-editor" className="flex flex-col gap-5">
      <div className="flex flex-col gap-2 rounded-control bg-inset px-3 py-2.5 text-label leading-relaxed text-ink-2">
        <p>
          {profile.active
            ? t(rolesSupported ? "settings-collaborationroles.profile_save_active" : "settings-modelprofiles.save_note_active")
            : t("settings-modelprofiles.save_note_inactive")}
        </p>
        {onCapture && (
          <div>
            <Button
              tone="secondary"
              size="sm"
              testId="profile-editor-capture-button"
              busy={capturing}
              disabled={busy}
              onClick={() => void onCapture()}
            >
              {t("settings-modelprofiles.capture_from_current")}
            </Button>
          </div>
        )}
      </div>

      {/* Profile identity */}
      <div className="flex flex-col gap-3">
        <label className="block">
          <span className="mb-1 block text-label font-medium text-ink-2">{t("settings-modelprofiles.name")}</span>
          <input
            aria-label={t("settings-modelprofiles.name")}
            className={pickerInputClass}
            value={draft.name}
            maxLength={MAX_PROFILE_NAME}
            disabled={busy}
            placeholder={t("settings-modelprofiles.name_placeholder")}
            onChange={(e) => setDraft((prev) => ({ ...prev, name: e.target.value }))}
          />
        </label>
        <label className="block">
          <span className="mb-1 block text-label font-medium text-ink-2">{t("settings-modelprofiles.description")}</span>
          <input
            aria-label={t("settings-modelprofiles.description")}
            className={pickerInputClass}
            value={draft.description}
            maxLength={MAX_PROFILE_DESCRIPTION}
            disabled={busy}
            placeholder={t("settings-modelprofiles.description_placeholder")}
            onChange={(e) => setDraft((prev) => ({ ...prev, description: e.target.value }))}
          />
        </label>
      </div>

      {/* Section 1: Purpose bindings */}
      <section data-testid="profile-editor-purposes" className="flex flex-col gap-2.5">
        <div>
          <h3 className="text-label font-semibold text-ink-2">{t("settings-modelprofiles.purposes_section")}</h3>
          <p className="mt-0.5 text-submeta text-ink-3">{t("settings-modelprofiles.purposes_hint")}</p>
        </div>
        <div className="flex flex-col gap-2">
          {purposeIds.map((id) => {
            const entry = draft.purposes[id];
            const catalogPurpose = purposes.find((p) => p.id === id) ?? fallbackCategoryPurpose(id);
            return (
              <PurposeBindingCard
                key={id}
                id={id}
                title={categoryTitle(id, purposes)}
                purpose={catalogPurpose}
                parent={purposes.find((p) => p.id === catalogPurpose.parent)?.effective}
                resolved={profile.purposes_resolved?.[id]}
                providers={providers}
                chatEffortKnown={chatEffortKnown}
                manager={manager}
                entry={entry}
                busy={busy}
                onChange={(patch) => updatePurpose(id, patch)}
              />
            );
          })}
        </div>
      </section>

      {/* Section 2: Managed launcher model overrides */}
      <section data-testid="profile-editor-launchers" className="flex flex-col gap-2.5">
        <div>
          <h3 className="text-label font-semibold text-ink-2">{t("settings-modelprofiles.launchers_section")}</h3>
          <p className="mt-0.5 text-submeta text-ink-3">{t("settings-modelprofiles.launchers_hint")}</p>
        </div>
        {launcherNames.length === 0 ? (
          <p className="text-label text-ink-3">{t("settings-modelprofiles.no_launchers")}</p>
        ) : (
          <div className="flex flex-col gap-2.5">
            {launcherNames.map((name) => {
              const managed = managedLaunchers.find((l) => l.name === name);
              const provider = providers.find((p) => p.id === `launcher.${name}`);
              return (
                <LauncherOverrideCard
                  key={name}
                  name={name}
                  named={namedLauncher(name, providerNames)}
                  managed={managed}
                  provider={provider}
                  manager={manager}
                  entry={draft.launchers[name]}
                  busy={busy}
                  onChange={(next) => updateLauncher(name, next)}
                  onRemove={() => removeLauncher(name)}
                />
              );
            })}
          </div>
        )}
        {availableManagedToAdd.length > 0 ? (
          <div className="flex items-center gap-2">
            <select
              aria-label={t("settings-modelprofiles.add_launcher")}
              className={`${pickerInputClass} flex-1`}
              value={addingLauncher}
              disabled={busy}
              onChange={(e) => setAddingLauncher(e.target.value)}
            >
              <option value="">{t("settings-modelprofiles.select_launcher")}</option>
              {availableManagedToAdd.map((l) => (
                <option key={l.name} value={l.name}>
                  {providerLabel({ name: l.name, display_name: l.display_name })}
                </option>
              ))}
            </select>
            <Button
              tone="secondary"
              disabled={busy || !addingLauncher}
              onClick={() => addLauncherOverride(addingLauncher)}
            >
              {t("settings-modelprofiles.add_launcher")}
            </Button>
          </div>
        ) : (
          launcherNames.length > 0 && (
            <p className="text-submeta text-ink-3">{t("settings-modelprofiles.no_more_launchers")}</p>
          )
        )}
      </section>

      {/* Section 3: Agent presets (tiers) */}
      <section data-testid="profile-editor-tiers" className="flex flex-col gap-2.5">
        <div className="flex items-start justify-between gap-2">
          <div>
            <h3 className="text-label font-semibold text-ink-2">
              {t(rolesSupported ? "settings-collaborationroles.title" : "settings-modelprofiles.tiers")} ({tierCount}/{MAX_MODEL_TIERS})
            </h3>
            <p className="mt-0.5 text-submeta text-ink-3">{t(rolesSupported ? "settings-collaborationroles.profile_hint" : "settings-modelprofiles.tiers_hint")}</p>
          </div>
          <Button
            tone="secondary"
            size="sm"
            className="whitespace-nowrap"
            disabled={busy || tierCount >= MAX_MODEL_TIERS}
            onClick={addTier}
          >
            {t(rolesSupported ? "settings-collaborationroles.add" : "settings-modelprofiles.add_tier")}
          </Button>
        </div>
        {draft.tiers.length === 0 ? (
          <p className="text-label text-ink-3">{t(rolesSupported ? "settings-collaborationroles.profile_empty" : "settings-modelprofiles.no_tiers")}</p>
        ) : (
          <div className="flex flex-col gap-2.5">
            {draft.tiers.map((tier) => (
              <TierEditorCard
                key={tier.key}
                tier={tier}
                resolved={profile.tiers_resolved?.[tier.originalName ?? tier.name]}
                providers={providers}
                launcherProviders={launcherProviders}
                providerNames={providerNames}
                candidateStatus={candidateStatus}
                manager={manager}
                busy={busy}
                onChange={(patch) => updateTier(tier.key, patch)}
                onRemove={() => removeTier(tier.key)}
              />
            ))}
          </div>
        )}
      </section>

      {/* Sticky save bar: keeps Save and any validation/save/409 errors adjacent and always visible on long forms. */}
      <div
        data-testid="profile-editor-save-bar"
        className="sticky bottom-0 z-10 -mx-4 -mb-4 flex flex-col gap-2 border-t border-line bg-inset px-4 py-2.5 max-sm:pb-[calc(10px+env(safe-area-inset-bottom))]"
      >
        {problems.length > 0 && (
          <ul role="alert" data-testid="profile-editor-problems" className="flex max-h-24 flex-col gap-1 overflow-y-auto rounded-control bg-field px-3 py-2 text-label text-red">
            {problems.map((msg, i) => (
              <li key={i}>{msg}</li>
            ))}
          </ul>
        )}
        {error && (
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p role="alert" data-testid="profile-save-error" className="min-w-0 flex-1 text-label text-red">{error}</p>
            {conflict && (
              <Button tone="secondary" size="sm" disabled={busy} onClick={() => void onReload()}>
                {t("settings-modelprofiles.reload_discard")}
              </Button>
            )}
          </div>
        )}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            {onDelete && (
              <Button
                tone="quiet"
                className="text-red enabled:hover:text-red"
                testId="profile-editor-delete-button"
                disabled={busy}
                onClick={onDelete}
              >
                {t("settings-modelprofiles.delete")}
              </Button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button tone="quiet" disabled={busy} onClick={onCancel}>
              {t("common.cancel")}
            </Button>
            {profile.active && onSaveAndApply ? (
              <>
                <Button
                  tone="secondary"
                  testId="profile-save-only-button"
                  busy={saving}
                  disabled={!canSave || (!dirty && !conflict)}
                  onClick={handleSave}
                >
                  {t("settings-modelprofiles.save_only")}
                </Button>
                <Button
                  tone="primary"
                  testId="profile-save-and-apply-button"
                  busy={savingAndApplying}
                  disabled={!canSave || (!dirty && !conflict)}
                  onClick={handleSaveAndApply}
                >
                  {t("settings-modelprofiles.save_and_apply")}
                </Button>
              </>
            ) : (
              <Button
                tone="primary"
                busy={saving ?? busy}
                disabled={!canSave || (!dirty && !conflict)}
                onClick={handleSave}
              >
                {t("settings-modelprofiles.save")}
              </Button>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

function PurposeBindingCard({
  id,
  title,
  purpose,
  parent,
  resolved,
  providers,
  chatEffortKnown,
  manager,
  entry,
  busy,
  onChange,
}: {
  id: string;
  title: string;
  purpose: ModelPurpose;
  parent?: ModelBinding;
  resolved?: ResolvedBinding;
  providers: ModelProvider[];
  chatEffortKnown: boolean;
  manager: string;
  entry: PurposeDraftEntry;
  busy: boolean;
  onChange: (patch: Partial<PurposeDraftEntry>) => void;
}) {
  const [expanded, setExpanded] = useState(entry.included);
  const inherited = parent ?? purpose.effective;
  const runsOn = entry.provider || inherited?.provider || "";
  const chosen = providers.find((v) => v.id === runsOn);
  const effectiveProvider = providers.find((v) => v.id === purpose.effective?.provider);
  const isDirectApi = chosen?.kind === "api";
  const listProvider = entry.included && runsOn.startsWith("launcher.") && (!chosen || chosen.kind === "launcher") ? runsOn : "";
  const { list: launcherList, reload: reloadLauncher, hasPicker } = useLauncherModels(listProvider, {
    manager,
    machine: purpose.machine_id,
  });
  const apiModels = useDiscoveredApiModels(entry.included && expanded && isDirectApi ? chosen : undefined, manager);
  const effortAllowed = effortOffered(purpose, chosen, effectiveProvider, false, chatEffortKnown);
  const chosenAgent = profileLauncherAgent(runsOn, launcherList.list?.agent || chosen?.agent);
  const sameResolvedProvider = !entry.provider || entry.provider === resolved?.provider;
  const followed: ModelBinding = {
    model: (runsOn === inherited.provider ? inherited.model : undefined) || chosen?.model || (sameResolvedProvider ? resolved?.model : undefined),
    effort: (runsOn === inherited.provider ? inherited.effort : undefined) || chosen?.effort || (sameResolvedProvider ? resolved?.effort : undefined),
  };
  const allowOff = purpose.kind === "api" || id === "inbox.triage";
  // For allow-off purposes with no saved effort, the hub resolution (often "off" for agent.delegate)
  // is the truthful follow-default label. An inherited/provider effort must not make an empty choice
  // look like a concrete variant level.
  const resolvedEffort = sameResolvedProvider ? resolved?.effort?.trim() : undefined;
  const resolvedDefaultEffort = allowOff && !entry.effort && resolvedEffort
    ? resolvedEffort
    : resolvedEffortFallback(
        followed.effort,
        sameResolvedProvider ? resolved : undefined,
        launcherList.list?.local_default,
      );
  const allowed = profilePurposeEfforts(purpose.kind, chosen, chosenAgent);
  const binding = launcherBindingState(launcherList.list, entry, followed, {
    allowed: allowOff ? ["off", ...allowed] : allowed,
    allowUnknown: allowOff || takesEffort(chosenAgent ?? "claude", chosen),
    // Purpose bindings keep the chosen level as its own field and leave empty/off untouched;
    // launcher overrides and tier candidates intentionally keep the suffix-only normalization.
    keepEffortField: true,
    preserveEmptyEffort: allowOff,
  });
  useCanonicalLauncherBinding(binding.legacy, onChange);

  const activeModel = (binding.model || followed.model || "").trim();
  const isOrch = !isDirectApi && isOrchestratorModelId(activeModel);
  const orchDefaults = isOrch
    ? resolveOrchestratorRoleDefaults({
        models: launcherList.list?.models ?? [],
        selectedModel: activeModel,
        inherited: sameResolvedProvider ? resolved?.orchestrator : undefined,
        localDefault: launcherList.list?.local_default,
      })
    : undefined;
  const orchSummary = isOrch
    ? formatOrchestratorSummary(
        entry.orchestrator ?? (sameResolvedProvider ? resolved?.orchestrator : undefined),
        launcherList.list?.models ?? [],
        {
          planner: t("settings-modelconfiguration.orchestrator_planner_short"),
          executor: t("settings-modelconfiguration.orchestrator_executor_short"),
        },
      )
    : "";

  const resolvedDetail = !entry.provider && resolved
    ? [resolvedProviderDisplay(resolved, providers), resolvedModelDisplay(resolved), !isOrchestratorModelId(resolved.model) && resolved.effort && effortTitle(resolved.effort)].filter(Boolean).join(" · ")
    : "";
  const inheritsParent = Boolean(parent && (!entry.provider || entry.provider === parent.provider));
  const modelDefaultLabel = t(
    inheritsParent
      ? "settings-modelconfiguration.follow_inherited_default"
      : entry.provider
        ? "settings-modelconfiguration.follow_launcher_default"
        : "settings-modelprofiles.purpose_follow_default",
  );
  const summary = !entry.included
    ? t("settings-modelprofiles.purpose_unchanged")
    : [
        entry.provider
          ? (providers.find((v) => v.id === entry.provider)?.name ?? entry.provider)
          : resolvedDetail
            ? t("settings-modelprofiles.purpose_follow_resolved", { detail: resolvedDetail })
            : t("settings-modelprofiles.purpose_follow_default"),
        binding.model || (entry.provider && sameResolvedProvider ? resolvedModelDisplay(resolved) : ""),
        orchSummary,
        !isOrch && ((binding.value && effortTitle(binding.value)) || (!entry.effort && resolvedDefaultEffort ? effortTitle(resolvedDefaultEffort) : "")),
      ]
        .filter(Boolean)
        .join(" · ");

  return (
    <div data-testid={`profile-purpose-${id}`} className="rounded-control bg-field p-3 shadow-hairline">
      <div className="flex items-center justify-between gap-2">
        <button
          type="button"
          className="min-w-0 flex-1 text-left"
          disabled={!entry.included}
          aria-expanded={entry.included && expanded}
          onClick={() => entry.included && setExpanded((o) => !o)}
        >
          <div className="truncate text-meta font-medium text-ink">{title}</div>
          <div className="truncate text-submeta text-ink-3">{summary}</div>
        </button>
        <Switch
          on={entry.included}
          disabled={busy}
          label={`${title} — ${t("settings-modelprofiles.purpose_included")}`}
          onChange={(on) => {
            onChange({ included: on });
            setExpanded(on);
          }}
        />
      </div>

      {entry.included && expanded && (
        <div className="mt-3 flex flex-col gap-3 border-t border-line pt-3">
          <label className="block">
            <span className="mb-1 block text-label font-medium text-ink-2">
              {t("settings-modelconfiguration.model_provider")}
            </span>
            <ProviderSelect
              purpose={purpose}
              providers={providers}
              value={entry.provider}
              disabled={busy}
              ariaLabel={`${title} ${t("settings-modelconfiguration.model_provider")}`}
              onChange={(nextProvider) => {
                const updated = chooseProvider(
                  { provider: entry.provider, model: entry.model, effort: entry.effort, runtime: "" },
                  nextProvider,
                );
                onChange({ provider: updated.provider, model: updated.model, effort: updated.effort, orchestrator: undefined });
              }}
            />
          </label>

          {isDirectApi ? (
            <ApiModelSelect
              models={apiModels.models}
              listing={apiModels.listing}
              error={apiModels.error}
              onReload={apiModels.reload}
              value={entry.model}
              placeholder={(sameResolvedProvider ? resolvedModelDisplay(resolved) : "") || chosen?.model || purpose.effective?.model || t("settings-modelconfiguration.follow_default")}
              disabled={busy}
              onChange={(model) => onChange({ model, orchestrator: undefined })}
            />
          ) : (
            <div className="block">
              <span className="mb-1 block text-label font-medium text-ink-2">
                {t("settings-modelconfiguration.specific_model")}
              </span>
              <LauncherModelSelect
                models={launcherList}
                hasPicker={hasPicker}
                onReload={reloadLauncher}
                model={binding.model}
                followed={followed}
                defaultLabel={modelDefaultLabel}
                disabled={busy}
                ariaLabel={`${title} ${t("settings-modelconfiguration.specific_model")}`}
                placeholder={(sameResolvedProvider ? resolvedModelDisplay(resolved) : "") || chosen?.model || purpose.effective?.model || modelDefaultLabel}
                hint={
                  !hasPicker
                    ? t("settings-modelconfiguration.field_hint")
                    : inheritsParent
                      ? t("settings-modelconfiguration.picker_hint_inherit")
                      : t("settings-modelconfiguration.picker_hint_provider")
                }
                onChange={(model) => {
                  const patch = binding.pickModel(model);
                  const nextIsOrch = isOrchestratorModelId((patch.model ?? followed.model ?? "").trim());
                  onChange({
                    ...patch,
                    ...(nextIsOrch ? { effort: "" } : { orchestrator: undefined }),
                  });
                }}
              />
            </div>
          )}

          {isOrch && (
            <OrchestratorPickers
              models={launcherList.list?.models ?? []}
              value={entry.orchestrator}
              defaults={orchDefaults}
              disabled={busy}
              onChange={(orchestrator) => onChange({ orchestrator })}
            />
          )}

          {(effortAllowed || entry.effort) && !isOrch && (
            <ProfileEffortSelect
              chosen={chosen}
              launcherBinding={binding}
              discoveredModels={apiModels.models}
              model={entry.model}
              followed={followed}
              defaultEffort={resolvedDefaultEffort}
              value={entry.effort}
              disabled={busy || launcherList.status === "loading"}
              allowOff={allowOff}
              onChange={(effort) => onChange(binding.pickEffort(effort))}
            />
          )}

        </div>
      )}
    </div>
  );
}

function LauncherOverrideCard({
  name,
  named,
  managed,
  provider,
  manager,
  entry,
  busy,
  onChange,
  onRemove,
}: {
  name: string;
  named: Named;
  managed?: ManagedLauncherInfo;
  provider?: ModelProvider;
  manager: string;
  entry: LauncherDraftEntry;
  busy: boolean;
  onChange: (next: LauncherDraftEntry) => void;
  onRemove: () => void;
}) {
  const isApi = (managed?.kind ?? provider?.kind) === "api";
  const providerId = `launcher.${name}`;
  const { list: launcherList, reload: reloadLauncher, hasPicker } = useLauncherModels(isApi ? "" : providerId, {
    manager,
  });
  const apiProvider: ModelProvider | undefined = isApi
    ? (provider ?? {
        id: providerId,
        name: providerTitle(named),
        kind: "api",
        api: managed?.api,
        model: managed?.model,
        models: managed?.models,
      })
    : undefined;
  const apiModels = useDiscoveredApiModels(apiProvider, manager);

  const hasExtraFields = LAUNCHER_EXTRA_MODEL_FIELDS.some((f) => entry[f] !== undefined);
  const idNote = providerIdNote(named);

  const setField = (field: LauncherModelField, value: string | undefined) => {
    const next: LauncherDraftEntry = { ...entry };
    if (value === undefined) delete next[field];
    else next[field] = value;
    onChange(next);
  };

  const applyBindingPatch = (patch: Partial<{ model: string; effort: string }>) => {
    const next: LauncherDraftEntry = { ...entry, ...patch };
    // Launcher overrides treat omitted `model` as "leave unchanged" and reject `model: ""` (err_launcher_model).
    if ("model" in patch && !patch.model?.trim()) delete next.model;
    onChange(next);
  };

  const chosenAgent = profileLauncherAgent(providerId, launcherList.list?.agent || managed?.agent || provider?.agent);
  const binding = launcherBindingState(launcherList.list, entry, { model: managed?.model || provider?.model }, {
    allowed: profileLauncherEfforts(chosenAgent),
  });
  useCanonicalLauncherBinding(binding.legacy, applyBindingPatch);
  const explicitVariant = Boolean(entry.model && binding.folded);
  const effortValue = !explicitVariant && entry.effort === undefined ? UNSET_EFFORT : binding.value;

  return (
    <div data-testid={`profile-launcher-${name}`} className="flex flex-col gap-3 rounded-control bg-field p-3 shadow-hairline">
      <div className="flex items-center justify-between gap-2">
        <div className="min-w-0 flex-1">
          <span className="text-meta font-medium text-ink">{providerTitle(named)}</span>
          {idNote && <span className="ml-1.5 font-mono text-submeta text-ink-3">{idNote}</span>}
        </div>
        <Button tone="quiet" size="sm" disabled={busy} onClick={onRemove}>
          {t("settings-modelprofiles.remove")}
        </Button>
      </div>

      {isApi ? (
        <>
          <ApiModelSelect
            models={apiModels.models}
            listing={apiModels.listing}
            error={apiModels.error}
            onReload={apiModels.reload}
            value={entry.model ?? ""}
            emptyLabel={t("settings-modelprofiles.leave_unchanged")}
            selectLabel={t("settings-modelprofiles.field_model")}
            inputLabel={t("settings-modelconfiguration.api_model_id")}
            placeholder={managed?.model || provider?.model || t("settings-modelprofiles.leave_unchanged")}
            disabled={busy}
            onChange={(value) => setField("model", value.trim() ? value : undefined)}
          />
          <p className="text-submeta text-ink-3">{t("settings-modelprofiles.launcher_api_only_model")}</p>
        </>
      ) : (
        <>
          <div className="block">
            <span className="mb-1 block text-label font-medium text-ink-2">
              {t("settings-modelprofiles.field_model")}
            </span>
            <LauncherModelSelect
              models={launcherList}
              hasPicker={hasPicker}
              onReload={reloadLauncher}
              model={binding.model}
              followed={{ model: managed?.model || provider?.model }}
              defaultLabel={t("settings-modelprofiles.leave_unchanged")}
              disabled={busy}
              ariaLabel={`${name} ${t("settings-modelprofiles.field_model")}`}
              placeholder={managed?.model || provider?.model || t("settings-modelprofiles.leave_unchanged")}
              onChange={(value) => {
                const patch = binding.pickModel(value);
                if (patch.effort === "") applyBindingPatch(patch);
                else if (explicitVariant && entry.effort === "") {
                  // Leaving an explicit folded variant clears the synthetic `effort: ""` written by `asVariant`.
                  const next: LauncherDraftEntry = { ...entry };
                  if (value.trim()) next.model = value;
                  else delete next.model;
                  delete next.effort;
                  onChange(next);
                } else setField("model", value.trim() ? value : undefined);
              }}
            />
          </div>

          <label className="block">
            <span className="mb-1 block text-label font-medium text-ink-2">
              {t("settings-modelprofiles.field_effort")}
            </span>
            <select
              aria-label={`${name} ${t("settings-modelprofiles.field_effort")}`}
              className={pickerInputClass}
              value={effortValue}
              disabled={busy || launcherList.status === "loading" || (!binding.choices.length && entry.effort === undefined)}
              onChange={(e) => {
                const v = e.target.value;
                if (v === UNSET_EFFORT) setField("effort", undefined);
                else applyBindingPatch(binding.pickEffort(v));
              }}
            >
              {!explicitVariant && <option value={UNSET_EFFORT}>{t("settings-modelprofiles.leave_unchanged")}</option>}
              <option value="">{t("settings-modelprofiles.clear_on_switch")}{explicitVariant && binding.defaultEffort ? ` · ${effortTitle(binding.defaultEffort)}` : ""}</option>
              {binding.value && !binding.choices.includes(binding.value) && (
                <option value={binding.value}>{t("settings-modelconfiguration.model_current", { id: effortTitle(binding.value) })}</option>
              )}
              {binding.choices.map((level) => (
                <option key={level} value={level}>
                  {effortTitle(level)}
                </option>
              ))}
            </select>
            {!binding.choices.length && <span className="mt-1 block text-submeta text-ink-3">{t("settings-modelconfiguration.api_effort_unsupported")}</span>}
          </label>

          <DisclosureSection data-launcher-extra-fields defaultOpen={hasExtraFields} bodyClassName="mt-2.5 flex flex-col gap-3"
            headerClassName="flex w-full min-w-0 items-center gap-2 text-label font-medium text-ink-2" header={t("settings-modelprofiles.more_launcher_fields")}>
              {LAUNCHER_EXTRA_MODEL_FIELDS.map((field) => {
                const val = entry[field];
                const isClearing = val === "";
                const label = t(`settings-modelprofiles.field_${field}`);
                return (
                  <div key={field} className="flex flex-col gap-1">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-label font-medium text-ink-2">{label}</span>
                      <button
                        type="button"
                        disabled={busy}
                        onClick={() => setField(field, isClearing ? undefined : "")}
                        className={cx(
                          "text-submeta font-medium hover:underline",
                          isClearing ? "text-accent-ink" : "text-ink-3",
                        )}
                      >
                        {isClearing
                          ? t("settings-modelprofiles.leave_unchanged")
                          : t("settings-modelprofiles.clear_on_switch")}
                      </button>
                    </div>
                    {isClearing ? (
                      <div className="rounded-control bg-inset px-3 py-2 text-label text-ink-3">
                        {t("settings-modelprofiles.clear_on_switch")}
                      </div>
                    ) : (
                      <LauncherModelSelect
                        models={launcherList}
                        hasPicker={hasPicker}
                        onReload={reloadLauncher}
                        model={val ?? ""}
                        defaultLabel={t("settings-modelprofiles.leave_unchanged")}
                        disabled={busy}
                        ariaLabel={`${name} ${label}`}
                        foldVariants={false}
                        placeholder={t("settings-modelprofiles.leave_unchanged")}
                        onChange={(next) => setField(field, next.trim() ? next : undefined)}
                      />
                    )}
                  </div>
                );
              })}
          </DisclosureSection>
        </>
      )}
    </div>
  );
}

function formatCandidateMinutes(minutes?: number): string {
  if (minutes === undefined || !Number.isFinite(minutes)) return "—";
  const rounded = Math.round(minutes * 10) / 10;
  return Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(1);
}

function matchCandidateStatus(
  tierStatuses: ModelProfileCandidateStatus[] | undefined,
  candidate: CandidateDraftEntry,
  index: number,
): ModelProfileCandidateStatus | undefined {
  if (!tierStatuses?.length) return undefined;
  const launcher = candidate.launcher.trim();
  const model = candidate.model.trim();
  return (
    tierStatuses.find((s) => s.launcher === launcher && (s.model ?? "") === model) ??
    tierStatuses.find((s) => s.index === index)
  );
}

function TierEditorCard({
  tier,
  resolved,
  providers,
  launcherProviders,
  providerNames,
  candidateStatus,
  manager,
  busy,
  onChange,
  onRemove,
}: {
  tier: TierDraftEntry;
  resolved?: ResolvedBinding;
  providers: ModelProvider[];
  launcherProviders: ModelProvider[];
  providerNames: Named[];
  candidateStatus: ModelProfileCandidates | null;
  manager: string;
  busy: boolean;
  onChange: (patch: Partial<TierDraftEntry>) => void;
  onRemove: () => void;
}) {
  const candidateCounter = useRef(0);

  const launcherOptions = useMemo(() => {
    const opts = launcherProviders.map((p) => {
      const id = p.id.slice("launcher.".length);
      return { id, label: providerLabel(namedLauncher(id, providerNames)), title: providerTitle(namedLauncher(id, providerNames)), engine: agentId(p.agent) };
    });
    if (!opts.some((o) => o.id === "claude")) {
      const claudeProvider = providers.find((p) => p.id === "launcher.claude");
      if (claudeProvider) opts.unshift({ id: "claude", label: claudeProvider.name, title: claudeProvider.name, engine: "claude" });
    }
    return opts;
  }, [launcherProviders, providers, providerNames]);

  const tierStatuses = candidateStatus
    ? (candidateStatus.tiers[tier.originalName ?? tier.name] ?? candidateStatus.tiers[tier.name])
    : undefined;

  const updateCandidate = (key: string, patch: Partial<CandidateDraftEntry>) => {
    onChange({
      candidates: tier.candidates.map((c) => (c.key === key ? { ...c, ...patch } : c)),
    });
  };

  const addCandidate = () => {
    if (tier.candidates.length >= MAX_TIER_CANDIDATES) return;
    const defaultLauncher = launcherOptions[0]?.id ?? "claude";
    const key = `${tier.key}-cand-new-${++candidateCounter.current}`;
    onChange({
      candidates: [
        ...tier.candidates,
        { key, launcher: defaultLauncher, model: "", effort: "", permission_mode: "", speed: "" },
      ],
    });
  };

  const removeCandidate = (key: string) => {
    if (tier.candidates.length <= 1) return;
    onChange({ candidates: tier.candidates.filter((c) => c.key !== key) });
  };

  const moveCandidate = (index: number, delta: -1 | 1) => {
    const nextIndex = index + delta;
    if (nextIndex < 0 || nextIndex >= tier.candidates.length) return;
    const next = [...tier.candidates];
    const [moved] = next.splice(index, 1);
    next.splice(nextIndex, 0, moved);
    onChange({ candidates: next });
  };

  return (
    <div data-testid={`profile-tier-edit-${tier.name || tier.key}`} className="flex flex-col gap-3 rounded-control bg-field p-3 shadow-hairline">
      <div className="flex items-end gap-2">
        <label className="min-w-0 flex-1">
          <span className="mb-1 block text-label font-medium text-ink-2">
            {t("settings-modelprofiles.tier_name")}
          </span>
          <input
            aria-label={t("settings-modelprofiles.tier_name")}
            className={`${pickerInputClass} font-mono`}
            value={tier.name}
            disabled={busy}
            spellCheck={false}
            autoComplete="off"
            placeholder={t("settings-modelprofiles.tier_name_placeholder")}
            onChange={(e) => onChange({ name: e.target.value })}
          />
        </label>
        <Button tone="quiet" size="sm" className="whitespace-nowrap" disabled={busy} onClick={onRemove}>
          {t("settings-modelprofiles.remove")}
        </Button>
      </div>

      {tier.aliases && tier.aliases.length > 0 && (
        <div data-testid="tier-aliases" className="flex flex-wrap items-center gap-1.5 text-submeta text-ink-3">
          <span>{t("settings-modelprofiles.tier_aliases")}</span>
          {tier.aliases.map((alias) => (
            <span key={alias} className="rounded-control bg-inset px-1.5 py-0.5 font-mono text-ink-2">
              {alias}
            </span>
          ))}
        </div>
      )}

      <div className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-2">
          <span className="text-label font-medium text-ink-2">
            {t("settings-modelprofiles.tier_candidates")} ({tier.candidates.length}/{MAX_TIER_CANDIDATES})
          </span>
          <Button
            tone="secondary"
            size="sm"
            className="whitespace-nowrap"
            disabled={busy || tier.candidates.length >= MAX_TIER_CANDIDATES}
            onClick={addCandidate}
          >
            {t("settings-modelprofiles.add_candidate")}
          </Button>
        </div>

        <div className="flex flex-col gap-2.5">
          {tier.candidates.map((candidate, index) => (
            <TierCandidateCard
              key={candidate.key}
              tierLabel={tier.name || tier.key}
              candidate={candidate}
              resolved={index === 0 ? resolved : undefined}
              index={index}
              total={tier.candidates.length}
              providers={providers}
              launcherOptions={launcherOptions}
              providerNames={providerNames}
              statusDays={candidateStatus?.days}
              status={candidateStatus ? matchCandidateStatus(tierStatuses, candidate, index) : undefined}
              showStatus={candidateStatus !== null}
              manager={manager}
              busy={busy}
              onChange={(patch) => updateCandidate(candidate.key, patch)}
              onMoveUp={() => moveCandidate(index, -1)}
              onMoveDown={() => moveCandidate(index, 1)}
              onRemove={() => removeCandidate(candidate.key)}
            />
          ))}
        </div>
      </div>

      <label className="block">
        <span className="mb-1 block text-label font-medium text-ink-2">
          {t("settings-modelprofiles.tier_description")}
        </span>
        <input
          aria-label={t("settings-modelprofiles.tier_description")}
          className={pickerInputClass}
          value={tier.description}
          maxLength={MAX_TIER_DESCRIPTION}
          disabled={busy}
          placeholder={t("settings-modelprofiles.tier_description_placeholder")}
          onChange={(e) => onChange({ description: e.target.value })}
        />
      </label>
    </div>
  );
}

/** The form whose candidates' blocked combinations disable Save (lib/execution.ts reportBlocked). */
const PROFILE_EXECUTION_SCOPE = "model-profile-editor";

function TierCandidateCard({
  tierLabel,
  candidate,
  resolved,
  index,
  total,
  providers,
  launcherOptions,
  providerNames,
  statusDays,
  status,
  showStatus,
  manager,
  busy,
  onChange,
  onMoveUp,
  onMoveDown,
  onRemove,
}: {
  tierLabel: string;
  candidate: CandidateDraftEntry;
  resolved?: ResolvedBinding;
  index: number;
  total: number;
  providers: ModelProvider[];
  launcherOptions: { id: string; label: string; title?: string; engine?: string }[];
  providerNames: Named[];
  statusDays?: number;
  status?: ModelProfileCandidateStatus;
  showStatus: boolean;
  manager: string;
  busy: boolean;
  onChange: (patch: Partial<CandidateDraftEntry>) => void;
  onMoveUp: () => void;
  onMoveDown: () => void;
  onRemove: () => void;
}) {
  const axisSources = useMemo(() => launcherOptions.map((o) => ({ id: o.id, name: o.title ?? o.label, engine: o.engine })), [launcherOptions]);
  const providerId = candidate.launcher.trim() ? `launcher.${candidate.launcher.trim()}` : "";
  const chosenProvider = providers.find((p) => p.id === providerId);
  const { list: launcherList, reload: reloadLauncher, hasPicker } = useLauncherModels(providerId, { manager });

  const speedLabel = (speed: string) =>
    speed === "fast"
      ? t("settings-modelprofiles.tier_speed_fast")
      : speed === "ultrafast"
        ? t("settings-modelprofiles.tier_speed_ultrafast")
        : t("settings-modelprofiles.tier_speed_default");

  const chosenAgent = profileLauncherAgent(providerId, launcherList.list?.agent || chosenProvider?.agent);
  const sameTierProvider = resolved?.provider === providerId;
  const followed = {
    model: chosenProvider?.model || (sameTierProvider ? resolved?.model : undefined),
    effort: chosenProvider?.effort || (sameTierProvider ? resolved?.effort : undefined),
  };
  const tierDefaultEffort = resolvedEffortFallback(
    followed.effort,
    sameTierProvider ? resolved : undefined,
    launcherList.list?.local_default,
  );
  const binding = launcherBindingState(launcherList.list, candidate, followed, {
    allowed: profileLauncherEfforts(chosenAgent),
    allowUnknown: takesEffort(chosenAgent ?? "claude", chosenProvider),
  });
  useCanonicalLauncherBinding(binding.legacy, onChange);

  const activeCandModel = (binding.model || followed.model || "").trim();
  const isCandOrch = isOrchestratorModelId(activeCandModel);
  const candOrchDefaults = isCandOrch
    ? resolveOrchestratorRoleDefaults({
        models: launcherList.list?.models ?? [],
        selectedModel: activeCandModel,
        inherited: sameTierProvider ? resolved?.orchestrator : undefined,
        localDefault: launcherList.list?.local_default,
      })
    : undefined;

  const headroom = status?.headroom;
  const stats = status?.stats;

  return (
    <div
      data-testid={`tier-candidate-${index}`}
      className="flex flex-col gap-3 rounded-control border border-line bg-surface p-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-label font-medium text-ink">
          {t("settings-modelprofiles.tier_candidate_index", { index: index + 1 })}
        </span>
        <div className="flex items-center gap-1">
          <Button
            tone="quiet"
            size="sm"
            className="whitespace-nowrap"
            disabled={busy || index === 0}
            aria-label={t("settings-modelprofiles.candidate_move_up_aria", { index: index + 1 })}
            onClick={onMoveUp}
          >
            {t("settings-modelprofiles.candidate_move_up")}
          </Button>
          <Button
            tone="quiet"
            size="sm"
            className="whitespace-nowrap"
            disabled={busy || index === total - 1}
            aria-label={t("settings-modelprofiles.candidate_move_down_aria", { index: index + 1 })}
            onClick={onMoveDown}
          >
            {t("settings-modelprofiles.candidate_move_down")}
          </Button>
          {total > 1 && (
            <Button
              tone="quiet"
              size="sm"
              className="whitespace-nowrap"
              disabled={busy}
              aria-label={t("settings-modelprofiles.candidate_remove_aria", { index: index + 1 })}
              onClick={onRemove}
            >
              {t("settings-modelprofiles.remove")}
            </Button>
          )}
        </div>
      </div>

      {showStatus && (
        <div
          data-testid={`tier-candidate-status-${index}`}
          className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-control bg-inset px-2.5 py-1.5 text-submeta text-ink-3"
        >
          <span className={cx(headroom?.stale && "opacity-60")}>
            {headroom?.known
              ? t("settings-modelprofiles.candidate_headroom", { percent: Math.round(headroom.percent ?? 0) })
              : t("settings-modelprofiles.candidate_headroom_unknown")}
            {headroom?.known && headroom.stale && ` · ${t("settings-modelprofiles.candidate_stale")}`}
          </span>
          <span>
            {stats && stats.n > 0
              ? t("settings-modelprofiles.candidate_stats", {
                  days: statusDays ?? 14,
                  minutes: formatCandidateMinutes(stats.minutes_p50),
                  first_pass: Math.round((stats.first_pass ?? 0) * 100),
                  n: stats.n,
                })
              : t("settings-modelprofiles.candidate_no_data")}
          </span>
        </div>
      )}

      {/* four-dimension picker: engine and channel as two dimensions; the model and effort fields follow */}
      <div className="block" role="group" aria-label={t("settings-modelprofiles.tier_launcher")}>
        <span className="mb-1 block text-label font-medium text-ink-2">
          {t("settings-modelprofiles.tier_launcher")}
        </span>
        <RouteAxisFields
          sources={axisSources}
          value={candidate.launcher}
          disabled={busy}
          onChange={(nextLauncher) => {
            if (nextLauncher === candidate.launcher) return;
            onChange({ launcher: nextLauncher, model: "", effort: "", orchestrator: undefined, speed: "", originalModel: undefined, runtime: "", channel: "" });
          }}
        />
        {candidate.launcher && !launcherOptions.some((o) => o.id === candidate.launcher) && (
          <p className="mt-1 text-submeta text-ink-3">{providerLabel(namedLauncher(candidate.launcher, providerNames))}</p>
        )}
      </div>

      <ExecutionCheck
        machine=""
        launcher={candidate.launcher.trim()}
        model={candidate.model.trim()}
        effort={candidate.effort.trim()}
        runtime={candidate.runtime}
        channel={candidate.channel}
        scope={PROFILE_EXECUTION_SCOPE}
        part={candidate.key}
        disabled={busy}
        onPick={(p) => onChange({
          launcher: p.launcher,
          runtime: p.runtime ?? "",
          channel: p.channel ?? "",
          ...(p.model !== undefined ? { model: p.model } : {}),
          ...(p.effort !== undefined ? { effort: p.effort } : {}),
        })}
      />

      <div className="block">
        <span className="mb-1 block text-label font-medium text-ink-2">
          {t("settings-modelconfiguration.specific_model")}
        </span>
        <LauncherModelSelect
          models={launcherList}
          hasPicker={hasPicker}
          onReload={reloadLauncher}
          model={binding.model}
          followed={followed}
          defaultLabel={t("settings-modelconfiguration.follow_launcher_default")}
          disabled={busy}
          ariaLabel={`${tierLabel} #${index + 1} ${t("settings-modelconfiguration.specific_model")}`}
          placeholder={(sameTierProvider ? resolvedModelDisplay(resolved) : "") || chosenProvider?.model || t("settings-modelconfiguration.follow_launcher_default")}
          onChange={(model) => {
            const patch = binding.pickModel(model);
            const nextIsOrch = isOrchestratorModelId((patch.model ?? followed.model ?? "").trim());
            onChange({
              ...patch,
              ...(nextIsOrch ? { effort: "" } : { orchestrator: undefined }),
            });
          }}
        />
      </div>

      {isCandOrch && (
        <OrchestratorPickers
          models={launcherList.list?.models ?? []}
          value={candidate.orchestrator}
          defaults={candOrchDefaults}
          disabled={busy}
          onChange={(orchestrator) => onChange({ orchestrator })}
        />
      )}

      <div className={cx("grid grid-cols-1 gap-3", !isCandOrch && "sm:grid-cols-2")}>
        {!isCandOrch && (
          <ProfileEffortSelect
            chosen={chosenProvider}
            launcherBinding={binding}
            model={candidate.model}
            followed={followed}
            defaultEffort={tierDefaultEffort}
            value={candidate.effort}
            disabled={busy || launcherList.status === "loading"}
            onChange={(effort) => onChange(binding.pickEffort(effort))}
          />
        )}

        <label className="block">
          <span className="mb-1 block text-label font-medium text-ink-2">
            {t("settings-modelprofiles.tier_speed")}
          </span>
          <select
            aria-label={t("settings-modelprofiles.tier_speed")}
            className={pickerInputClass}
            value={candidate.speed === "standard" ? "" : candidate.speed}
            disabled={busy || (chosenAgent !== "claude" && chosenAgent !== "codex" && !candidate.speed)}
            onChange={(e) => onChange({ speed: e.target.value })}
          >
            <option value="">{speedLabel("")}</option>
            <option value="fast">{speedLabel("fast")}</option>
            <option value="ultrafast">{speedLabel("ultrafast")}</option>
          </select>
        </label>
      </div>

    </div>
  );
}
