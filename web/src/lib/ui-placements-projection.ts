import {
  parseUIPlacementVisibility,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementEntry,
  type UIPlacementID,
  type UIPlacementLayout,
  type UIPlacementRecommendation,
  type UIPlacementRegionID,
  type UIPlacementScope,
} from "./ui-placements-wire";

export type UIPlacementFormFactor = "compact" | "regular";

export function webUIPlacementScope(formFactor: UIPlacementFormFactor): UIPlacementScope {
  return uIPlacementScope(`web:${formFactor}`);
}

export function scopeLayers(scope: UIPlacementScope): readonly string[] {
  if (scope === "global") return [scope];
  if (scope === "compact" || scope === "regular") return ["global", scope];
  const clientScope = /^[a-z][a-z0-9_-]*:(compact|regular)$/.exec(scope);
  return clientScope ? ["global", clientScope[1], scope] : [];
}

function byRegion(sheet: readonly UIPlacementBucket[], scopes: readonly string[]) {
  const regions = new Map<UIPlacementRegionID, UIPlacementBucket[]>();
  for (const bucket of sheet) {
    if (!scopes.includes(bucket.scope)) continue;
    const buckets = regions.get(bucket.region_id);
    if (buckets) buckets.push(bucket);
    else regions.set(bucket.region_id, [bucket]);
  }
  for (const buckets of regions.values()) {
    buckets.sort((a, b) => scopes.indexOf(a.scope) - scopes.indexOf(b.scope));
  }
  return regions;
}

export function acceptedPlacementOrder(ids: Iterable<UIPlacementID>, layers: readonly UIPlacementBucket[]) {
  // Resolve membership first. Each order permutes the positions named by its IDs, including dormant anchors.
  let positions = [...new Set([...ids, ...layers.flatMap(({ order }) => order ?? [])])];
  for (const { order } of layers) {
    if (!order?.length) continue;
    const ranked = new Set(order);
    let next = 0;
    positions = positions.map((id) => ranked.has(id) ? order[next++] : id);
  }
  return positions;
}

/** The accepted leaves supply intent. The recommendation supplies only the currently available bindings. */
export function projectUIPlacements(
  layout: UIPlacementLayout,
  recommendation: UIPlacementRecommendation,
  scope: UIPlacementScope,
): UIPlacementBucket[] {
  const scopes = scopeLayers(scope);
  const baseline = byRegion(layout.baseline, scopes);
  const overrides = byRegion(layout.overrides, scopes);
  const available = byRegion(recommendation.baseline, scopes);
  const regions = new Set([...baseline.keys(), ...overrides.keys()]);

  return Array.from(regions, (region_id) => {
    const layers = [...(baseline.get(region_id) ?? []), ...(overrides.get(region_id) ?? [])];
    const entries = new Map<UIPlacementID, UIPlacementEntry>();
    const activeHosts = new Map<UIPlacementID, string[]>();
    let limit: number | undefined;
    let variant: UIPlacementBucket["variant"];
    let indent: UIPlacementBucket["indent"];
    for (const bucket of layers) {
      limit = bucket.limit ?? limit;
      variant = bucket.variant ?? variant;
      if (bucket.indent) indent = { ...indent, ...bucket.indent };
      for (const entry of bucket.entries ?? []) entries.set(entry.id, { ...entries.get(entry.id), ...entry });
    }
    for (const bucket of available.get(region_id) ?? []) {
      for (const { id, binding } of bucket.entries ?? []) {
        if (binding) activeHosts.set(id, binding.hosts);
      }
    }
    const effective = acceptedPlacementOrder(entries.keys(), layers).flatMap((id): UIPlacementEntry[] => {
      const entry = entries.get(id);
      const hosts = activeHosts.get(id);
      if (!entry?.binding || !entry.visibility || !hosts) return [];
      const visibility = parseUIPlacementVisibility(entry.visibility);
      if (typeof visibility !== "string") return [];
      return [{ ...entry, visibility, binding: { ...entry.binding, hosts: entry.binding.hosts.filter((host) => hosts.includes(host)) } }];
    });
    return { scope, region_id, entries: effective.length ? effective : undefined, limit, variant, indent };
  });
}
