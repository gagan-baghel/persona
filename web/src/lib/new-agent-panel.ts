// New Agent's model choice in the unified model panel (#5104, after Cindy's new-task composer: the user picks a model,
// the engine follows from it and stays visible; docs/web/web.md "New Agent"): the chosen computer's launchers as the
// panel's providers, each led by its "Default" row (no model sent: the model settings' model where the launcher is
// theirs, else the launcher's own), the profile's Agent presets, the setup that runs now, what a pick puts in the form
// and what the pill says. Pure: views/NewAgentModel.tsx draws it, views/NewAgent.tsx holds the form.
import { passthroughModelProviders, type ExecutionCatalog } from "./execution";
import { localizeModelDescription, modelRowDescription } from "./model-copy";
import { t } from "../i18n";
import { agentId, providerAgent } from "./agent-kind";
import {
  ALL_EFFORTS, defaultModel, effortChoices, effortRule, effortVariantBase, followedBinding, LAUNCHER_DEFAULT_MODEL_ID as DEFAULT_ROW,
  launcherAgent, listedModel, modelName, nativeOmpStart, terminalOmp, typedModelOffered, type AgentModel, type LauncherModels, type PickerTier,
  type UnavailableLauncher,
} from "./launcher-models";
import { isOrchestratorModelId } from "./orchestrator-models";
import { launcherBlock } from "./launcher-health";
import type { ModelBinding } from "./model-config";
import { cleanSetup, contextSize, type PanelConfig, type PanelModel, type PanelPreset, type PanelProvider, type PanelState } from "./model-panel";
import { providerIdNote, providerTitle } from "./provider-names";
import { modelQuotaReason } from "./quota";
import { usesAgyAccount } from "./agy-account-group";
import { effortTitle, modeTitle } from "./session-actions";
import { isCurrentModel } from "./model-switch";
import { currentModelRow, defaultRunsName, modelLabel, type ModelList, type PillSetup } from "./session-models";
import type { Launcher } from "./types";

/** What the form holds for the model: `launcher` "" follows Model settings › New agent; `model` "" is the launcher's
 *  default (the model settings' model where the launcher is theirs); `effort` "" is the model's own. */
export interface ModelChoice {
  runtime?: string;
  channel?: string;
  launcher: string;
  model: string;
  effort: string;
}

function settingsEffort(agent: string, choice: ModelChoice, followed: ModelBinding, launcher?: Launcher): string | undefined {
  return terminalOmp(agent, launcher) || (agent === "agy" && choice.launcher) ? undefined : followed.effort;
}

/** A list's model by an id it may stand for (its own id, or what an alias resolves to; a named model before the default
 *  entry standing for the same one). */
const listed = (list: LauncherModels | null | undefined, id: string): AgentModel | undefined => (id && list ? currentModelRow(list.models, id) : undefined);

/** A model's name for people: its list's name, else a short form of the id (a gateway's path without its vendor). */
export function modelTitle(list: LauncherModels | null | undefined, id: string): string {
  const m = listed(list, id);
  return m ? modelName(m) : modelLabel(id);
}

/** What a launcher's Default row runs, by name ("" when nothing says): the launcher's own `--model` when it fixes it,
 *  else Model settings' model on their launcher, else what the default entry stands for, else the launcher's model when
 *  its list has no default entry (lib/session-models.ts defaultRunsName). The Default row and the pill both say it. */
function defaultRuns(l: Launcher | undefined, list: LauncherModels | null | undefined, followed: ModelBinding): string {
  return defaultRunsName(list, l?.model, followed.model);
}

export interface NewAgentPanelInput {
  catalog?: ExecutionCatalog | null;
  machine?: string;
  /** The workspace or computer host on which this form will start the session. */
  startHost?: string;
  launchers: Launcher[];
  listOf: (launcher: string) => ModelList;
  choice: ModelChoice;
  /** Model settings › New agent as it applies now; null: not followed (an older hub, or none set). */
  configured: ModelBinding | null;
  /** The launcher the start runs on ("" when the model settings run something that is not a launcher). */
  runs: string;
  tiers: PickerTier[];
  /** The hub's `unavailable` for this computer (#8109): Persona-managed providers its own-service rule leaves out here,
   *  with why. Absent from an older hub. */
  unavailable?: UnavailableLauncher[];
}

export interface NewAgentPanel {
  providers: PanelProvider[];
  state: PanelState;
  presets: PanelPreset[];
}

/**
 * The panel's data for New Agent: one provider per launcher of the computer in the hub's order (its engine from its
 * list, else what the launcher list says), its "Default" row first, then the other models of its list (a model typed
 * for this start that the list lacks at the end); a launcher that failed its check here (#1643) is listed with its rows
 * off and its reason, never hidden. The row lit is the model picked, else the Default row of the launcher that runs.
 * No Recommended group (a new task has none in Cindy); the presets are offered as rows of their own.
 */
export function newAgentPanel({ launchers, listOf, choice, configured, runs, tiers, unavailable = [], startHost, catalog, machine }: NewAgentPanelInput): NewAgentPanel {
  let providers = launchers.map((l): PanelProvider => {
    const e = listOf(l.name);
    const list = e.list;
    const agent = launcherAgent(l.name, launchers, list);
    const nativeOmp = nativeOmpStart(agent, l, startHost);
    // Selecting this provider row explicitly chooses the native launcher's own default.
    const followed = nativeOmp ? {} : followedBinding(l.name, configured);
    // one of Paseo's providers is its own engine, by its name: its mark where the app has one (#8142)
    const p: PanelProvider = { id: l.name, name: providerTitle(l), engine: agentId(providerAgent(agent, l.name)), models: null };
    p.defaultModel = l.model;
    p.isDefault = Boolean(configured?.provider === `launcher.${l.name}`);
    const idNote = providerIdNote(l);
    if (idNote) p.idNote = idNote;
    if (l.pi) p.alsoNote = t("lib-new-agent-panel.pi_too"); // docs/integrations/pi.md "Persona's model providers"
    const block = launcherBlock(l);
    if (block) p.unavailable = block.reason;
    // a launcher that can't start here isn't asked for its list (its rows are off anyway): its Default row stands for it
    if (list === undefined && !e.error && !block) {
      p.loading = true;
      return p;
    }
    // a list that couldn't be read says why, with Retry; the launcher still starts with its default, and Claude Code and
    // Codex still take a typed ID (the old picker's "Enter model ID…" beside the error)
    if (e.error) p.error = e.error;
    if (e.loading) p.loading = true;
    // the efforts a start on it takes: its models' own, all of them for a model whose levels nobody lists, except on a
    // launcher that lists its permission modes (Paseo's other providers, #8261), which takes only what its model lists
    const terminal = terminalOmp(agent, l);
    const rule = terminal ? "none" : effortRule(agent, l, list);
    const effortsOf = (m: AgentModel | undefined): string[] => {
      if (rule === "none") return [];
      if (m && (m.orchestrator || isOrchestratorModelId(m.id))) return [];
      return m && !m.custom ? effortChoices(list, m.id, undefined, rule) : rule === "listed" ? [] : ALL_EFFORTS;
    };
    const all = list?.models ?? [];
    const d = defaultModel(all);
    // Claude Code's placeholder contributes its details to the Default row.
    const folded = d?.id === DEFAULT_ROW ? d : undefined;
    const locked = list?.locked;
    // the Default row: what runs with no model sent, in its name (the model settings' model, the model the default entry
    // stands for, the launcher's own --model when it fixes it); a launcher that fixes it says why under it
    const runsModel = defaultRuns(l, list, followed);
    p.defaultModel = runsModel;
    const followsAgents = Boolean(!locked && followed.model);
    const first: PanelModel = {
      id: DEFAULT_ROW,
      name: t(followsAgents ? "lib-new-agent-panel.follow_agents" : "lib-new-agent-panel.follow_launcher"),
      efforts: effortChoices(list, "", followed, rule),
      providerDefault: true,
    };
    const note = locked || localizeModelDescription(folded?.description) || (nativeOmp ? t("newagent.follow_launcher") : undefined);
    const detail = [runsModel, note].filter(Boolean).join(" · ");
    if (detail) first.description = detail;
    if (runsModel) first.runs = runsModel;
    const defaultEffort = settingsEffort(agent, choice, followed, l) || (agent === "codex" ? undefined : d?.default_effort);
    if (defaultEffort) first.defaultEffort = defaultEffort;
    if (folded?.resolved) first.resolved = folded.resolved;
    const defaultQuotaModel = followed.model || l.model || d?.resolved || d?.id;
    const owner = defaultQuotaModel && listedModel(all, defaultQuotaModel)?.owned_by;
    if (owner) first.owner = owner;
    if (defaultQuotaModel) first.unavailable = modelQuotaReason(list, defaultQuotaModel);
    const models: PanelModel[] = [first];
    // a launcher that fixes its own --model takes no pick of a model: its Default row alone
    const typed = typedModelOffered(agent, list, nativeOmp);
    if (!locked && (!terminal || typed)) {
      for (const m of all) {
        if (m.id === DEFAULT_ROW) continue;
        const row: PanelModel = { id: m.id, name: modelName(m), efforts: effortsOf(m) };
        if (m.default && !m.custom) row.currentDefault = true;
        if (m.owned_by) row.owner = m.owned_by;
        const description = modelRowDescription(m);
        if (description) row.description = description;
        if (m.context_window) {
          row.context = m.context_window;
          const size = contextSize(m.context_window);
          if (!description?.includes(size)) {
            row.description = [description, t("ui-modelpanel.context", { value: size })].filter(Boolean).join(" · ");
          }
        }
        const unavailable = modelQuotaReason(list, m.resolved || m.id) ?? modelQuotaReason(list, m.id);
        if (unavailable) row.unavailable = unavailable;
        if (m.resolved) row.resolved = m.resolved;
        if (m.aliases?.length) row.aliases = m.aliases;
        if (m.default_effort && agent !== "codex") row.defaultEffort = m.default_effort;
        if (m.custom) row.custom = true;
        if (m.edge_tier) row.edgeTier = m.edge_tier;
        if (m.price) row.price = m.price;
        models.push(row);
      }
      if (typed && list !== null) p.typable = true;
      // the ID typed for this start, when the list doesn't name it (yet): its own row, so it is lit (not one the hub
      // remembers yet: no "Typed before", nothing to forget)
      if (p.typable && l.name === choice.launcher && choice.model && choice.model !== first.id && !listed(list, choice.model)) {
        models.push({ id: choice.model, name: choice.model, description: t("newagent.typed_now"), efforts: effortsOf(undefined) });
      }
    }
    p.models = models;
    return p;
  });
  providers.push(...passthroughModelProviders(catalog, machine));
  // a provider left out on this computer (#8109: its own-service rule, where Claude Code is signed in) is listed off,
  // with why, after the ones that start here: the panel says it rather than leaving it missing
  for (const u of unavailable) {
    if (providers.some((p) => p.id === u.name)) continue;
    const direct = u.kind === "api";
    providers.push({
      id: u.name,
      name: providerTitle(u),
      engine: direct ? "api" : agentId(providerAgent(u.agent || "claude", u.name)),
      models: null,
      unavailable: u.reason,
      ...(direct ? { direct: true } : {}),
    });
  }

  // the row lit: the model picked, else the launcher's Default row (which says what it runs)
  const followed = followedBinding(runs, configured);
  const agent = launcherAgent(runs, launchers, listOf(runs).list);
  const inheritedModel = listOf(runs).list ? defaultModel(listOf(runs).list!.models)?.id : undefined;
  const activeIsOrch = agent === "agy" && isOrchestratorModelId(choice.model || followed.model || inheritedModel);
  const inheritedEffort = activeIsOrch ? undefined : settingsEffort(agent, choice, followed, launchers.find((l) => l.name === runs));
  const state: PanelState = {
    current: choice.runtime || choice.channel
      ? cleanSetup({
          provider: providers.find((p) => p.runtime === choice.runtime && p.channel === choice.channel)?.id ?? runs,
          runtime: choice.runtime,
          channel: choice.channel,
          model: choice.model || DEFAULT_ROW,
          effort: activeIsOrch ? undefined : choice.effort,
        })
      : runs
        ? cleanSetup({ provider: runs, model: choice.model || DEFAULT_ROW, effort: activeIsOrch ? undefined : (choice.effort || inheritedEffort) })
        : null,
    recommended: [],
    starting: true,
  };
  if (!activeIsOrch && !choice.effort && inheritedEffort) state.currentEffortDisplayOnly = agent === "agy" ? "all" : "agy";

  const presets = tiers.map((x): PanelPreset => {
    const list = listOf(x.launcher).list;
    const runsOn = providers.find((p) => p.id === x.launcher);
    // the row the preset stands on: its model where its launcher's group has it or takes it typed (a group not read yet
    // is not judged), else the launcher's Default row; picking it still hands the whole preset over, so what this
    // launcher can't take is said under the box
    const own = runsOn?.models;
    const takes = x.model && (!own || runsOn?.typable || own.some((m) => !m.providerDefault && isCurrentModel(m, x.model)));
    const setup = cleanSetup({ provider: x.launcher, model: (takes ? x.model : "") || DEFAULT_ROW, effort: x.effort });
    const description = x.description || [runsOn?.name ?? x.launcher, x.model && modelTitle(list, x.model), x.effort && effortTitle(x.effort), x.permission_mode && modeTitle(x.permission_mode)].filter(Boolean).join(" · ");
    return { key: x.name, name: x.name, ...(description ? { description } : {}), setup };
  });
  return { providers, state, presets };
}

/** What a pick puts in the form: the launcher and model (a provider's Default row is no model), the effort. */
export function formChoice(config: PanelConfig): ModelChoice {
  return { launcher: config.runtime || config.channel ? "" : config.provider, ...(config.runtime ? { runtime: config.runtime } : {}), ...(config.channel ? { channel: config.channel } : {}), model: config.model === DEFAULT_ROW ? "" : config.model, effort: config.effort ?? "" };
}

/** The pill: the engine and provider of the launcher that runs, the model it runs (its list's name for it), the effort
 *  it starts with (the one picked, else the model settings' on their launcher); `loading` while that launcher's list is
 *  read the first time, `failed` when that failed. */
export function newAgentPill(o: { launchers: Launcher[]; runs: string; list: ModelList; choice: ModelChoice; configured: ModelBinding | null; fallback: string; startHost?: string }): PillSetup & { loading: boolean; failed: boolean } {
  const { runs, list: e, choice } = o;
  if (choice.runtime || choice.channel) return { engine: choice.runtime ?? "", provider: choice.channel ?? "", model: modelLabel(choice.model), ...(choice.effort ? { effort: choice.effort } : {}), loading: false, failed: false };
  const list = e.list;
  const agent = launcherAgent(runs, o.launchers, list);
  const l = o.launchers.find((x) => x.name === runs);
  const nativeOmp = nativeOmpStart(agent, l, o.startHost);
  const followed = nativeOmp && choice.launcher ? {} : followedBinding(runs, o.configured);
  const d = list ? defaultModel(list.models) : undefined;
  // the model picked, else what the launcher's Default row runs; with nothing to say once the list is in, its default
  // entry's name or "Default model"
  const selectable = terminalOmp(agent, l) ? typedModelOffered(agent, list, nativeOmp) : !list?.locked;
  const picked = selectable ? choice.model : "";
  const named = picked ? modelTitle(list, picked) : defaultRuns(l, list, followed);
  const fallback = nativeOmp && choice.launcher ? t("newagent.follow_launcher") : t("chat-modelpill.default_model");
  const model = !runs ? o.fallback : named || (list !== undefined ? (d ? modelName(d) : fallback) : undefined);
  const out: PillSetup & { loading: boolean; failed: boolean } = {
    engine: agentId(providerAgent(agent, runs)),
    provider: runs ? providerTitle(l ?? { name: runs }) : "",
    loading: list === undefined && Boolean(e.loading),
    failed: list === undefined && Boolean(e.error),
  };
  if (model) out.model = model;
  const effectivePickedId = picked || followed.model || d?.id || l?.model || "";
  const isOrch = agent === "agy" && isOrchestratorModelId(effectivePickedId);
  const native = agent === "agy" && !isOrch ? listed(list, effectivePickedId) : undefined;
  const encodedEffort = native && effortVariantBase(native.id, native.default_effort) ? native.default_effort : undefined;
  const rule = terminalOmp(agent, l) ? "none" : effortRule(agent, l, list);
  const pickedEffort = choice.effort || settingsEffort(agent, choice, followed, l);
  const effort = isOrch ? undefined : ((rule !== "none" && pickedEffort && (rule === "any" || effortChoices(list, picked, followed, rule).includes(pickedEffort)) ? pickedEffort : undefined) || encodedEffort);
  if (effort) out.effort = effort;
  return out;
}

/** Whether a choice made on one computer can stay on another (#5104, Cindy: a choice the target can't run falls back to
 *  its default): following the model settings always can; a launcher picked by hand only where that computer has it and
 *  can start it. */
export function choiceCarries(choice: ModelChoice, launchers: Launcher[]): boolean {
  if (usesAgyAccount(choice)) return false;
  if (!choice.launcher) return true;
  const l = launchers.find((x) => x.name === choice.launcher);
  return Boolean(l) && !launcherBlock(l);
}
