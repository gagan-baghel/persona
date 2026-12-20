import { acceptedPlacementOrder, scopeLayers } from "./ui-placements-projection";
import { effectiveUIPlacements } from "./ui-placements-effective";
import type { PublicPlacements } from "./ui-placements-client";
import {
  UIPLACEMENT_VISIBILITIES,
  type UIPlacementAdoptRecommendation, type UIPlacementBucket, type UIPlacementConfirmation,
  type UIPlacementEntry, type UIPlacementEntryChoices, type UIPlacementID, type UIPlacementIndent,
  type UIPlacementLeaf, type UIPlacementOp, type UIPlacementRegionID, type UIPlacementRevision,
  type UIPlacementScope, type UIPlacementTarget, type UIPlacementUndoGroupedAdoption,
} from "./ui-placements-wire";

type LocalTarget = Omit<UIPlacementTarget, "scope">;
type ScopedEdit<Op extends UIPlacementOp> =
  Op extends UIPlacementAdoptRecommendation
    ? Omit<Op, "confirmed"> & { confirmed: readonly (Omit<UIPlacementConfirmation, "target"> & { target: LocalTarget })[] }
    : Op extends UIPlacementUndoGroupedAdoption
      ? Op
      : Op extends { target: UIPlacementTarget }
        ? Omit<Op, "target"> & { target: LocalTarget }
        : never;

/** The writer supplies the selected scope to every target in the atomic batch. */
export type UIPlacementEdit = ScopedEdit<UIPlacementOp>;

export function scopePlacementEdit(edit: UIPlacementEdit, scope: UIPlacementScope): UIPlacementOp {
  if (edit.op === "adopt_recommendation") {
    return { ...edit, confirmed: edit.confirmed.map((row) => ({ ...row, target: { ...row.target, scope } })) };
  }
  if (edit.op === "undo_grouped_adoption") return edit;
  return { ...edit, target: { ...edit.target, scope } };
}

/** Return the server-protected single-step undo edit when the current revision carries a matching marker. */
export function buildUndoGroupedAdoptionEdit(
  snapshot: PublicPlacements | undefined,
): UIPlacementUndoGroupedAdoption | undefined {
  if (!snapshot?.protected_undo) return undefined;
  if (snapshot.protected_undo.revision !== snapshot.layout.revision) return undefined;
  return { op: "undo_grouped_adoption", revision: snapshot.layout.revision };
}

function placementHostsMatchScope(scope: UIPlacementScope, hosts: readonly string[]): boolean {
  const separator = scope.indexOf(":");
  return separator < 0 ? hosts.length > 0 : hosts.includes(scope.slice(0, separator));
}

/** Copy selected entries present in both scopes and defined styles available in the destination. Moves preserve the
 * relative order of entries outside the selection. */
export function copyUIPlacementRegion(
  state: PublicPlacements,
  { region_id, from, to, entryIDs }: {
    region_id: UIPlacementRegionID;
    from: UIPlacementScope;
    to: UIPlacementScope;
    entryIDs: readonly UIPlacementID[];
  },
): { scope: UIPlacementScope; operations: UIPlacementEdit[] } {
  const operations: UIPlacementEdit[] = [];
  const forScope = (scope: UIPlacementScope) =>
    effectiveUIPlacements(state, scope).find((bucket) => bucket.region_id === region_id);
  const source = forScope(from);
  const destination = forScope(to);
  const scopes = scopeLayers(to);
  const recommended = scopes.flatMap((scope) => state.recommendation.baseline
    .filter((bucket) => bucket.region_id === region_id && bucket.scope === scope));
  if (!source || !destination || !recommended.length) return { scope: to, operations };

  const destinationEntries = new Map(destination.entries
    ?.filter(({ binding }) => binding && placementHostsMatchScope(to, binding.hosts))
    .map((entry) => [entry.id, entry]));
  if (destination.entries?.length && !destinationEntries.size) return { scope: to, operations };
  const selected = new Set(entryIDs);
  const entries = (source.entries ?? []).filter(({ id, binding }) =>
    selected.has(id) && destinationEntries.has(id) && binding && placementHostsMatchScope(from, binding.hosts));
  for (const { id, visibility } of entries) {
    if (visibility !== undefined && visibility !== destinationEntries.get(id)?.visibility) {
      operations.push({ op: "set_visibility", target: { region_id, id }, visibility });
    }
  }
  if (source.limit !== undefined && source.limit !== destination.limit) {
    operations.push({ op: "set_limit", target: { region_id }, limit: source.limit });
  }
  const variant = source.variant;
  if (variant !== undefined && variant !== destination.variant) {
    const defaultVariant = recommended.findLast((bucket) => bucket.variant !== undefined)?.variant;
    const offered = state.recommendation.variant_choices?.some((choice) =>
      choice.region_id === region_id && scopes.includes(choice.scope) && choice.variants.includes(variant));
    if (variant === defaultVariant || offered) operations.push({ op: "set_variant", target: { region_id }, variant });
  }

  const desiredOrder = entries.map(({ id }) => id);
  const common = new Set(desiredOrder);
  const currentOrder = [...destinationEntries.keys()].filter((id) => common.has(id));
  operations.push(...placementOrderEdits(region_id, currentOrder, desiredOrder));
  return { scope: to, operations };
}

export function placementOrderEdits(
  region_id: UIPlacementRegionID,
  current: readonly UIPlacementID[],
  desiredOrder: readonly UIPlacementID[],
): UIPlacementEdit[] {
  const currentOrder = [...current];
  const operations: UIPlacementEdit[] = [];
  // Place the suffix first so that each anchor already precedes the entries that should follow it.
  for (let i = desiredOrder.length - 2; i >= 0; i--) {
    const id = desiredOrder[i];
    const before_id = desiredOrder[i + 1];
    const index = currentOrder.indexOf(id);
    if (index >= 0 && currentOrder[index + 1] === before_id) continue;
    if (index >= 0) currentOrder.splice(index, 1);
    const anchor = currentOrder.indexOf(before_id);
    if (anchor >= 0) currentOrder.splice(anchor, 0, id);
    operations.push({ op: "move_before", target: { region_id, id }, before_id });
  }
  return operations;
}

type LeafEdit = Exclude<UIPlacementOp, UIPlacementAdoptRecommendation | UIPlacementUndoGroupedAdoption>;
const editedLeaf = {
  set_visibility: "visibility", move_before: "order", set_limit: "limit", set_variant: "variant",
  set_slot: "slot", set_entry_variant: "entry_variant", set_indent: "indent",
} as const satisfies Record<Exclude<LeafEdit["op"], "clear_override">, UIPlacementLeaf>;

function observedLeaf(state: PublicPlacements, edit: LeafEdit, leaf: UIPlacementLeaf) {
  const { scope, region_id, id } = edit.target;
  const scopes = scopeLayers(scope);
  const atScope = (sheet: UIPlacementBucket[]) => scopes.map((layer) =>
    sheet.find((bucket) => bucket.scope === layer && bucket.region_id === region_id));
  const overrides = atScope(state.layout.overrides);
  const layers = [...atScope(state.layout.baseline), ...overrides];
  const available = atScope(state.recommendation.baseline);
  const binding = (buckets: typeof layers, entryID: UIPlacementID) => {
    const value = buckets.flatMap((bucket) => bucket?.entries ?? [])
      .findLast((entry) => entry.id === entryID && entry.binding)?.binding;
    return value && { group: value.group, hosts: value.hosts };
  };
  const entryBinding = id === undefined ? undefined : [binding(layers, id), binding(available, id)];
  const anchor = edit.op === "move_before"
    ? [binding(layers, edit.before_id), binding(available, edit.before_id)]
    : undefined;
  let values;
  if (leaf === "order") {
    const buckets = layers.filter((bucket) => bucket !== undefined);
    const ids = buckets.flatMap((bucket) => bucket.entries?.map((entry) => entry.id) ?? []);
    const effective = state.effective?.find((bucket) => bucket.scope === scope && bucket.region_id === region_id);
    values = [acceptedPlacementOrder(ids, buckets), overrides.at(-1)?.order ?? [], effective?.entries?.map((entry) => entry.id)];
  } else if (leaf === "visibility") {
    values = layers.map((bucket) => bucket?.entries?.find((entry) => entry.id === id)?.visibility);
  } else if (leaf === "indent") {
    const choice = state.recommendation.indent_choices?.find((item) => item.scope === scope && item.region_id === region_id);
    if (!choice) return { values: "", anchorAvailable: false };
    values = [choice, ...layers.map((bucket) => bucket?.indent)];
  } else if (leaf === "limit" || leaf === "variant") {
    values = layers.map((bucket) => bucket?.[leaf]);
  }
  // Distinguish an explicit override from inheritance. A move needs a still accepted and registered anchor.
  const anchorAvailable = anchor?.every((value) => value && placementHostsMatchScope(scope, value.hosts)) ?? true;
  return { values: JSON.stringify([values, entryBinding, anchor]), anchorAvailable };
}

export function canReplayPlacementEdits(previous: PublicPlacements, latest: PublicPlacements, operations: readonly UIPlacementOp[]) {
  return operations.every((edit) => {
    if (edit.op === "adopt_recommendation" || edit.op === "undo_grouped_adoption") return false;
    const leaf = edit.op === "clear_override" ? edit.leaf : editedLeaf[edit.op];
    if (leaf === "slot" || leaf === "entry_variant") return false;
    const before = observedLeaf(previous, edit, leaf);
    const now = observedLeaf(latest, edit, leaf);
    return before.anchorAvailable && now.anchorAvailable && before.values === now.values;
  });
}

export interface RegionAdoptionConfirmation {
  target: LocalTarget;
  leaf: UIPlacementLeaf;
}

export interface RegionAdoptionChange {
  /** Stable selection key, e.g. `${regionId}:${entryId ?? ""}:${leaf}`. */
  key: string;
  regionId: UIPlacementRegionID;
  entryId?: UIPlacementID;
  leaf: UIPlacementLeaf;
  confirmations: readonly RegionAdoptionConfirmation[];
  /** Current effective value (undefined when the entry is not yet adopted into this scope). */
  currentValue: string | undefined;
  /** Effective recommended value that will take effect once confirmed. */
  recommendedValue: string;
  /** True when confirming this change clears/replaces an explicit user override at `scope`. */
  overwritesUserOverride: boolean;
  /** Default checkbox selection: true only for non-overriding changes so user customizations stay protected. */
  defaultSelected: boolean;
}

export interface RegionAdoptionPlan {
  regionId: UIPlacementRegionID;
  scope: UIPlacementScope;
  revision: UIPlacementRevision;
  recommendationDigest: string;
  changes: readonly RegionAdoptionChange[];
  safeCount: number;
  overrideCount: number;
}

export interface RegionAdoptionPlanOptions {
  excludedEntryIds?: ReadonlySet<string>;
  visibilityLockedEntryIds?: ReadonlySet<string>;
}

function hasIndentOverrideFields(indent: UIPlacementIndent | undefined): boolean {
  return Boolean(indent && (indent.heading_units !== undefined || indent.row_units !== undefined || indent.anchor !== undefined));
}

function combinedEntryChoices(
  snapshot: PublicPlacements,
  regionId: UIPlacementRegionID,
  scopes: readonly string[],
): Map<UIPlacementID, UIPlacementEntryChoices> {
  const out = new Map<UIPlacementID, UIPlacementEntryChoices>();
  if (!snapshot.effective) return out;
  for (const layer of scopes) {
    for (const choice of snapshot.recommendation.entry_choices ?? []) {
      if (choice.region_id !== regionId || choice.scope !== layer) continue;
      const prev = out.get(choice.id);
      out.set(choice.id, {
        scope: choice.scope,
        region_id: regionId,
        id: choice.id,
        slots: choice.slots !== undefined ? choice.slots : prev?.slots,
        variants: choice.variants !== undefined ? choice.variants : prev?.variants,
        visibilities: choice.visibilities !== undefined ? choice.visibilities : prev?.visibilities,
      });
    }
  }
  return out;
}

function longestCommonSubsequence(current: readonly UIPlacementID[], desired: readonly UIPlacementID[]): Set<UIPlacementID> {
  const m = current.length;
  const n = desired.length;
  const dp: number[][] = Array.from({ length: m + 1 }, () => new Array<number>(n + 1).fill(0));
  for (let i = m - 1; i >= 0; i--) {
    for (let j = n - 1; j >= 0; j--) {
      dp[i]![j] = current[i] === desired[j]
        ? dp[i + 1]![j + 1]! + 1
        : Math.max(dp[i + 1]![j]!, dp[i]![j + 1]!);
    }
  }
  const kept = new Set<UIPlacementID>();
  let i = 0;
  let j = 0;
  while (i < m && j < n) {
    if (current[i] === desired[j]) {
      kept.add(current[i]!);
      i++;
      j++;
    } else if (dp[i + 1]![j]! >= dp[i]![j + 1]!) {
      i++;
    } else {
      j++;
    }
  }
  return kept;
}

/**
 * Plan a single region's effective recommendation adoption diff at `scope`.
 * - Compares the current effective projection against the combined recommendation layers along `scopeLayers(scope)`.
 * - Marks changes that clear/overwrite an explicit user override at `scope` with `overwritesUserOverride: true` and
 *   `defaultSelected: false` so user customizations stay protected unless explicitly checked.
 * - Skips leaves masked by an ancestor-scope override (which adopting at `scope` cannot change) and skips unsupported
 *   scopes or regions absent from the recommendation.
 */
export function planRegionGroupedAdopt(
  snapshot: PublicPlacements | undefined,
  regionId: UIPlacementRegionID,
  scope: UIPlacementScope,
  options?: RegionAdoptionPlanOptions,
): RegionAdoptionPlan {
  const empty: RegionAdoptionPlan = {
    regionId,
    scope,
    revision: snapshot?.layout.revision ?? ("" as UIPlacementRevision),
    recommendationDigest: snapshot?.recommendation.digest ?? "",
    changes: [],
    safeCount: 0,
    overrideCount: 0,
  };
  if (!snapshot) return empty;
  const scopes = scopeLayers(scope);
  if (!scopes.length) return empty;

  const recLayers = scopes.flatMap((layer) =>
    snapshot.recommendation.baseline.filter((bucket) => bucket.region_id === regionId && bucket.scope === layer));
  if (!recLayers.length) return empty;

  // Combine recommendation layers identically to server `combine(location, r.baseline.layers(location))`.
  const recEntries = new Map<UIPlacementID, UIPlacementEntry>();
  let recLimit: number | undefined;
  let recVariant: UIPlacementBucket["variant"];
  let recIndent: UIPlacementIndent | undefined;
  for (const bucket of recLayers) {
    if (bucket.limit !== undefined) recLimit = bucket.limit;
    if (bucket.variant !== undefined) recVariant = bucket.variant;
    if (bucket.indent) recIndent = { ...recIndent, ...bucket.indent };
    for (const entry of bucket.entries ?? []) {
      recEntries.set(entry.id, { ...recEntries.get(entry.id), ...entry });
    }
  }
  const recOrder = acceptedPlacementOrder(recEntries.keys(), recLayers);

  const effectiveBucket = effectiveUIPlacements(snapshot, scope).find((bucket) => bucket.region_id === regionId);
  const currentEntries = new Map<UIPlacementID, UIPlacementEntry>();
  const currentOrder: UIPlacementID[] = [];
  for (const entry of effectiveBucket?.entries ?? []) {
    if (entry.binding && placementHostsMatchScope(scope, entry.binding.hosts)) {
      currentEntries.set(entry.id, entry);
      currentOrder.push(entry.id);
    }
  }

  const exactOverrides = snapshot.layout.overrides.filter((bucket) => bucket.region_id === regionId && bucket.scope === scope);
  const ancestorOverrides = snapshot.layout.overrides.filter(
    (bucket) => bucket.region_id === regionId && bucket.scope !== scope && scopes.includes(bucket.scope),
  );
  const baseLayers = scopes.flatMap((layer) =>
    snapshot.layout.baseline.filter((bucket) => bucket.region_id === regionId && bucket.scope === layer));

  const hasEntryOverride = (
    buckets: readonly UIPlacementBucket[],
    entryId: UIPlacementID,
    leaf: "visibility" | "slot" | "entry_variant",
  ): boolean =>
    buckets.some((bucket) =>
      (bucket.entries ?? []).some((entry) => {
        if (entry.id !== entryId) return false;
        if (leaf === "visibility") return entry.visibility !== undefined && UIPLACEMENT_VISIBILITIES.includes(entry.visibility);
        if (leaf === "slot") return entry.slot !== undefined;
        return entry.variant !== undefined;
      }),
    );

  const hasOrderOverride = (buckets: readonly UIPlacementBucket[], entryId: UIPlacementID): boolean =>
    buckets.some((bucket) => (bucket.order ?? []).includes(entryId));

  const choicesByEntry = combinedEntryChoices(snapshot, regionId, scopes);
  const unified = Boolean(snapshot.effective);
  const excluded = options?.excludedEntryIds;
  const visLocked = options?.visibilityLockedEntryIds;

  const changes: RegionAdoptionChange[] = [];
  const pushChange = (change: Omit<RegionAdoptionChange, "defaultSelected">) => {
    changes.push({ ...change, defaultSelected: !change.overwritesUserOverride });
  };

  // 1. Entry bindings (unadopted entries) and entry presentation leaves (visibility, slot, entry_variant).
  const recApplicableOrder: UIPlacementID[] = [];
  for (const id of recOrder) {
    if (excluded?.has(id)) continue;
    const recEntry = recEntries.get(id);
    if (!recEntry?.binding || !placementHostsMatchScope(scope, recEntry.binding.hosts)) continue;
    const choices = choicesByEntry.get(id);
    const curEntry = currentEntries.get(id);
    const recVisAllowed =
      recEntry.visibility !== undefined &&
      UIPLACEMENT_VISIBILITIES.includes(recEntry.visibility) &&
      (!choices?.visibilities || choices.visibilities.includes(recEntry.visibility));

    if (!curEntry) {
      // Unadopted entry: confirming `binding` adopts host applicability and seeds visibility when baseline has none.
      const baseVis = baseLayers
        .flatMap((bucket) => bucket.entries ?? [])
        .findLast((entry) => entry.id === id && entry.visibility !== undefined)?.visibility;
      if (baseVis === undefined && !recVisAllowed) continue;
      const seededVis = baseVis ?? recEntry.visibility!;
      const confirmations: RegionAdoptionConfirmation[] = [{ target: { region_id: regionId, id }, leaf: "binding" }];
      if (unified && recEntry.slot && choices?.slots?.includes(recEntry.slot)) {
        confirmations.push({ target: { region_id: regionId, id }, leaf: "slot" });
      }
      if (unified && recEntry.variant && choices?.variants?.includes(recEntry.variant)) {
        confirmations.push({ target: { region_id: regionId, id }, leaf: "entry_variant" });
      }
      pushChange({
        key: `${regionId}:${id}:binding`,
        regionId,
        entryId: id,
        leaf: "binding",
        confirmations,
        currentValue: undefined,
        recommendedValue: seededVis,
        overwritesUserOverride: false,
      });
      continue;
    }

    recApplicableOrder.push(id);

    // Accepted entry: check visibility diff.
    if (!visLocked?.has(id) && recVisAllowed && recEntry.visibility !== curEntry.visibility) {
      if (!hasEntryOverride(ancestorOverrides, id, "visibility")) {
        pushChange({
          key: `${regionId}:${id}:visibility`,
          regionId,
          entryId: id,
          leaf: "visibility",
          confirmations: [{ target: { region_id: regionId, id }, leaf: "visibility" }],
          currentValue: curEntry.visibility,
          recommendedValue: recEntry.visibility!,
          overwritesUserOverride: hasEntryOverride(exactOverrides, id, "visibility"),
        });
      }
    }

    // Accepted entry: check entry slot diff (only when negotiated entry_choices offers slots).
    if (unified && recEntry.slot && choices?.slots?.includes(recEntry.slot) && recEntry.slot !== curEntry.slot) {
      if (!hasEntryOverride(ancestorOverrides, id, "slot")) {
        pushChange({
          key: `${regionId}:${id}:slot`,
          regionId,
          entryId: id,
          leaf: "slot",
          confirmations: [{ target: { region_id: regionId, id }, leaf: "slot" }],
          currentValue: curEntry.slot,
          recommendedValue: recEntry.slot,
          overwritesUserOverride: hasEntryOverride(exactOverrides, id, "slot"),
        });
      }
    }

    // Accepted entry: check entry variant diff (only when negotiated entry_choices offers variants).
    if (unified && recEntry.variant && choices?.variants?.includes(recEntry.variant) && recEntry.variant !== curEntry.variant) {
      if (!hasEntryOverride(ancestorOverrides, id, "entry_variant")) {
        pushChange({
          key: `${regionId}:${id}:entry_variant`,
          regionId,
          entryId: id,
          leaf: "entry_variant",
          confirmations: [{ target: { region_id: regionId, id }, leaf: "entry_variant" }],
          currentValue: curEntry.variant,
          recommendedValue: recEntry.variant,
          overwritesUserOverride: hasEntryOverride(exactOverrides, id, "entry_variant"),
        });
      }
    }
  }

  // 2. Relative order diffs among currently accepted entries.
  const recApplicableSet = new Set<UIPlacementID>(recApplicableOrder);
  const currentCommon = currentOrder.filter((id) => recApplicableSet.has(id));
  if (currentCommon.length > 1) {
    const keptInPlace = longestCommonSubsequence(currentCommon, recApplicableOrder);
    // Iterate in reverse recommended order so each confirmed anchor is placed cleanly before earlier movers.
    for (let idx = recApplicableOrder.length - 1; idx >= 0; idx--) {
      const id = recApplicableOrder[idx]!;
      if (keptInPlace.has(id)) continue;
      if (hasOrderOverride(ancestorOverrides, id)) continue;
      const curPos = currentCommon.indexOf(id);
      if (curPos < 0 || curPos === idx) continue;
      pushChange({
        key: `${regionId}:${id}:order`,
        regionId,
        entryId: id,
        leaf: "order",
        confirmations: [{ target: { region_id: regionId, id }, leaf: "order" }],
        currentValue: String(curPos + 1),
        recommendedValue: String(idx + 1),
        overwritesUserOverride: hasOrderOverride(exactOverrides, id),
      });
    }
  }

  // 3. Region limit diff.
  if (recLimit !== undefined && effectiveBucket?.limit !== recLimit) {
    const ancestorLimit = ancestorOverrides.some((bucket) => bucket.limit !== undefined);
    if (!ancestorLimit) {
      pushChange({
        key: `${regionId}::limit`,
        regionId,
        leaf: "limit",
        confirmations: [{ target: { region_id: regionId }, leaf: "limit" }],
        currentValue: effectiveBucket?.limit !== undefined ? String(effectiveBucket.limit) : undefined,
        recommendedValue: String(recLimit),
        overwritesUserOverride: exactOverrides.some((bucket) => bucket.limit !== undefined),
      });
    }
  }

  // 4. Region variant diff.
  if (recVariant !== undefined && effectiveBucket?.variant !== recVariant) {
    const ancestorVariant = ancestorOverrides.some((bucket) => bucket.variant !== undefined);
    if (!ancestorVariant) {
      pushChange({
        key: `${regionId}::variant`,
        regionId,
        leaf: "variant",
        confirmations: [{ target: { region_id: regionId }, leaf: "variant" }],
        currentValue: effectiveBucket?.variant,
        recommendedValue: recVariant,
        overwritesUserOverride: exactOverrides.some((bucket) => bucket.variant !== undefined),
      });
    }
  }

  // 5. Region indentation diff (exact-scope declared indent_choices only).
  const indentChoice = snapshot.recommendation.indent_choices?.find(
    (choice) => choice.scope === scope && choice.region_id === regionId,
  );
  if (indentChoice) {
    const recHeading = recIndent?.heading_units ?? indentChoice.default_heading_units;
    const recRow = recIndent?.row_units ?? indentChoice.default_row_units;
    const recAnchor = recIndent?.anchor ?? indentChoice.default_anchor;
    const curHeading = effectiveBucket?.indent?.heading_units ?? indentChoice.default_heading_units;
    const curRow = effectiveBucket?.indent?.row_units ?? indentChoice.default_row_units;
    const curAnchor = effectiveBucket?.indent?.anchor ?? indentChoice.default_anchor;
    const recAllowed =
      recHeading >= indentChoice.min_heading_units &&
      recHeading <= indentChoice.max_heading_units &&
      recRow >= indentChoice.min_row_units &&
      recRow <= indentChoice.max_row_units &&
      indentChoice.anchors.includes(recAnchor);
    const curStr = `${curHeading}:${curRow}:${curAnchor}`;
    const recStr = `${recHeading}:${recRow}:${recAnchor}`;
    if (recAllowed && curStr !== recStr) {
      const ancestorIndent = ancestorOverrides.some((bucket) => hasIndentOverrideFields(bucket.indent));
      if (!ancestorIndent) {
        pushChange({
          key: `${regionId}::indent`,
          regionId,
          leaf: "indent",
          confirmations: [{ target: { region_id: regionId }, leaf: "indent" }],
          currentValue: curStr,
          recommendedValue: recStr,
          overwritesUserOverride: exactOverrides.some((bucket) => hasIndentOverrideFields(bucket.indent)),
        });
      }
    }
  }

  const safeCount = changes.filter((c) => !c.overwritesUserOverride).length;
  return {
    regionId,
    scope,
    revision: snapshot.layout.revision,
    recommendationDigest: snapshot.recommendation.digest,
    changes,
    safeCount,
    overrideCount: changes.length - safeCount,
  };
}

/** Build one atomic `adopt_recommendation` edit for the user's selected changes in a region plan. */
export function buildGroupedAdoptEdit(
  plan: RegionAdoptionPlan,
  selectedKeys: ReadonlySet<string>,
): UIPlacementEdit | undefined {
  const confirmed: RegionAdoptionConfirmation[] = [];
  for (const change of plan.changes) {
    if (!selectedKeys.has(change.key)) continue;
    confirmed.push(...change.confirmations);
  }
  if (!confirmed.length) return undefined;
  return {
    op: "adopt_recommendation",
    revision: plan.revision,
    recommendation_digest: plan.recommendationDigest,
    confirmed,
  };
}
