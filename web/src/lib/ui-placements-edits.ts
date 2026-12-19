import { acceptedPlacementOrder, scopeLayers } from "./ui-placements-projection";
import { effectiveUIPlacements } from "./ui-placements-effective";
import type { PublicPlacements } from "./ui-placements-client";
import type {
  UIPlacementAdoptRecommendation, UIPlacementBucket, UIPlacementConfirmation, UIPlacementID,
  UIPlacementLeaf, UIPlacementOp, UIPlacementRegionID, UIPlacementScope, UIPlacementTarget,
  UIPlacementUndoGroupedAdoption,
} from "./ui-placements-wire";

type LocalTarget = Omit<UIPlacementTarget, "scope">;
type ScopedEdit<Op extends UIPlacementOp> =
  Op extends UIPlacementAdoptRecommendation
    ? Omit<Op, "confirmed"> & { confirmed: readonly (Omit<UIPlacementConfirmation, "target"> & { target: LocalTarget })[] }
    : Op extends { target: UIPlacementTarget }
      ? Omit<Op, "target"> & { target: LocalTarget }
      : never;

/** The writer supplies the selected scope to every target in the atomic batch. */
export type UIPlacementEdit = ScopedEdit<UIPlacementOp>;

export function scopePlacementEdit(edit: UIPlacementEdit, scope: UIPlacementScope): UIPlacementOp {
  if (edit.op === "adopt_recommendation") {
    return { ...edit, confirmed: edit.confirmed.map((row) => ({ ...row, target: { ...row.target, scope } })) };
  }
  return { ...edit, target: { ...edit.target, scope } };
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
