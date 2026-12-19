import type { AgyProfileView } from "./agy-profiles";
import type { ExecutionSpec } from "./execution";
import { parseExecutionProviderId } from "./execution-id";
import { matches } from "./launcher-models";
import type { PanelProvider, PanelRow } from "./model-panel";

export function isAgyAccount(id?: string): boolean {
  return id === "agy" || Boolean(id?.startsWith("agy@") && id.length > 4);
}

export function agySpecAccount(spec?: ExecutionSpec) {
  const channel = spec?.channel;
  if (channel?.startsWith("shell:") && isAgyAccount(channel.slice(6))) return channel.slice(6);
  if (channel === "native:agy") return "agy";
  if (!channel && spec?.runtime === "agy") return "";
  return undefined;
}

export function isAgyProvider(id: string) {
  return isAgyAccount(id) || agySpecAccount(parseExecutionProviderId(id) ?? undefined) !== undefined;
}

export function usesAgyAccount(choice: ExecutionSpec & { launcher?: string }) {
  return isAgyAccount(choice.launcher) || agySpecAccount(choice) !== undefined;
}

export function agyProduct(providers: PanelProvider[], selected?: string) {
  const accounts = providers.filter(provider => isAgyAccount(provider.id));
  const representative = accounts.find(provider => provider.id === selected) ?? accounts[0];
  const products = providers.flatMap(provider => {
    if (!isAgyAccount(provider.id)) return [provider];
    return provider === accounts[0] ? [representative] : [];
  });
  return { accounts, products, representative };
}

export function agyBindings(profiles: readonly AgyProfileView[]) {
  const owners = new Map<string, string>();
  for (const profile of profiles) {
    if (profile.launcher && profile.duplicate_of) owners.set(profile.launcher, profile.duplicate_of);
  }
  const identity = (launcher: string) => owners.get(launcher) ?? launcher;
  const related = (launcher: string) => {
    const group = identity(launcher);
    return [group, ...[...owners.keys()].filter(key => identity(key) === group)].filter(key => key !== launcher);
  };
  const count = (accounts: readonly PanelProvider[]) => new Set(accounts.map(account => identity(account.id))).size;
  return { related, count };
}

export function modelKey(row: Pick<PanelRow, "model">): string {
  return (row.model.variants?.base?.trim() || row.model.resolved?.trim() || row.model.id.trim()).toLowerCase();
}

function accountVariant(account: PanelRow, selected: PanelRow): PanelRow {
  if (!selected.model.variants || account.model.id === selected.model.id) return account;
  const exact = account.provider.models?.find(model => model.id === selected.model.id && !model.custom);
  if (!exact) return account;
  return { ...account, model: exact, setup: { ...account.setup, model: exact.id } };
}

export function withAgyStacks(rows: PanelRow[], query: string, candidates?: PanelRow[]): PanelRow[] {
  const stacks = new Map<string, Map<string, PanelRow>>();
  for (const row of candidates ?? rows) {
    if (!isAgyAccount(row.provider.id) || row.kind !== "model" || row.model.providerDefault) continue;
    const key = modelKey(row);
    const group = stacks.get(key) ?? new Map<string, PanelRow>();
    group.set(row.provider.id, row);
    stacks.set(key, group);
  }
  const seen = new Set<string>();
  return rows.flatMap(row => {
    const key = modelKey(row);
    const group = stacks.get(key);
    if (!group || group.size < 2 || row.kind !== "model" || row.model.providerDefault) return [row];
    if (!isAgyAccount(row.provider.id)) return [row];
    if (seen.has(key)) return [];
    seen.add(key);
    const accounts = [...group.values()];
    const primary = query && [row, ...accounts].find(({ provider, model }) =>
      matches([provider.name, provider.id, model.name, model.id, model.resolved, model.description, ...(model.aliases ?? [])], query));
    const selected = primary || row;
    return [{ ...selected, accounts: accounts.map(account => accountVariant(account, selected)) }];
  });
}
