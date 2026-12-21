// Model-first projection for the unified anchored Assistant model picker: flattens pickable launchers into a single
// deduplicated list of human-named models grouped by series while matching each model to the best runnable route.
import { type RecommendedPick } from "./execution";
import { quickPicks } from "./launcher-column";
import { matches } from "./launcher-models";
import { cleanModelId, validModelId } from "./model-id";
import { familyBlocks, type FamilyModelRef, type PanelBlock } from "./model-families";
import type { ModelGroupRule } from "./model-group-rules";
import {
  RECENT_MAX,
  matchesQuery,
  panelSections,
  type PanelConfig,
  type PanelFavorite,
  type PanelModel,
  type PanelOverrides,
  type PanelProvider,
  type PanelRow,
  type PanelState,
} from "./model-panel";
import { isCurrentModel } from "./model-switch";
import { isAgyAccount, modelKey, withAgyStacks } from "./agy-account-group";

export type ModelFirstRecommendation = RecommendedPick & { launcher?: string };

export interface ModelFirstInput {
  providers: PanelProvider[];
  state: PanelState;
  query: string;
  favorites: PanelFavorite[];
  recent: PanelConfig[];
  overrides: PanelOverrides;
  openFamilies: ReadonlySet<string>;
  recommended?: readonly ModelFirstRecommendation[];
  /** The user's own model groups (lib/model-group-rules.ts), tried before the series recognized by themselves. */
  groupRules?: readonly ModelGroupRule[];
}

export interface ModelFirstResult {
  /** Quick picks (up to three distinct favorites/recent setups) belonging to pickable providers. */
  quick: PanelRow[];
  /** Deduplicated model rows (or search matches + optional typed custom entry) in rendered order. */
  rows: PanelRow[];
  /** Grouped blocks for browse mode; empty while searching. */
  blocks: PanelBlock[];
  /** True while at least one pickable provider is still loading its model list. */
  loading: boolean;
  /** True when two or more pickable providers exist so route tags add useful context. */
  multiProvider: boolean;
}

const isSyntheticDefault = (row: Pick<PanelRow, "model">) => Boolean(row.model.providerDefault) || row.model.id === "default";

function matchesRecommended(pick: ModelFirstRecommendation, row: PanelRow): boolean {
  if (isSyntheticDefault(row) || /^opusplan(?:\[1m\])?$/i.test(row.model.id)) return false;
  if (pick.verdict.level === "blocked" || !pick.verdict.recommended || pick.verdict.tier === "bridged_experimental") {
    return false;
  }
  const launcherMatches = pick.launcher
    ? pick.launcher === row.provider.id
    : Boolean(pick.spec.runtime && pick.spec.runtime === row.provider.engine);
  if (!launcherMatches || !pick.spec.model ||
    (row.setup.runtime && pick.spec.runtime !== row.setup.runtime) ||
    (row.setup.channel && pick.spec.channel !== row.setup.channel)) return false;
  const target = pick.spec.model.toLowerCase();
  const candidates = [row.model.id, row.model.resolved, row.model.variants?.base, ...(row.model.aliases ?? [])];
  return candidates.some((c) => c?.toLowerCase() === target);
}

interface RankedCandidate {
  row: PanelRow;
  rank: readonly [number, number, number, number, number, number];
  order: number;
}

function compareRank(a: RankedCandidate["rank"], b: RankedCandidate["rank"]): number {
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return a[i] - b[i];
  }
  return 0;
}

/** Projects `providers` into a clean, deduplicated model-first view sorted by route priority and series/versions. */
export function modelFirstView({
  providers,
  state,
  query,
  favorites,
  recent,
  overrides,
  openFamilies,
  recommended = [],
  groupRules,
}: ModelFirstInput): ModelFirstResult {
  const q = query.trim();
  const pickableProviders = providers.filter((p) => !p.unavailable && !p.locked);
  const loading = pickableProviders.some((p) => p.loading || (p.models === null && !p.error));
  const multiProvider = pickableProviders.length > 1;
  const currentEngine = state.current
    ? providers.find((p) => p.id === state.current?.provider)?.engine
    : undefined;

  const quick = quickPicks({
    providers: pickableProviders,
    state,
    query: "",
    favorites,
    recent,
    overrides,
    openFamilies,
  });

  const candidates: RankedCandidate[] = [];
  const accounts: PanelRow[] = [];
  let seq = 0;
  for (const [providerIdx, p] of providers.entries()) {
    const blocked = Boolean(p.unavailable || p.locked);
    if (blocked && state.current?.provider !== p.id && !isAgyAccount(p.id)) continue;
    const sections = panelSections({
      providers: [p],
      state,
      view: { kind: "provider", provider: p.id },
      query: "",
      favorites: [],
      recent: [],
      overrides,
      fold: false,
      promote: false,
      groupRules,
    });
    const providerRows = sections.filter((s) => s.kind === "provider").flatMap((s) => s.rows).filter((r) => r.kind === "model");
    const hasConcrete = providerRows.some((r) => !isSyntheticDefault(r));
    for (const [rowIdx, row] of providerRows.entries()) {
      if (isAgyAccount(p.id)) accounts.push(row);
      if (blocked && !row.current) continue;
      if (hasConcrete && isSyntheticDefault(row) && !row.current) continue;
      const routes = recommended.filter((rec) => matchesRecommended(rec, row));
      const recommendedRoute = routes.find((rec) => rec.effort === (row.setup.effort ?? "")) ?? routes[0];
      const isRec = Boolean(recommendedRoute);
      const spec = recommendedRoute?.spec;
      if (spec?.model && !isAgyAccount(p.id)) {
        row.setup = { ...row.setup, runtime: spec.runtime, channel: spec.channel, model: spec.model, effort: spec.effort || undefined };
      }
      const sameEngine = Boolean(currentEngine && p.engine === currentEngine);
      candidates.push({
        row,
        order: seq++,
        rank: [
          row.current ? 0 : 1,
          isRec ? 0 : 1,
          sameEngine ? 0 : 1,
          p.isDefault ? 0 : 1,
          providerIdx,
          rowIdx,
        ],
      });
    }
  }

  const chosenByKey = new Map<string, RankedCandidate>();
  for (const cand of candidates) {
    const k = (isAgyAccount(cand.row.provider.id) ? "agy\n" : "route\n") + modelKey(cand.row);
    const prev = chosenByKey.get(k);
    if (!prev || compareRank(cand.rank, prev.rank) < 0) {
      chosenByKey.set(k, { ...cand, order: prev ? Math.min(prev.order, cand.order) : cand.order });
    }
  }

  const deduped = withAgyStacks([...chosenByKey.values()]
    .sort((a, b) => a.order - b.order)
    .map((c) => c.row), q, accounts);

  if (q) {
    const matched = deduped.filter((row) =>
      matches([row.model.name, row.model.id, row.model.resolved, ...(row.model.aliases ?? []), row.model.description, row.provider.name,
        ...(row.accounts ?? []).flatMap(account => [account.provider.name, account.provider.id, account.model.name,
          account.model.id, account.model.resolved, account.model.description, ...(account.model.aliases ?? [])])], q),
    );
    const typed = cleanModelId(q);
    if (
      typed &&
      validModelId(typed) &&
      !matched.some(row => isAgyAccount(row.provider.id) || matchesQuery({ name: "" }, row.model, q)
        || row.accounts?.some(account => matchesQuery({ name: "" }, account.model, q)))
    ) {
      const targetProvider =
        (currentEngine && pickableProviders.find((p) => p.engine === currentEngine && p.typable)) ??
        pickableProviders.find((p) => p.typable);
      if (targetProvider) {
        const model: PanelModel = { id: typed, name: typed, efforts: [], custom: true };
        matched.push({
          key: `typed:${targetProvider.id}\n${typed}`,
          kind: "typed",
          provider: targetProvider,
          model,
          setup: { provider: targetProvider.id, runtime: targetProvider.runtime, channel: targetProvider.channel, model: typed },
          current: false,
          customized: false,
        });
      }
    }
    return { quick, rows: matched, blocks: [], loading, multiProvider };
  }

  const used = (c: PanelConfig | null | undefined, row: PanelRow) =>
    Boolean(c) && c?.provider === row.provider.id && isCurrentModel(row.model, c.model);
  const keep = (row: PanelRow) =>
    row.current ||
    row.customized ||
    used(state.pending, row) ||
    favorites.some((f) => used(f, row)) ||
    recent.slice(0, RECENT_MAX).some((c) => used(c, row));
  const listed = (pid: string) => providers.find((p) => p.id === pid)?.models as readonly FamilyModelRef[] | null | undefined;
  const blocks = familyBlocks(deduped, {
    scope: "model-first",
    fold: true,
    open: openFamilies,
    keep,
    listed,
    mergeProviders: true,
    rules: groupRules,
  });

  if (blocks) {
    return { quick, rows: blocks.flatMap((b) => b.rows), blocks, loading, multiProvider };
  }
  const flat: PanelBlock[] = deduped.length ? [{ key: "model-first\nflat", rows: deduped, older: 0 }] : [];
  return { quick, rows: deduped, blocks: flat, loading, multiProvider };
}
