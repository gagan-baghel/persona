import { knownEngineOrEmpty, normalizeAgentID, otherEngineName } from './AssistantModelSwitchLogic.ts';
import type { ModelProviderInfo } from './ModelProfiles.ts';

const LAUNCHER_PREFIX = 'launcher.';

export function launcherId(providerId: string): string {
  return providerId.startsWith(LAUNCHER_PREFIX) ? providerId.slice(LAUNCHER_PREFIX.length) : providerId;
}

function text(row: Record<string, Object>, key: string): string {
  const value = row[key];
  return typeof value === 'string' ? value.trim() : '';
}

export function modelProviderInfos(rows: readonly Record<string, Object>[]): ModelProviderInfo[] {
  return rows.map((row: Record<string, Object>): ModelProviderInfo => ({
    id: text(row, 'id'),
    name: text(row, 'name'),
    kind: text(row, 'kind'),
    agent: text(row, 'agent'),
    source: text(row, 'source'),
    api: text(row, 'api'),
    model: text(row, 'model'),
    hidden: row['hidden'] === true
  })).filter((provider: ModelProviderInfo): boolean => provider.id !== '');
}

export function modelProviderAgent(provider: ModelProviderInfo): string {
  if (provider.agent) return normalizeAgentID(provider.agent);
  const id = launcherId(provider.id);
  // Older hubs omit Agent metadata for some launchers. Known launcher aliases identify their Agent.
  return (provider.id.startsWith(LAUNCHER_PREFIX) ? knownEngineOrEmpty(id) : '') || 'claude';
}

function repeatedLabels(labels: readonly string[]): Set<string> {
  const seen = new Set<string>();
  const repeated = new Set<string>();
  for (const label of labels) {
    if (seen.has(label)) repeated.add(label);
    seen.add(label);
  }
  return repeated;
}

function distinguishProviderIds(providers: readonly ModelProviderInfo[], labels: string[]): Map<string, string> {
  const repeated = repeatedLabels(labels);
  const used = new Set<string>(labels);
  const result = new Map<string, string>();
  providers.forEach((provider: ModelProviderInfo, index: number): void => {
    let label = labels[index];
    if (repeated.has(label)) {
      const launcherLabel = label + ' (' + launcherId(provider.id) + ')';
      label = used.has(launcherLabel) ? label + ' (' + provider.id + ')' : launcherLabel;
      while (used.has(label)) label += ' (' + provider.id + ')';
      used.add(label);
    }
    result.set(provider.id, label);
  });
  return result;
}

export function modelProviderOptionLabels(
  providers: readonly ModelProviderInfo[], hiddenLabel: string
): Map<string, string> {
  const titles = providers.map((provider: ModelProviderInfo): string => provider.name || launcherId(provider.id));
  const repeated = repeatedLabels(titles);
  const labels = providers.map((provider: ModelProviderInfo, index: number): string => {
    const title = titles[index];
    const name = repeated.has(title) && (provider.kind === 'launcher' || provider.agent || provider.id.startsWith(LAUNCHER_PREFIX))
      ? title + ' · ' + otherEngineName(modelProviderAgent(provider)) : title;
    return provider.hidden ? hiddenLabel.replace('{name}', name) : name;
  });
  return distinguishProviderIds(providers, labels);
}

export function roleLauncherSources(
  providers: readonly ModelProviderInfo[], selectedId: string, selectedName: string = launcherId(selectedId)
): ModelProviderInfo[] {
  const choices = providers.filter((provider: ModelProviderInfo): boolean =>
    (!provider.kind || provider.kind === 'launcher') && provider.id.startsWith(LAUNCHER_PREFIX) &&
    (!provider.hidden || provider.id === selectedId));
  if (selectedId.startsWith(LAUNCHER_PREFIX) && !choices.some((provider: ModelProviderInfo): boolean => provider.id === selectedId)) {
    choices.push({ id: selectedId, name: selectedName, kind: 'launcher' });
  }
  return choices;
}

export function groupRoleSources(sources: readonly ModelProviderInfo[]): Map<string, ModelProviderInfo[]> {
  const groups = new Map<string, ModelProviderInfo[]>();
  for (const source of sources) {
    const agent = modelProviderAgent(source);
    const group = groups.get(agent);
    if (group) group.push(source);
    else groups.set(agent, [source]);
  }
  return groups;
}

export function roleSourceLabels(sources: readonly ModelProviderInfo[], builtInLabel: string): Map<string, string> {
  const labels = sources.map((source: ModelProviderInfo): string => {
    const id = launcherId(source.id);
    const builtIn = source.source === 'builtin' || (source.source !== 'persona' && id === modelProviderAgent(source));
    return builtIn ? builtInLabel : source.name || id;
  });
  return distinguishProviderIds(sources, labels);
}
