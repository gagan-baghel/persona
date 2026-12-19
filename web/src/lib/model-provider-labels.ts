import { t } from "../i18n";
import { agentId, collaborationAgentName, isTraeCli } from "./agent-kind";
import { modelProviderTitle, providerAgent, type ModelProvider } from "./model-config";

const LAUNCHER_PREFIX = "launcher.";

export function launcherId(providerId: string): string {
  return providerId.startsWith(LAUNCHER_PREFIX) ? providerId.slice(LAUNCHER_PREFIX.length) : providerId;
}

export function modelProviderAgent(provider?: ModelProvider, id?: string): string {
  const agent = providerAgent(provider, id);
  if (isTraeCli(agent)) return "traex";
  const kind = agentId(agent);
  return kind === "antigravity" ? "agy" : kind;
}

function repeatedLabels(labels: string[]): Set<string> {
  const seen = new Set<string>();
  const repeated = new Set<string>();
  for (const label of labels) {
    if (seen.has(label)) repeated.add(label);
    seen.add(label);
  }
  return repeated;
}

function distinguishProviderIds(providers: ModelProvider[], labels: string[]): Map<string, string> {
  const repeated = repeatedLabels(labels);
  const used = new Set(labels);
  return new Map(providers.map((provider, index) => {
    let label = labels[index];
    if (repeated.has(label)) {
      const suffix = ` (${launcherId(provider.id)})`;
      do { label += suffix; } while (used.has(label));
      used.add(label);
    }
    return [provider.id, label];
  }));
}

/** Flat pickers distinguish same-name connections by Agent, then by their launcher ID if needed. */
export function modelProviderOptionLabels(providers: ModelProvider[]): Map<string, string> {
  const titles = providers.map((provider) => modelProviderTitle(provider) || launcherId(provider.id));
  const duplicates = repeatedLabels(titles);
  const labels = providers.map((provider, index) => {
    const title = titles[index];
    const name = duplicates.has(title) && (provider.kind === "launcher" || provider.agent)
      ? `${title} · ${collaborationAgentName(modelProviderAgent(provider))}`
      : title;
    return provider.hidden ? t("settings-modelconfiguration.provider_hidden", { name }) : name;
  });
  return distinguishProviderIds(providers, labels);
}

/** Keep the saved source available to edit even when the hub now hides it or omits it from the catalog. */
export function roleLauncherSources(providers: ModelProvider[], selectedId: string, selectedName = launcherId(selectedId)): ModelProvider[] {
  const choices = providers.filter((provider) =>
    provider.kind === "launcher" && provider.id.startsWith(LAUNCHER_PREFIX) && (!provider.hidden || provider.id === selectedId));
  if (selectedId.startsWith(LAUNCHER_PREFIX) && !choices.some((provider) => provider.id === selectedId)) {
    return [...choices, { id: selectedId, name: selectedName, kind: "launcher" }];
  }
  return choices;
}

export function groupRoleSources(sources: ModelProvider[]): Map<string, ModelProvider[]> {
  const groups = new Map<string, ModelProvider[]>();
  for (const source of sources) {
    const agent = modelProviderAgent(source);
    const group = groups.get(agent);
    if (group) group.push(source);
    else groups.set(agent, [source]);
  }
  return groups;
}

/** Source pickers already name the Agent in their own field, so same-Agent duplicates need the launcher ID. */
export function roleSourceLabels(sources: ModelProvider[]): Map<string, string> {
  return distinguishProviderIds(sources, sources.map((source) => {
    const native = source.source === "builtin"
      || (source.source !== "persona" && launcherId(source.id) === modelProviderAgent(source));
    return native ? t("settings-collaborationroles.native_source") : modelProviderTitle(source) || launcherId(source.id);
  }));
}
