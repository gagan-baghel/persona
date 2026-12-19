import { parseUIPlacementVisibility } from '../models/UIPlacementsWire';
import type { UIPlacementBucket, UIPlacementConfirmation, UIPlacementEntry, UIPlacementEntryChoices, UIPlacementID, UIPlacementLayout, UIPlacementOp, UIPlacementPatch,
  UIPlacementRecommendation, UIPlacementRegionID, UIPlacementTarget, UIPlacementVariantID, UIPlacementVisibility } from '../models/UIPlacementsWire';
import type { UIPlacementEditorStatus } from './UIPlacementReads';
import type { UIPlacementRead } from './UIPlacementsLegacyCompat';

export type UIPlacementFormFactor = 'compact' | 'regular';

export function harmonyPlacementScope(formFactor: UIPlacementFormFactor): string {
  return 'harmony:' + formFactor;
}

export interface UIPlacementRegion {
  id: UIPlacementRegionID;
  entries: readonly UIPlacementID[];
  variants: readonly UIPlacementVariantID[];
}

export interface ProjectedPlacementBucket extends UIPlacementBucket {
  entry_choices?: UIPlacementEntryChoices[];
}

function layers(sheet: readonly UIPlacementBucket[], region: UIPlacementRegionID, scopes: readonly string[]): UIPlacementBucket[] {
  const result: UIPlacementBucket[] = [];
  for (const scope of scopes) {
    const layer = sheet.find((bucket: UIPlacementBucket) => bucket?.scope === scope && bucket.region_id === region);
    if (layer) result.push(layer);
  }
  return result;
}

// A partial order moves only the named entries, leaving the other slots in place.
function applyOrder(ids: string[], order: readonly string[]): string[] {
  const available = new Set(ids);
  const ranked = new Set(order.filter((id: string) => available.has(id)));
  const ordered = Array.from(ranked);
  let index = 0;
  return ids.map((id: string) => ranked.has(id) ? ordered[index++] : id);
}

function combine(region: UIPlacementRegion, scope: string, buckets: UIPlacementBucket[]): UIPlacementBucket {
  const byId = new Map<UIPlacementID, UIPlacementEntry>();
  const result: UIPlacementBucket = { region_id: region.id, scope, entries: [] };
  for (const bucket of buckets) {
    for (const entry of Array.isArray(bucket.entries) ? bucket.entries : []) {
      if (!entry || !region.entries.includes(entry.id)) continue;
      let accepted = byId.get(entry.id);
      if (!accepted) {
        accepted = { id: entry.id };
        byId.set(entry.id, accepted);
      }
      if (Array.isArray(entry.binding?.hosts)) accepted.binding = entry.binding;
      if (entry.slot !== undefined) accepted.slot = entry.slot;
      if (entry.variant !== undefined) accepted.variant = entry.variant;
      if (entry.visibility !== undefined) {
        const visibility = parseUIPlacementVisibility(entry.visibility);
        if (typeof visibility === 'string') accepted.visibility = visibility;
      }
    }
    if (bucket.limit !== undefined && Number.isInteger(bucket.limit) && bucket.limit >= 0) result.limit = bucket.limit;
    if (bucket.variant !== undefined && region.variants.includes(bucket.variant)) result.variant = bucket.variant;
  }

  let ids = Array.from(byId.keys());
  for (const bucket of buckets) {
    if (Array.isArray(bucket.order)) ids = applyOrder(ids, bucket.order);
  }
  result.entries = ids.map((id: UIPlacementID) => byId.get(id)!);
  return result;
}

export function resolveUIPlacementBuckets(region: UIPlacementRegion, formFactor: UIPlacementFormFactor,
  baseline: readonly UIPlacementBucket[], overrides: readonly UIPlacementBucket[] = []): UIPlacementBucket {
  const clientScope = harmonyPlacementScope(formFactor);
  const scopes = ['global', formFactor, clientScope];
  return combine(region, clientScope, [
    ...layers(baseline, region.id, scopes),
    ...layers(overrides, region.id, scopes),
  ]);
}

/** The recommendation supplies current availability. Presentation leaves come from the accepted layout. */
export function projectUIPlacements(layout: UIPlacementLayout, recommendation: UIPlacementRecommendation,
  region: UIPlacementRegion, formFactor: UIPlacementFormFactor): ProjectedPlacementBucket {
  const accepted: ProjectedPlacementBucket = resolveUIPlacementBuckets(region, formFactor, layout.baseline, layout.overrides);
  const active = resolveUIPlacementBuckets(region, formFactor, recommendation.baseline);
  const entries: UIPlacementEntry[] = [];
  for (const entry of accepted.entries ?? []) {
    const binding = entry.binding;
    if (!entry.visibility || !binding?.hosts.includes('harmony')) continue;
    const available = active.entries?.find((candidate: UIPlacementEntry) => candidate.id === entry.id);
    if (!available?.binding?.hosts.includes('harmony')) continue;
    entry.binding = { group: binding.group, hosts: ['harmony'] };
    entries.push(entry);
  }
  accepted.entries = entries;
  if (Array.isArray(recommendation.entry_choices)) {
    const byId = new Map<UIPlacementID, UIPlacementEntryChoices>();
    for (const scope of ['global', formFactor, accepted.scope]) {
      for (const choice of recommendation.entry_choices) {
        if (choice.scope !== scope || choice.region_id !== region.id || !hasHarmonyBinding(entryIn(active, choice.id))) continue;
        let merged = byId.get(choice.id);
        if (!merged) {
          merged = { scope: accepted.scope, region_id: region.id, id: choice.id };
          byId.set(choice.id, merged);
        }
        if (choice.slots !== undefined) merged.slots = choice.slots;
        if (choice.variants !== undefined) merged.variants = choice.variants;
        if (choice.visibilities !== undefined) merged.visibilities = choice.visibilities;
      }
    }
    accepted.entry_choices = Array.from(byId.values());
  }
  return accepted;
}

export type UIPlacementChoice = UIPlacementVisibility | 'restore';

export interface UIPlacementOption {
  id: UIPlacementID;
  label: string;
  defaultVisibility: UIPlacementVisibility;
  // An existing native menu can predate its first accepted Hub binding.
  unboundVisibility?: UIPlacementVisibility;
  fixedOrder?: boolean;
  menuOnly?: boolean;
}

export interface UIPlacementRow {
  region: UIPlacementRegion;
  id: UIPlacementID;
  label: string;
  visibility: UIPlacementVisibility;
  canEdit: boolean;
  canRestore: boolean;
  menuOnly?: boolean;
  moveUp?: UIPlacementID;
  moveDown?: UIPlacementID;
}

export interface NativePlacementActions {
  visibility: Map<UIPlacementID, UIPlacementVisibility>;
  edited: Set<UIPlacementID>;
  orders: UIPlacementID[][];
  presentation?: ProjectedPlacementBucket;
}

/** Use the bundled positions until the Hub accepts a binding. Native order stays until an order leaf is accepted. */
export function nativePlacementActions(read: UIPlacementRead | undefined, region: UIPlacementRegion,
  formFactor: UIPlacementFormFactor, options: readonly UIPlacementOption[], pinOnlyOnEdit: boolean): NativePlacementActions {
  const visibility = new Map<UIPlacementID, UIPlacementVisibility>();
  for (const option of options) visibility.set(option.id, option.unboundVisibility ?? option.defaultVisibility);
  const edited = new Set<UIPlacementID>();
  const orders: UIPlacementID[][] = [];
  if (!read) return { visibility, edited, orders };
  const projected = projectUIPlacements(read.layout, read.recommendation, region, formFactor);
  const overrides = resolveUIPlacementBuckets(region, formFactor, [], read.layout.overrides);
  for (const entry of projected.entries ?? []) {
    if (hasVisibilityOverride(overrides, entry.id)) edited.add(entry.id);
    // A Web baseline can already pin a message action when HarmonyOS adopts only its binding.
    if (pinOnlyOnEdit && entry.visibility === 'pinned' && visibility.get(entry.id) === 'more' && !edited.has(entry.id)) continue;
    if (entry.visibility) visibility.set(entry.id, entry.visibility);
  }
  const scopes = ['global', formFactor, harmonyPlacementScope(formFactor)];
  for (const bucket of [...layers(read.layout.baseline, region.id, scopes), ...layers(read.layout.overrides, region.id, scopes)]) {
    if (Array.isArray(bucket.order)) {
      const available = bucket.order.filter((id: UIPlacementID) => entryIn(projected, id) !== undefined);
      if (available.length > 1) orders.push(available);
    }
  }
  return { visibility, edited, orders, presentation: read.entryPresentation ? projected : undefined };
}

export function nativeActionOrder(ids: string[], layout: NativePlacementActions): string[] {
  for (const order of layout.orders) ids = applyOrder(ids, order);
  return ids;
}

function hasHarmonyBinding(entry: UIPlacementEntry | undefined): boolean {
  return entry?.binding?.hosts.includes('harmony') === true;
}

export function entryIn(bucket: UIPlacementBucket | undefined, id: UIPlacementID): UIPlacementEntry | undefined {
  return Array.isArray(bucket?.entries) ? bucket.entries.find((entry: UIPlacementEntry) => entry?.id === id) : undefined;
}

export function scopedOverride(read: UIPlacementRead, region: UIPlacementRegion, formFactor: UIPlacementFormFactor): UIPlacementBucket | undefined {
  return read.layout.overrides.find((bucket: UIPlacementBucket) =>
    bucket?.scope === harmonyPlacementScope(formFactor) && bucket.region_id === region.id);
}

function hasVisibilityOverride(bucket: UIPlacementBucket | undefined, id: UIPlacementID): boolean {
  const visibility = entryIn(bucket, id)?.visibility;
  return visibility !== undefined && typeof parseUIPlacementVisibility(visibility) === 'string';
}

export function placementEditorWritable(status: UIPlacementEditorStatus): boolean {
  return status === 'ready' || status === 'conflict' || status === 'failed';
}

export function harmonyPlacementRows(read: UIPlacementRead | undefined, region: UIPlacementRegion, formFactor: UIPlacementFormFactor,
  status: UIPlacementEditorStatus, options: readonly UIPlacementOption[], native?: NativePlacementActions): UIPlacementRow[] {
  const projected = read && !native ? projectUIPlacements(read.layout, read.recommendation, region, formFactor) : undefined;
  const recommended = read ? resolveUIPlacementBuckets(region, formFactor, read.recommendation.baseline) : undefined;
  const override = read ? scopedOverride(read, region, formFactor) : undefined;
  const writable = !!read?.recommendation.digest && placementEditorWritable(status);
  const ids = options.map((option: UIPlacementOption) => option.id);
  const ordered = native ? nativeActionOrder(ids, native) : applyOrder(ids, (projected?.entries ?? []).map((entry: UIPlacementEntry) => entry.id));
  const byID = new Map(options.map((option: UIPlacementOption): [UIPlacementID, UIPlacementOption] => [option.id, option]));
  const last = new Map<UIPlacementVisibility, UIPlacementRow>();
  return ordered.map((id: UIPlacementID): UIPlacementRow => {
    const option = byID.get(id)!;
    const canEdit = writable && hasHarmonyBinding(entryIn(recommended, option.id));
    const visibility = native?.visibility.get(id) ?? entryIn(projected, id)?.visibility ?? option.defaultVisibility;
    const row: UIPlacementRow = {
      region, id, label: option.label, visibility, canEdit, canRestore: canEdit && hasVisibilityOverride(override, id),
    };
    if (option.menuOnly) row.menuOnly = true;
    if (!option.fixedOrder && (visibility === 'pinned' || (native && visibility === 'more')) &&
      hasHarmonyBinding(entryIn(recommended, id))) {
      const previous = last.get(visibility);
      if (previous) {
        row.moveUp = previous.id;
        previous.moveDown = id;
      }
      last.set(visibility, row);
    }
    return row;
  });
}

export function placementMovePatch(read: UIPlacementRead, formFactor: UIPlacementFormFactor,
  row: UIPlacementRow, delta: -1 | 1): UIPlacementPatch | undefined {
  const neighbor = delta < 0 ? row.moveUp : row.moveDown;
  if (!row.canEdit || !neighbor) return undefined;
  const target: UIPlacementTarget = {
    scope: harmonyPlacementScope(formFactor), region_id: row.region.id, id: delta < 0 ? row.id : neighbor,
  };
  const anchor: UIPlacementTarget = { ...target, id: delta < 0 ? neighbor : row.id };
  const operations = placementBindingOperations(read, row.region, formFactor, target, row.visibility);
  operations.push(...placementBindingOperations(read, row.region, formFactor, anchor, row.visibility));
  operations.push({ op: 'move_before', target, before_id: anchor.id! });
  return { owner: read.layout.owner, revision: read.layout.revision, operations };
}

export function placementResetPatch(read: UIPlacementRead, region: UIPlacementRegion,
  formFactor: UIPlacementFormFactor): UIPlacementPatch | undefined {
  const overrides = scopedOverride(read, region, formFactor);
  if (!overrides || !read.recommendation.digest) return undefined;
  const recommended = resolveUIPlacementBuckets(region, formFactor, read.recommendation.baseline);
  const scope = harmonyPlacementScope(formFactor);
  const operations: UIPlacementOp[] = [];
  for (const id of region.entries) {
    if (!hasHarmonyBinding(entryIn(recommended, id))) continue;
    const target: UIPlacementTarget = { scope, region_id: region.id, id };
    if (hasVisibilityOverride(overrides, id)) operations.push({ op: 'clear_override', target, leaf: 'visibility' });
    if (overrides.order?.includes(id)) operations.push({ op: 'clear_override', target, leaf: 'order' });
  }
  if (overrides.limit !== undefined && recommended.entries?.some(hasHarmonyBinding)) {
    operations.push({ op: 'clear_override', target: { scope, region_id: region.id }, leaf: 'limit' });
  }
  // The placement protocol caps a transaction at 64 operations. Large prompt libraries can need another transaction.
  return operations.length ? { owner: read.layout.owner, revision: read.layout.revision, operations: operations.slice(0, 64) } : undefined;
}

export function placementBindingOperations(read: UIPlacementRead, region: UIPlacementRegion, formFactor: UIPlacementFormFactor,
  target: UIPlacementTarget, adoptVisibility?: UIPlacementVisibility): UIPlacementOp[] {
  const accepted = resolveUIPlacementBuckets(region, formFactor, read.layout.baseline, read.layout.overrides);
  const entry = entryIn(accepted, target.id!);
  if (hasHarmonyBinding(entry)) return [];
  const confirmed: UIPlacementConfirmation[] = [{ target, leaf: 'binding' }];
  if (adoptVisibility && entry?.visibility !== undefined && entry.visibility !== adoptVisibility) {
    confirmed.push({ target, leaf: 'visibility' });
  }
  return [{ op: 'adopt_recommendation', revision: read.layout.revision, recommendation_digest: read.recommendation.digest, confirmed }];
}

export function placementVisibilityPatch(read: UIPlacementRead, region: UIPlacementRegion, formFactor: UIPlacementFormFactor,
  id: UIPlacementID, choice: UIPlacementChoice, adoptNativeDefault: boolean = false): UIPlacementPatch | undefined {
  const recommended = resolveUIPlacementBuckets(region, formFactor, read.recommendation.baseline);
  const recommendation = entryIn(recommended, id);
  if (!read.recommendation.digest || !hasHarmonyBinding(recommendation)) return undefined;
  const target: UIPlacementTarget = { scope: harmonyPlacementScope(formFactor), region_id: region.id, id };
  const revision = read.layout.revision;
  const operations: UIPlacementOp[] = [];
  if (choice === 'restore') {
    if (!hasVisibilityOverride(scopedOverride(read, region, formFactor), id)) return undefined;
    operations.push({ op: 'clear_override', target, leaf: 'visibility' });
  } else {
    operations.push(...placementBindingOperations(read, region, formFactor, target, adoptNativeDefault ? recommendation?.visibility : undefined));
    operations.push({ op: 'set_visibility', target, visibility: choice });
  }
  return { owner: read.layout.owner, revision, operations };
}
