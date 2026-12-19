// Pure cross-scope diff planner for Settings v2 › Interface Layout Workbench (#28869 Phase 12-5).
// Evaluates every Hub-backed region leaf-by-leaf from source scope to target scope with zero React imports
// and zero side effects, producing both structured review counts/details and the single atomic PATCH batch.
import type { PublicPlacements } from "../../../lib/ui-placements-client";
import { effectiveUIPlacements } from "../../../lib/ui-placements-effective";
import { placementOrderEdits, type UIPlacementEdit } from "../../../lib/ui-placements-edits";
import { scopeLayers } from "../../../lib/ui-placements-projection";
import {
  UIPLACEMENT_VISIBILITIES,
  uIPlacementID,
  uIPlacementRegionID,
  type UIPlacementBucket,
  type UIPlacementEntry,
  type UIPlacementID,
  type UIPlacementRegionID,
  type UIPlacementScope,
} from "../../../lib/ui-placements-wire";
import type { IconName } from "../../../ui/icons";
import { COMPOSER_STATUS_BAR_REGION } from "../../chat/composer-status-bar-placements";
import { resolveSidebarConversationIndent } from "../../sidebar-placements";
import type { WorkbenchItemDef } from "../interface-layout-catalog";
import {
  entryChoicesAt,
  hasIndentFields,
  indentChoicesAt,
  supportsWorkbenchReorder,
  type ResolvedWorkbenchRegion,
} from "../interface-layout-model";

export const MAX_ATOMIC_PATCH_OPS = 64;

export type CopyDiffCategory = "syncable" | "unsupported" | "native_style" | "target_customized";

export type CopyDiffLeaf = "visibility" | "slot" | "entry_variant" | "order" | "limit" | "variant" | "indent";

export interface CopyDiffItem {
  key: string;
  category: CopyDiffCategory;
  regionId: UIPlacementRegionID;
  regionTitleKey: string;
  entryId?: UIPlacementID;
  entryTitleKey?: string;
  entryIcon?: IconName;
  leaf?: CopyDiffLeaf;
  fromValue?: string;
  toValue?: string;
  overwritesTargetCustom?: boolean;
}

export interface CopyScopeDiffPlan {
  sourceScope: UIPlacementScope;
  targetScope: UIPlacementScope;
  operations: UIPlacementEdit[];
  counts: {
    syncable: number;
    unsupported: number;
    nativeStyle: number;
    targetCustomized: number;
  };
  items: {
    syncable: CopyDiffItem[];
    unsupported: CopyDiffItem[];
    nativeStyle: CopyDiffItem[];
    targetCustomized: CopyDiffItem[];
  };
  exceedsBatchLimit: boolean;
}

export function placementHostsMatchScope(scope: UIPlacementScope, hosts: readonly string[]): boolean {
  const separator = scope.indexOf(":");
  return separator < 0 ? hosts.length > 0 : hosts.includes(scope.slice(0, separator));
}

function targetOverrideLeavesAt(
  snapshot: PublicPlacements,
  regionId: UIPlacementRegionID,
  scope: UIPlacementScope,
) {
  const visibility = new Set<string>();
  const slot = new Set<string>();
  const entryVariant = new Set<string>();
  const order = new Set<string>();
  let limit = false;
  let variant = false;
  let indent = false;

  for (const bucket of snapshot.layout.overrides) {
    if (bucket.region_id !== regionId || bucket.scope !== scope) continue;
    if (bucket.limit !== undefined) limit = true;
    if (bucket.variant !== undefined) variant = true;
    if (hasIndentFields(bucket.indent)) indent = true;
    for (const id of bucket.order ?? []) order.add(id);
    for (const entry of bucket.entries ?? []) {
      if (entry.visibility !== undefined && UIPLACEMENT_VISIBILITIES.includes(entry.visibility)) {
        visibility.add(entry.id);
      }
      if (entry.slot) slot.add(entry.id);
      if (entry.variant) entryVariant.add(entry.id);
    }
  }
  return { visibility, slot, entryVariant, order, limit, variant, indent };
}

function indexBucketsByRegion(buckets: readonly UIPlacementBucket[]): Map<UIPlacementRegionID, UIPlacementBucket> {
  const map = new Map<UIPlacementRegionID, UIPlacementBucket>();
  for (const bucket of buckets) map.set(bucket.region_id, bucket);
  return map;
}

/**
 * Evaluate leaf-by-leaf compatibility and differences when applying `from` scope onto `to` scope.
 * Never mutates `snapshot` and never emits operations for unsupported or protected items.
 */
export function planCopyScopeDiff(
  snapshot: PublicPlacements,
  resolvedRegions: readonly ResolvedWorkbenchRegion[],
  from: UIPlacementScope,
  to: UIPlacementScope,
): CopyScopeDiffPlan {
  const operations: UIPlacementEdit[] = [];
  const syncable: CopyDiffItem[] = [];
  const unsupported: CopyDiffItem[] = [];
  const nativeStyle: CopyDiffItem[] = [];
  const targetCustomized: CopyDiffItem[] = [];

  if (from === to) {
    return {
      sourceScope: from,
      targetScope: to,
      operations,
      counts: { syncable: 0, unsupported: 0, nativeStyle: 0, targetCustomized: 0 },
      items: { syncable, unsupported, nativeStyle, targetCustomized },
      exceedsBatchLimit: false,
    };
  }

  const unified = Boolean(snapshot.effective);
  const sourceByRegion = indexBucketsByRegion(effectiveUIPlacements(snapshot, from));
  const targetByRegion = indexBucketsByRegion(effectiveUIPlacements(snapshot, to));
  const targetScopes = scopeLayers(to);

  for (const resolved of resolvedRegions) {
    if (resolved.region.owner !== "ui_placements") continue;
    if (unified && resolved.region.id === COMPOSER_STATUS_BAR_REGION && resolved.items.length === 0) continue;

    const regionId = uIPlacementRegionID(resolved.region.id);
    const sourceBucket = sourceByRegion.get(regionId);
    const targetBucket = targetByRegion.get(regionId);
    if (!sourceBucket) continue;

    const catalogById = new Map<string, WorkbenchItemDef>(
      resolved.region.items.map((item) => [item.id as string, item]),
    );
    const selected = new Set<UIPlacementID>(resolved.liveEntryIds);
    const sourceEntries = (sourceBucket.entries ?? []).filter(
      ({ id, binding }) => selected.has(id) && binding && placementHostsMatchScope(from, binding.hosts),
    );
    if (
      !sourceEntries.length &&
      sourceBucket.limit === undefined &&
      sourceBucket.variant === undefined &&
      !hasIndentFields(sourceBucket.indent)
    ) {
      continue;
    }

    const targetRecBuckets = targetScopes.flatMap((layer) =>
      snapshot.recommendation.baseline.filter((bucket) => bucket.region_id === regionId && bucket.scope === layer),
    );

    const recordUnsupported = (entry: UIPlacementEntry) => {
      const def = catalogById.get(entry.id);
      if (def?.hostProtected) return;
      unsupported.push({
        key: `unsupported:${regionId}:${entry.id}`,
        category: "unsupported",
        regionId,
        regionTitleKey: resolved.region.titleKey,
        entryId: entry.id,
        entryTitleKey: def?.titleKey,
        entryIcon: def?.icon ?? resolved.region.icon,
      });
    };

    if (!targetBucket || !targetRecBuckets.length) {
      for (const entry of sourceEntries) recordUnsupported(entry);
      continue;
    }

    const targetSupported = new Map<UIPlacementID, UIPlacementEntry>();
    for (const entry of targetBucket.entries ?? []) {
      if (entry.binding && placementHostsMatchScope(to, entry.binding.hosts)) {
        targetSupported.set(entry.id, entry);
      }
    }
    if (targetBucket.entries?.length && !targetSupported.size) {
      for (const entry of sourceEntries) recordUnsupported(entry);
      continue;
    }

    const targetChoices = entryChoicesAt(snapshot, regionId, to);
    const targetOverrides = targetOverrideLeavesAt(snapshot, regionId, to);
    const compatibleEntries: UIPlacementEntry[] = [];

    for (const srcEntry of sourceEntries) {
      const def = catalogById.get(srcEntry.id);
      if (def?.hostProtected) continue;
      const dstEntry = targetSupported.get(srcEntry.id);
      if (!dstEntry) {
        recordUnsupported(srcEntry);
        continue;
      }

      compatibleEntries.push(srcEntry);
      const choices = targetChoices.get(srcEntry.id);

      // 1. Visibility leaf
      if (!def?.visibilityLocked && srcEntry.visibility !== undefined && srcEntry.visibility !== dstEntry.visibility) {
        if (choices?.visibilities && !choices.visibilities.includes(srcEntry.visibility)) {
          nativeStyle.push({
            key: `native:${regionId}:${srcEntry.id}:visibility`,
            category: "native_style",
            regionId,
            regionTitleKey: resolved.region.titleKey,
            entryId: srcEntry.id,
            entryTitleKey: def?.titleKey,
            entryIcon: def?.icon ?? resolved.region.icon,
            leaf: "visibility",
            fromValue: srcEntry.visibility,
            toValue: dstEntry.visibility,
          });
        } else {
          operations.push({
            op: "set_visibility",
            target: { region_id: regionId, id: srcEntry.id },
            visibility: srcEntry.visibility,
          });
          const overwritesTargetCustom = targetOverrides.visibility.has(srcEntry.id);
          const item: CopyDiffItem = {
            key: `sync:${regionId}:${srcEntry.id}:visibility`,
            category: "syncable",
            regionId,
            regionTitleKey: resolved.region.titleKey,
            entryId: srcEntry.id,
            entryTitleKey: def?.titleKey,
            entryIcon: def?.icon ?? resolved.region.icon,
            leaf: "visibility",
            fromValue: dstEntry.visibility,
            toValue: srcEntry.visibility,
            overwritesTargetCustom,
          };
          syncable.push(item);
          if (overwritesTargetCustom) {
            targetCustomized.push({ ...item, key: `custom:${regionId}:${srcEntry.id}:visibility`, category: "target_customized" });
          }
        }
      }

      // 2. Entry slot leaf (only when entry presentation is negotiated)
      if (unified && srcEntry.slot !== undefined && srcEntry.slot !== dstEntry.slot) {
        if (choices?.slots?.includes(srcEntry.slot)) {
          operations.push({
            op: "set_slot",
            target: { region_id: regionId, id: srcEntry.id },
            slot: srcEntry.slot,
          });
          const overwritesTargetCustom = targetOverrides.slot.has(srcEntry.id);
          const item: CopyDiffItem = {
            key: `sync:${regionId}:${srcEntry.id}:slot`,
            category: "syncable",
            regionId,
            regionTitleKey: resolved.region.titleKey,
            entryId: srcEntry.id,
            entryTitleKey: def?.titleKey,
            entryIcon: def?.icon ?? resolved.region.icon,
            leaf: "slot",
            fromValue: dstEntry.slot,
            toValue: srcEntry.slot,
            overwritesTargetCustom,
          };
          syncable.push(item);
          if (overwritesTargetCustom) {
            targetCustomized.push({ ...item, key: `custom:${regionId}:${srcEntry.id}:slot`, category: "target_customized" });
          }
        } else {
          nativeStyle.push({
            key: `native:${regionId}:${srcEntry.id}:slot`,
            category: "native_style",
            regionId,
            regionTitleKey: resolved.region.titleKey,
            entryId: srcEntry.id,
            entryTitleKey: def?.titleKey,
            entryIcon: def?.icon ?? resolved.region.icon,
            leaf: "slot",
            fromValue: srcEntry.slot,
            toValue: dstEntry.slot,
          });
        }
      }

      // 3. Entry variant leaf (only when entry presentation is negotiated)
      if (unified && srcEntry.variant !== undefined && srcEntry.variant !== dstEntry.variant) {
        if (choices?.variants?.includes(srcEntry.variant)) {
          operations.push({
            op: "set_entry_variant",
            target: { region_id: regionId, id: srcEntry.id },
            variant: srcEntry.variant,
          });
          const overwritesTargetCustom = targetOverrides.entryVariant.has(srcEntry.id);
          const item: CopyDiffItem = {
            key: `sync:${regionId}:${srcEntry.id}:entry_variant`,
            category: "syncable",
            regionId,
            regionTitleKey: resolved.region.titleKey,
            entryId: srcEntry.id,
            entryTitleKey: def?.titleKey,
            entryIcon: def?.icon ?? resolved.region.icon,
            leaf: "entry_variant",
            fromValue: dstEntry.variant,
            toValue: srcEntry.variant,
            overwritesTargetCustom,
          };
          syncable.push(item);
          if (overwritesTargetCustom) {
            targetCustomized.push({
              ...item,
              key: `custom:${regionId}:${srcEntry.id}:entry_variant`,
              category: "target_customized",
            });
          }
        } else {
          nativeStyle.push({
            key: `native:${regionId}:${srcEntry.id}:entry_variant`,
            category: "native_style",
            regionId,
            regionTitleKey: resolved.region.titleKey,
            entryId: srcEntry.id,
            entryTitleKey: def?.titleKey,
            entryIcon: def?.icon ?? resolved.region.icon,
            leaf: "entry_variant",
            fromValue: srcEntry.variant,
            toValue: dstEntry.variant,
          });
        }
      }
    }

    // 4. Region display limit
    if (sourceBucket.limit !== undefined && sourceBucket.limit !== targetBucket.limit) {
      operations.push({ op: "set_limit", target: { region_id: regionId }, limit: sourceBucket.limit });
      const overwritesTargetCustom = targetOverrides.limit;
      const item: CopyDiffItem = {
        key: `sync:${regionId}:limit`,
        category: "syncable",
        regionId,
        regionTitleKey: resolved.region.titleKey,
        entryIcon: resolved.region.icon,
        leaf: "limit",
        fromValue: targetBucket.limit !== undefined ? String(targetBucket.limit) : undefined,
        toValue: String(sourceBucket.limit),
        overwritesTargetCustom,
      };
      syncable.push(item);
      if (overwritesTargetCustom) {
        targetCustomized.push({ ...item, key: `custom:${regionId}:limit`, category: "target_customized" });
      }
    }

    // 5. Region variant
    const variant = sourceBucket.variant;
    if (variant !== undefined && variant !== targetBucket.variant) {
      const defaultVariant = targetRecBuckets.findLast((bucket) => bucket.variant !== undefined)?.variant;
      const offered = snapshot.recommendation.variant_choices?.some(
        (choice) =>
          choice.region_id === regionId &&
          targetScopes.includes(choice.scope) &&
          choice.variants.includes(variant),
      );
      if (variant === defaultVariant || offered) {
        operations.push({ op: "set_variant", target: { region_id: regionId }, variant });
        const overwritesTargetCustom = targetOverrides.variant;
        const item: CopyDiffItem = {
          key: `sync:${regionId}:variant`,
          category: "syncable",
          regionId,
          regionTitleKey: resolved.region.titleKey,
          entryIcon: resolved.region.icon,
          leaf: "variant",
          fromValue: targetBucket.variant,
          toValue: variant,
          overwritesTargetCustom,
        };
        syncable.push(item);
        if (overwritesTargetCustom) {
          targetCustomized.push({ ...item, key: `custom:${regionId}:variant`, category: "target_customized" });
        }
      } else {
        nativeStyle.push({
          key: `native:${regionId}:variant`,
          category: "native_style",
          regionId,
          regionTitleKey: resolved.region.titleKey,
          entryIcon: resolved.region.icon,
          leaf: "variant",
          fromValue: variant,
          toValue: targetBucket.variant,
        });
      }
    }

    // 5b. Region list indentation (only copy when target scope also declares indent_choices)
    const sourceIndentChoice = indentChoicesAt(snapshot, regionId, from);
    const targetIndentChoice = indentChoicesAt(snapshot, regionId, to);
    if (sourceIndentChoice || hasIndentFields(sourceBucket.indent)) {
      const srcIndent = resolveSidebarConversationIndent(sourceBucket.indent, sourceIndentChoice);
      const srcLabel = `${srcIndent.heading_units}:${srcIndent.row_units}:${srcIndent.anchor}`;
      const srcDiffersFromDefault =
        hasIndentFields(sourceBucket.indent) ||
        (sourceIndentChoice !== undefined &&
          (srcIndent.heading_units !== sourceIndentChoice.default_heading_units ||
            srcIndent.row_units !== sourceIndentChoice.default_row_units ||
            srcIndent.anchor !== sourceIndentChoice.default_anchor));
      if (!targetIndentChoice) {
        if (srcDiffersFromDefault) {
          nativeStyle.push({
            key: `native:${regionId}:indent`,
            category: "native_style",
            regionId,
            regionTitleKey: resolved.region.titleKey,
            entryIcon: resolved.region.icon,
            leaf: "indent",
            fromValue: srcLabel,
          });
        }
      } else {
        const dstIndent = resolveSidebarConversationIndent(targetBucket.indent, targetIndentChoice);
        const dstLabel = `${dstIndent.heading_units}:${dstIndent.row_units}:${dstIndent.anchor}`;
        if (srcLabel !== dstLabel) {
          const allowed =
            srcIndent.heading_units >= targetIndentChoice.min_heading_units &&
            srcIndent.heading_units <= targetIndentChoice.max_heading_units &&
            srcIndent.row_units >= targetIndentChoice.min_row_units &&
            srcIndent.row_units <= targetIndentChoice.max_row_units &&
            targetIndentChoice.anchors.includes(srcIndent.anchor);
          if (allowed) {
            operations.push({ op: "set_indent", target: { region_id: regionId }, indent: { ...srcIndent } });
            const overwritesTargetCustom = targetOverrides.indent;
            const item: CopyDiffItem = {
              key: `sync:${regionId}:indent`,
              category: "syncable",
              regionId,
              regionTitleKey: resolved.region.titleKey,
              entryIcon: resolved.region.icon,
              leaf: "indent",
              fromValue: dstLabel,
              toValue: srcLabel,
              overwritesTargetCustom,
            };
            syncable.push(item);
            if (overwritesTargetCustom) {
              targetCustomized.push({ ...item, key: `custom:${regionId}:indent`, category: "target_customized" });
            }
          } else {
            nativeStyle.push({
              key: `native:${regionId}:indent`,
              category: "native_style",
              regionId,
              regionTitleKey: resolved.region.titleKey,
              entryIcon: resolved.region.icon,
              leaf: "indent",
              fromValue: srcLabel,
              toValue: dstLabel,
            });
          }
        }
      }
    }

    // 6. Relative order of compatible entries
    if (supportsWorkbenchReorder(regionId) && compatibleEntries.length > 1) {
      const desiredOrder = compatibleEntries.map(({ id }) => id);
      const common = new Set<UIPlacementID>(desiredOrder);
      const currentOrder = [...targetSupported.keys()].filter((id) => common.has(id));
      const orderOps = placementOrderEdits(regionId, currentOrder, desiredOrder);
      for (const op of orderOps) {
        operations.push(op);
        if (op.op !== "move_before" || !op.target.id) continue;
        const movedId = uIPlacementID(op.target.id);
        const def = catalogById.get(movedId);
        const overwritesTargetCustom = targetOverrides.order.has(movedId);
        const item: CopyDiffItem = {
          key: `sync:${regionId}:${movedId}:order`,
          category: "syncable",
          regionId,
          regionTitleKey: resolved.region.titleKey,
          entryId: movedId,
          entryTitleKey: def?.titleKey,
          entryIcon: def?.icon ?? resolved.region.icon,
          leaf: "order",
          overwritesTargetCustom,
        };
        syncable.push(item);
        if (overwritesTargetCustom) {
          targetCustomized.push({ ...item, key: `custom:${regionId}:${movedId}:order`, category: "target_customized" });
        }
      }
    }
  }

  return {
    sourceScope: from,
    targetScope: to,
    operations,
    counts: {
      syncable: syncable.length,
      unsupported: unsupported.length,
      nativeStyle: nativeStyle.length,
      targetCustomized: targetCustomized.length,
    },
    items: {
      syncable,
      unsupported,
      nativeStyle,
      targetCustomized,
    },
    exceedsBatchLimit: operations.length > MAX_ATOMIC_PATCH_OPS,
  };
}
