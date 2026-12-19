import type { PublicPlacements } from "./ui-placements-client";
import { projectUIPlacements } from "./ui-placements-projection";
import type { UIPlacementScope } from "./ui-placements-wire";

export function effectiveUIPlacements(snapshot: PublicPlacements | undefined, scope: UIPlacementScope) {
  if (!snapshot) return [];
  if (snapshot.effective) {
    const sheet = snapshot.effective.filter((bucket) => bucket.scope === scope);
    if (sheet.length || scope.startsWith("web:") || !scope.includes(":")) return sheet;
  }
  return projectUIPlacements(snapshot.layout, snapshot.recommendation, scope);
}

/** Reorder adopted positions while leaving unadopted entries in their shipped slots. */
export function orderPlacementGroup<EntryID extends string>(
  catalog: readonly EntryID[], liveById: ReadonlyMap<string, unknown> | ReadonlySet<string>,
): EntryID[] {
  const members = new Set<string>(catalog);
  const projected = [...liveById.keys()].filter((id): id is EntryID => members.has(id));
  let next = 0;
  return catalog.map((id) => liveById.has(id) ? projected[next++]! : id);
}
