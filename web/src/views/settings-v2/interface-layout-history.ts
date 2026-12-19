// Local Layout History & anti-churn coalescing store for Settings v2 › Interface Layout (#28869 Phase 7-2).
// Loaded lazily inside the InterfaceLayoutPage chunk (never imported by startup/first-screen code).
// Persisted entries are partitioned per hub & sign-in via `scopedKey` (`feed-cache.ts`), so sign-out or
// switching accounts clears prior snapshots and never leaks history across accounts.
import { subscribeCredentialOwner } from "../../lib/api";
import { feedCacheScope, scopedKey } from "../../lib/feed-cache";
import { onManagerChoice, shownManager } from "../../lib/manager-choice";
import type { OverviewEntry } from "../../lib/overview-cards";
import { chosen, readPrefs, type SidebarPrefs } from "../../lib/sidebar-pages";
import type { PrivatePlacements, PublicPlacements } from "../../lib/ui-placements-client";
import { placementOrderEdits, type UIPlacementEdit } from "../../lib/ui-placements-edits";
import { effectiveUIPlacements } from "../../lib/ui-placements-effective";
import { scopeLayers } from "../../lib/ui-placements-projection";
import {
  UIPLACEMENT_VISIBILITIES,
  uIPlacementEntryVariantID,
  uIPlacementID,
  uIPlacementRegionID,
  uIPlacementSlotID,
  uIPlacementVariantID,
  type UIPlacementBucket,
  type UIPlacementEntryChoices,
  type UIPlacementEntryVariantID,
  type UIPlacementID,
  type UIPlacementIndent,
  type UIPlacementIndentAnchor,
  type UIPlacementIndentChoices,
  type UIPlacementRegionID,
  type UIPlacementScope,
  type UIPlacementSlotID,
  type UIPlacementVariantID,
  type UIPlacementVisibility,
} from "../../lib/ui-placements-wire";
import {
  COMPOSER_SAVED_PROMPTS_REGION,
  savedPromptIDFromPlacementID,
} from "../chat/composer-saved-prompt-placements";
import { entryChoicesAt } from "./interface-layout-model";

export const LAYOUT_HISTORY_COOLDOWN_MS = 10 * 60 * 1000;
export const LAYOUT_HISTORY_MAX_ENTRIES = 6;
export const LAYOUT_HISTORY_STORAGE_PREFIX = "uiLayoutHistory.v1:";

export type LayoutSnapshotReason =
  | "pre_edit"
  | "settled"
  | "before_restore"
  | "before_rollback";

export interface LayoutHistoryEntryOverride {
  id: string;
  visibility?: UIPlacementVisibility;
  slot?: string | null;
  entry_variant?: string | null;
}

export interface LayoutHistoryRegionState {
  region_id: string;
  entries?: LayoutHistoryEntryOverride[];
  order?: string[];
  limit?: number;
  variant?: string;
  indent?: UIPlacementIndent;
}

export interface LayoutHistoryPrivateState {
  kind?: "assistant_private";
  managerId: string;
  override: LayoutHistoryRegionState | null;
}

export interface LayoutHistoryPayload {
  publicManagerId?: string | null;
  publicOverrides: LayoutHistoryRegionState[];
  privateSavedPrompts?: LayoutHistoryPrivateState;
  sidebarPrefs?: SidebarPrefs;
  overviewPrefs?: OverviewEntry[];
}

export type LayoutHistoryOwner =
  | { kind: "hub_public"; managerId?: string }
  | { kind: "assistant_private"; managerId: string };

export interface LayoutHistorySummary {
  publicRegions: number;
  publicOverrides: number;
  hasPrivateOverrides: boolean;
  hasSidebarCustom: boolean;
  hasOverviewCustom: boolean;
  regionIds: string[];
}

export interface LayoutHistoryEntry {
  schemaVersion?: 2;
  owner?: LayoutHistoryOwner;
  id: string;
  scope: string;
  createdAt: number;
  reason: LayoutSnapshotReason;
  fingerprint: string;
  payload: LayoutHistoryPayload;
  summary: LayoutHistorySummary;
}

export interface LayoutHistoryStoreOptions {
  managerId?: () => string | null;
  storage?: Storage | null;
  now?: () => number;
  cooldownMs?: number;
  maxEntries?: number;
  /** Sign-in scope partitioner (defaults to `feedCacheScope` in browser mode; returns `null` when signed out). */
  signInScope?: () => string | null;
}

export interface LayoutHistoryStore {
  getEntries(scope: string): readonly LayoutHistoryEntry[];
  subscribe(listener: () => void): () => void;
  hasActiveSession(scope: string): boolean;
  recordEdit(
    scope: string,
    preEditPayload: LayoutHistoryPayload,
    postEditPayload?: LayoutHistoryPayload,
  ): { capturedBaseline: boolean };
  updatePending(scope: string, payload: LayoutHistoryPayload): void;
  sealSession(
    scope: string,
    latestPayload?: LayoutHistoryPayload,
    reason?: LayoutSnapshotReason,
  ): boolean;
  captureBeforeAction(
    scope: string,
    currentPayload: LayoutHistoryPayload,
    reason: "pre_edit" | "before_restore" | "before_rollback",
  ): boolean;
  removeEntry(scope: string, entryId: string): boolean;
  clearScope(scope: string): void;
  dispose(): void;
}

interface ActiveEditSession {
  managerId?: string;
  scope: string;
  startedAt: number;
  lastEditAt: number;
  pendingPayload: LayoutHistoryPayload | null;
  pendingFingerprint: string | null;
  dirty: boolean;
  timer?: ReturnType<typeof setTimeout>;
}

const textEncoder = new TextEncoder();

function compareCodeUnits(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0;
}

function isVisibility(value: unknown): value is UIPlacementVisibility {
  return typeof value === "string" && (UIPLACEMENT_VISIBILITIES as readonly string[]).includes(value);
}

function isIndentAnchor(value: unknown): value is UIPlacementIndentAnchor {
  return value === "disclosure" || value === "dot";
}

function canonicalizeIndent(raw: UIPlacementIndent | undefined): UIPlacementIndent | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const out: UIPlacementIndent = {};
  if (typeof raw.heading_units === "number" && Number.isInteger(raw.heading_units) && raw.heading_units >= 0 && raw.heading_units <= 12) {
    out.heading_units = raw.heading_units;
  }
  if (typeof raw.row_units === "number" && Number.isInteger(raw.row_units) && raw.row_units >= 0 && raw.row_units <= 16) {
    out.row_units = raw.row_units;
  }
  if (isIndentAnchor(raw.anchor)) {
    out.anchor = raw.anchor;
  }
  return out.heading_units !== undefined || out.row_units !== undefined || out.anchor !== undefined ? out : undefined;
}

function sameIndent(a: UIPlacementIndent | null | undefined, b: UIPlacementIndent | null | undefined): boolean {
  return (
    a?.heading_units === b?.heading_units &&
    a?.row_units === b?.row_units &&
    a?.anchor === b?.anchor
  );
}

function indentAllowedByChoices(indent: UIPlacementIndent, choice: UIPlacementIndentChoices): boolean {
  if (
    indent.heading_units !== undefined &&
    (indent.heading_units < choice.min_heading_units || indent.heading_units > choice.max_heading_units)
  ) {
    return false;
  }
  if (
    indent.row_units !== undefined &&
    (indent.row_units < choice.min_row_units || indent.row_units > choice.max_row_units)
  ) {
    return false;
  }
  if (indent.anchor !== undefined && !choice.anchors.includes(indent.anchor)) {
    return false;
  }
  return true;
}

function indentHasRemovedField(cur: UIPlacementIndent | null | undefined, tgt: UIPlacementIndent): boolean {
  if (!cur) return false;
  return (
    (cur.heading_units !== undefined && tgt.heading_units === undefined) ||
    (cur.row_units !== undefined && tgt.row_units === undefined) ||
    (cur.anchor !== undefined && tgt.anchor === undefined)
  );
}
export function fnv1a64Hex(input: string): string {
  let hash = 0xcbf29ce484222325n;
  for (const byte of textEncoder.encode(input)) {
    hash = BigInt.asUintN(64, (hash ^ BigInt(byte)) * 0x100000001b3n);
  }
  return hash.toString(16).padStart(16, "0");
}

function canonicalizeRegionState(raw: LayoutHistoryRegionState | null | undefined): LayoutHistoryRegionState | null {
  if (!raw || typeof raw.region_id !== "string" || !raw.region_id) return null;
  const validId = (id: string) => typeof id === "string" && id &&
    (raw.region_id !== COMPOSER_SAVED_PROMPTS_REGION || savedPromptIDFromPlacementID(id) !== null);
  const entriesMap = new Map<string, LayoutHistoryEntryOverride>();
  for (const entry of raw.entries ?? []) {
    if (!entry || !validId(entry.id)) continue;
    const clean = entriesMap.get(entry.id) ?? { id: entry.id };
    if (isVisibility(entry.visibility)) clean.visibility = entry.visibility;
    for (const leaf of ["slot", "entry_variant"] as const) {
      const value = entry[leaf];
      if (value === null || (typeof value === "string" && value)) clean[leaf] = value;
    }
    entriesMap.set(entry.id, clean);
  }
  const entries = [...entriesMap.values()]
    .filter((entry) => entry.visibility !== undefined || entry.slot !== undefined || entry.entry_variant !== undefined)
    .sort((left, right) => compareCodeUnits(left.id, right.id))
    .map(({ id, visibility, slot, entry_variant }) => ({
      id,
      ...(visibility && { visibility }),
      ...(slot !== undefined && { slot }),
      ...(entry_variant !== undefined && { entry_variant }),
    }));

  const orderSeen = new Set<string>();
  const order: string[] = [];
  for (const id of raw.order ?? []) {
    if (validId(id) && !orderSeen.has(id)) {
      orderSeen.add(id);
      order.push(id);
    }
  }

  const limit = typeof raw.limit === "number" && Number.isFinite(raw.limit) ? raw.limit : undefined;
  const variant = typeof raw.variant === "string" && raw.variant.length > 0 ? raw.variant : undefined;
  const indent = canonicalizeIndent(raw.indent);

  if (!entries.length && !order.length && limit === undefined && variant === undefined && !indent) {
    return null;
  }

  const out: LayoutHistoryRegionState = { region_id: raw.region_id };
  if (entries.length) out.entries = entries;
  if (order.length) out.order = order;
  if (limit !== undefined) out.limit = limit;
  if (variant !== undefined) out.variant = variant;
  if (indent) out.indent = indent;
  return out;
}

export function canonicalizeSidebarPrefs(prefs: SidebarPrefs | undefined): SidebarPrefs | undefined {
  if (!prefs) return undefined;
  const normalized = readPrefs(prefs);
  if (!chosen(normalized)) return undefined;

  const { order, shown, hidden, more, groups, assign, removed, ...other } = normalized;
  const out: SidebarPrefs = {
    order: [...order],
    shown: [...shown].sort(compareCodeUnits),
    hidden: [...hidden].sort(compareCodeUnits),
  };
  if (typeof more === "boolean") out.more = more;
  if (groups?.length) {
    out.groups = groups.map((g) => (g.title ? { id: g.id, title: g.title } : { id: g.id }));
  }
  if (assign && Object.keys(assign).length) {
    out.assign = Object.fromEntries(
      Object.entries(assign).sort(([a], [b]) => compareCodeUnits(a, b)),
    );
  }
  if (removed?.length) {
    out.removed = [...removed].sort(compareCodeUnits);
  }
  for (const key of Object.keys(other).sort(compareCodeUnits)) {
    (out as Record<string, unknown>)[key] = (other as Record<string, unknown>)[key];
  }
  return out;
}

export function canonicalizeOverviewPrefs(prefs: readonly OverviewEntry[] | undefined): OverviewEntry[] | undefined {
  if (!prefs?.length) return undefined;
  const out: OverviewEntry[] = [];
  for (const item of prefs) {
    if (!item || typeof item !== "object") continue;
    if ("section" in item && typeof item.section === "string" && item.section) {
      out.push(item.hidden ? { section: item.section, hidden: true } : { section: item.section });
    } else if (
      "extension" in item &&
      typeof item.extension === "string" &&
      item.extension &&
      typeof item.id === "string" &&
      item.id
    ) {
      out.push({
        extension: item.extension,
        id: item.id,
        ...(item.hidden ? { hidden: true } : {}),
        ...(item.span === "full" || item.span === "half" ? { span: item.span } : {}),
      });
    }
  }
  return out.length ? out : undefined;
}

export function canonicalizeLayoutPayload(payload: LayoutHistoryPayload): LayoutHistoryPayload {
  const byRegion = new Map<string, LayoutHistoryRegionState>();
  for (const region of payload.publicOverrides ?? []) {
    const clean = canonicalizeRegionState(region);
    if (clean && clean.region_id !== COMPOSER_SAVED_PROMPTS_REGION) byRegion.set(clean.region_id, clean);
  }
  const publicOverrides = [...byRegion.values()].sort((a, b) => compareCodeUnits(a.region_id, b.region_id));

  const out: LayoutHistoryPayload = { publicOverrides };
  if (typeof payload.publicManagerId === "string" || payload.publicManagerId === null) {
    out.publicManagerId = payload.publicManagerId;
  }

  const saved = payload.privateSavedPrompts;
  if (typeof saved?.managerId === "string" && saved.managerId.trim() &&
    (saved.kind === undefined || saved.kind === "assistant_private") &&
    (saved.override === null || saved.override?.region_id === COMPOSER_SAVED_PROMPTS_REGION)) {
    out.privateSavedPrompts = {
      kind: "assistant_private",
      managerId: saved.managerId,
      override: canonicalizeRegionState(saved.override),
    };
  }

  const sidebarPrefs = canonicalizeSidebarPrefs(payload.sidebarPrefs);
  if (sidebarPrefs) out.sidebarPrefs = sidebarPrefs;

  const overviewPrefs = canonicalizeOverviewPrefs(payload.overviewPrefs);
  if (overviewPrefs) out.overviewPrefs = overviewPrefs;

  return out;
}

/** Deterministic content hash ignoring volatile revisions, timestamps, and object key order. */
export function fingerprintLayoutPayload(payload: LayoutHistoryPayload): string {
  return fnv1a64Hex(JSON.stringify(canonicalizeLayoutPayload(payload)));
}

function countRegionLeaves(region: LayoutHistoryRegionState): number {
  let count = 0;
  for (const entry of region.entries ?? []) {
    if (entry.visibility) count++;
    if (entry.slot) count++;
    if (entry.entry_variant) count++;
  }
  if (region.order?.length) count += 1;
  if (region.limit !== undefined) count += 1;
  if (region.variant !== undefined) count += 1;
  if (region.indent) count += 1;
  return count;
}

export function summarizeLayoutPayload(payload: LayoutHistoryPayload): LayoutHistorySummary {
  const canonical = canonicalizeLayoutPayload(payload);
  let publicOverrides = 0;
  let publicRegions = 0;
  const regionIds: string[] = [];
  for (const region of canonical.publicOverrides) {
    const leaves = countRegionLeaves(region);
    if (!leaves) continue;
    publicRegions++;
    publicOverrides += leaves;
    if (regionIds.length < 3) regionIds.push(region.region_id);
  }
  return {
    publicRegions,
    publicOverrides,
    hasPrivateOverrides: Boolean(canonical.privateSavedPrompts?.override && countRegionLeaves(canonical.privateSavedPrompts.override)),
    hasSidebarCustom: Boolean(canonical.sidebarPrefs),
    hasOverviewCustom: Boolean(canonical.overviewPrefs?.length),
    regionIds,
  };
}

/** Extract all explicit override buckets strictly at `scope` from a layout's overrides sheet. */
export function extractScopeOverrides(
  overrides: readonly UIPlacementBucket[] | undefined,
  scope: UIPlacementScope,
): LayoutHistoryRegionState[] {
  if (!overrides?.length) return [];
  const merged = new Map<string, LayoutHistoryRegionState>();
  for (const bucket of overrides) {
    if (bucket.scope !== scope) continue;
    const prev = merged.get(bucket.region_id);
    const next: LayoutHistoryRegionState = {
      region_id: bucket.region_id,
      entries: [...(prev?.entries ?? []), ...(bucket.entries ?? []).map(({ id, visibility, slot, variant }) =>
        ({ id, visibility, slot, entry_variant: variant }))],
      ...(bucket.order?.length ? { order: [...bucket.order] } : prev?.order ? { order: prev.order } : {}),
      ...(bucket.limit !== undefined ? { limit: bucket.limit } : prev?.limit !== undefined ? { limit: prev.limit } : {}),
      ...(bucket.variant !== undefined ? { variant: bucket.variant } : prev?.variant !== undefined ? { variant: prev.variant } : {}),
      ...(bucket.indent ? { indent: { ...prev?.indent, ...bucket.indent } } : prev?.indent ? { indent: prev.indent } : {}),
    };
    const clean = canonicalizeRegionState(next);
    if (clean) merged.set(clean.region_id, clean);
  }
  return [...merged.values()].sort((a, b) => compareCodeUnits(a.region_id, b.region_id));
}

export function extractRegionOverride(
  overrides: readonly UIPlacementBucket[] | undefined,
  regionId: UIPlacementRegionID,
  scope: UIPlacementScope,
): LayoutHistoryRegionState | null {
  return extractScopeOverrides(overrides, scope).find((r) => r.region_id === regionId) ?? null;
}

function captureOverrides(snapshot: PublicPlacements, scope: UIPlacementScope): LayoutHistoryRegionState[] {
  const overrides = extractScopeOverrides(snapshot.layout.overrides, scope);
  if (!snapshot.effective) return overrides;
  const byRegion = new Map(overrides.map((region) => [region.region_id, region]));
  const regions = new Set(snapshot.recommendation.entry_choices?.map((choice) => choice.region_id));
  for (const region_id of regions) {
    const inherited: LayoutHistoryEntryOverride[] = [];
    for (const { id, slots, variants } of entryChoicesAt(snapshot, region_id, scope).values()) {
      if (!slots?.length && !variants?.length) continue;
      inherited.push({ id, ...(slots?.length && { slot: null }), ...(variants?.length && { entry_variant: null }) });
    }
    if (!inherited.length) continue;
    const region = byRegion.get(region_id);
    byRegion.set(region_id, { ...region, region_id, entries: [...inherited, ...(region?.entries ?? [])] });
  }
  return [...byRegion.values()];
}

interface LayoutCapture {
  publicSnapshot: PublicPlacements | undefined;
  privateSnapshot: PrivatePlacements | undefined;
  scope: UIPlacementScope;
  managerId: string;
  sidebarPrefs: SidebarPrefs;
  overviewPrefs: readonly OverviewEntry[];
}

export function captureLayoutHistoryPayload(opts: LayoutCapture): LayoutHistoryPayload {
  const publicSnapshot = opts.publicSnapshot?.layout.owner.kind === "hub_public" ? opts.publicSnapshot : undefined;
  const privateSnapshot = opts.privateSnapshot;
  const privateMatches = opts.managerId && privateSnapshot?.layout.owner.kind === "assistant_private" &&
    privateSnapshot.layout.owner.manager_id === opts.managerId;

  return canonicalizeLayoutPayload({
    publicManagerId: publicSnapshot?.layout.owner.manager_id ?? null,
    publicOverrides: publicSnapshot ? captureOverrides(publicSnapshot, opts.scope) : [],
    ...(privateMatches
      ? {
          privateSavedPrompts: {
            managerId: opts.managerId,
            override: captureOverrides(privateSnapshot, opts.scope)
              .find((region) => region.region_id === COMPOSER_SAVED_PROMPTS_REGION) ?? null,
          },
        }
      : {}),
    sidebarPrefs: opts.sidebarPrefs,
    overviewPrefs: [...opts.overviewPrefs],
  });
}

export function captureTargetBeforeCopy({ targetScope, ...state }: Omit<LayoutCapture, "scope"> & {
  targetScope: UIPlacementScope;
}) {
  return { scope: targetScope, payload: captureLayoutHistoryPayload({ ...state, scope: targetScope }) };
}

// ── Atomic Rollback Operation Builders (single-writer compatible) ──

function activeEntriesAndVariantsAt(
  snapshot: PublicPlacements,
  regionId: UIPlacementRegionID,
  scope: UIPlacementScope,
): {
  activeEntries: Map<string, string[]>;
  allowedVariants: Set<string>;
} {
  const layers = scopeLayers(scope);
  const activeEntries = new Map<string, string[]>();
  const allowedVariants = new Set<string>();
  for (const layer of layers) {
    for (const bucket of snapshot.recommendation.baseline) {
      if (bucket.region_id !== regionId || bucket.scope !== layer) continue;
      if (bucket.variant) allowedVariants.add(bucket.variant);
      for (const entry of bucket.entries ?? []) {
        if (entry.binding !== undefined) activeEntries.set(entry.id, entry.binding.hosts);
      }
    }
  }
  for (const choice of snapshot.recommendation.variant_choices ?? []) {
    if (choice.region_id === regionId && layers.includes(choice.scope)) {
      for (const variant of choice.variants) allowedVariants.add(variant);
    }
  }
  return { activeEntries, allowedVariants };
}

function matchesHost(scope: UIPlacementScope, hosts: readonly string[]): boolean {
  const separator = scope.indexOf(":");
  return separator < 0 ? hosts.length > 0 : hosts.includes(scope.slice(0, separator));
}

function entryRollbackEdits(
  target: EntryTarget,
  before: LayoutHistoryEntryOverride | undefined,
  after: LayoutHistoryEntryOverride | undefined,
  choices: UIPlacementEntryChoices | undefined,
  live: boolean,
): UIPlacementEdit[] {
  const edits: UIPlacementEdit[] = [];
  if (after?.visibility && (!live || before?.visibility !== after.visibility)) {
    if (!choices?.visibilities || choices.visibilities.includes(after.visibility)) {
      edits.push({ op: "set_visibility", target, visibility: after.visibility });
    }
  } else if (!after?.visibility && before?.visibility) {
    edits.push({ op: "clear_override", target, leaf: "visibility" });
  }
  for (const leaf of ["slot", "entry_variant"] as const) {
    const value = after?.[leaf];
    if (value === undefined || value === before?.[leaf]) continue;
    const offered: readonly string[] | undefined = leaf === "slot" ? choices?.slots : choices?.variants;
    const choice = value ?? before?.[leaf];
    if (!choice || !offered?.includes(choice)) continue;
    if (value === null) edits.push({ op: "clear_override", target, leaf });
    else if (leaf === "slot") edits.push({ op: "set_slot", target, slot: uIPlacementSlotID(value) });
    else edits.push({ op: "set_entry_variant", target, variant: uIPlacementEntryVariantID(value) });
  }
  return edits;
}

/**
 * Compute an atomic single-writer PATCH batch transitioning `current`'s overrides at `scope`
 * to match `targetOverrides` (only touching active entries/variants recognized by the server).
 */
export function buildRollbackOps(
  current: PublicPlacements,
  scope: UIPlacementScope,
  targetOverrides: readonly LayoutHistoryRegionState[],
  allowedRegionIds?: ReadonlySet<string>,
): UIPlacementEdit[] {
  const currentList = extractScopeOverrides(current.layout.overrides, scope);
  const currentByRegion = new Map(currentList.map((r) => [r.region_id, r]));
  const targetByRegion = new Map(
    targetOverrides
      .map((r) => canonicalizeRegionState(r))
      .filter((r): r is LayoutHistoryRegionState => r !== null)
      .map((r) => [r.region_id, r]),
  );

  const projectedByRegion = new Map(
    effectiveUIPlacements(current, scope).map((b) => [b.region_id as string, b]),
  );

  const allRegions = [...new Set([...currentByRegion.keys(), ...targetByRegion.keys()])].sort(compareCodeUnits);
  const adoptConfirmations: { target: { region_id: UIPlacementRegionID; id: UIPlacementID }; leaf: "binding" }[] = [];
  const ops: UIPlacementEdit[] = [];

  for (const rawRegionId of allRegions) {
    if (allowedRegionIds && !allowedRegionIds.has(rawRegionId)) continue;
    const regionId = uIPlacementRegionID(rawRegionId);
    const cur = currentByRegion.get(rawRegionId);
    const tgt = targetByRegion.get(rawRegionId);
    const { activeEntries, allowedVariants } = activeEntriesAndVariantsAt(current, regionId, scope);
    const indentChoice = current.recommendation.indent_choices?.find(
      (choice) => choice.scope === scope && choice.region_id === regionId,
    );
    if (activeEntries.size === 0 && allowedVariants.size === 0 && !indentChoice) continue;

    const projected = projectedByRegion.get(rawRegionId);
    const liveIds = new Set<string>(
      (projected?.entries ?? []).filter((entry) => entry.binding && matchesHost(scope, entry.binding.hosts)).map((entry) => entry.id),
    );
    const adoptedInBatch = new Set<string>();

    const choices = entryChoicesAt(current, regionId, scope);
    const previous = new Map(cur?.entries?.map((entry) => [entry.id, entry]));
    const desired = new Map(tgt?.entries?.map((entry) => [entry.id, entry]));
    for (const entryId of new Set([...desired.keys(), ...previous.keys()])) {
      const hosts = activeEntries.get(entryId);
      if (!hosts || !matchesHost(scope, hosts)) continue;
      const target = { region_id: regionId, id: uIPlacementID(entryId) };
      const live = liveIds.has(entryId);
      const edits = entryRollbackEdits(target, previous.get(entryId), desired.get(entryId), choices.get(entryId), live);
      if (!live) {
        if (!edits.some((edit) => edit.op !== "clear_override")) continue;
        adoptConfirmations.push({ target, leaf: "binding" });
        adoptedInBatch.add(entryId);
      }
      ops.push(...edits);
    }

    // 2. Order overrides
    const currentLiveOrder = [...liveIds, ...adoptedInBatch].map(uIPlacementID);
    const liveOrderSet = new Set<string>(currentLiveOrder);

    if (tgt?.order?.length) {
      const targetOrderLive = tgt.order.filter((id) => liveOrderSet.has(id)).map((id) => uIPlacementID(id));
      if (targetOrderLive.length >= 2) {
        const targetSet = new Set<string>(targetOrderLive);
        const currentOrderForTarget = currentLiveOrder.filter((id) => targetSet.has(id));
        ops.push(...placementOrderEdits(regionId, currentOrderForTarget, targetOrderLive));
      }
    } else if (cur?.order?.length) {
      for (const entryId of cur.order) {
        if (!matchesHost(scope, activeEntries.get(entryId) ?? [])) continue;
        ops.push({
          op: "clear_override",
          target: { region_id: regionId, id: uIPlacementID(entryId) },
          leaf: "order",
        });
      }
    }

    // 3. Limit overrides
    if (tgt?.limit !== undefined) {
      if (cur?.limit !== tgt.limit) {
        ops.push({ op: "set_limit", target: { region_id: regionId }, limit: tgt.limit });
      }
    } else if (cur?.limit !== undefined) {
      ops.push({ op: "clear_override", target: { region_id: regionId }, leaf: "limit" });
    }

    // 4. Variant overrides
    if (tgt?.variant !== undefined) {
      if (allowedVariants.has(tgt.variant) && cur?.variant !== tgt.variant) {
        ops.push({
          op: "set_variant",
          target: { region_id: regionId },
          variant: uIPlacementVariantID(tgt.variant),
        });
      }
    } else if (cur?.variant !== undefined && allowedVariants.has(cur.variant)) {
      ops.push({ op: "clear_override", target: { region_id: regionId }, leaf: "variant" });
    }

    // 5. Indentation overrides
    if (indentChoice) {
      if (tgt?.indent) {
        if (indentAllowedByChoices(tgt.indent, indentChoice) && !sameIndent(cur?.indent, tgt.indent)) {
          if (indentHasRemovedField(cur?.indent, tgt.indent)) {
            ops.push({ op: "clear_override", target: { region_id: regionId }, leaf: "indent" });
          }
          ops.push({ op: "set_indent", target: { region_id: regionId }, indent: { ...tgt.indent } });
        }
      } else if (cur?.indent) {
        ops.push({ op: "clear_override", target: { region_id: regionId }, leaf: "indent" });
      }
    }
  }

  if (adoptConfirmations.length > 0) {
    const adoptOp: UIPlacementEdit = {
      op: "adopt_recommendation",
      revision: current.layout.revision,
      recommendation_digest: current.recommendation.digest,
      confirmed: adoptConfirmations,
    };
    return [adoptOp, ...ops];
  }

  return ops;
}

/** Build atomic rollback operations strictly for the active assistant's private saved prompts region. */
export function buildPrivateRollbackOps(
  current: PrivatePlacements,
  scope: UIPlacementScope,
  targetOverride: LayoutHistoryRegionState | null,
): UIPlacementEdit[] {
  if (current.layout.owner.kind !== "assistant_private") return [];
  if (targetOverride && targetOverride.region_id !== COMPOSER_SAVED_PROMPTS_REGION) return [];
  const sanitizedTarget = canonicalizeRegionState(targetOverride);
  return buildRollbackOps(
    current,
    scope,
    sanitizedTarget ? [sanitizedTarget] : [],
    new Set([COMPOSER_SAVED_PROMPTS_REGION as string]),
  );
}

type PreferenceEdit<Value> = { op: "reset" } | { op: "restore"; value: Value };
export type LayoutRollbackSource = "public" | "private" | "sidebar" | "overview";

export interface LayoutRollbackPlan {
  scope: UIPlacementScope;
  managerId: string;
  public: UIPlacementEdit[];
  private: UIPlacementEdit[];
  sidebar: PreferenceEdit<SidebarPrefs>[];
  overview: PreferenceEdit<OverviewEntry[]>[];
}

function preferenceEdits<Value>(current: Value | undefined, target: Value | undefined): PreferenceEdit<Value>[] {
  if (JSON.stringify(current) === JSON.stringify(target)) return [];
  return target === undefined ? [{ op: "reset" }] : [{ op: "restore", value: target }];
}

export function buildLayoutRollbackPlan(
  entry: Pick<LayoutHistoryEntry, "scope" | "payload" | "owner">,
  current: LayoutCapture & { sources?: readonly LayoutRollbackSource[]; allowedRegionIds?: ReadonlySet<string> },
): LayoutRollbackPlan {
  const { scope, managerId, publicSnapshot, privateSnapshot, sources = ["public", "private"] } = current;
  const plan: LayoutRollbackPlan = { scope, managerId, public: [], private: [], sidebar: [], overview: [] };
  if (entry.scope !== scope) return plan;
  const target = canonicalizeLayoutPayload(entry.payload);
  const owner = snapshotOwner(target);
  if (entry.owner && (entry.owner.kind !== owner.kind || entry.owner.managerId !== owner.managerId)) return plan;
  const saved = target.privateSavedPrompts;
  if (sources.includes("public") && publicSnapshot?.layout.owner.kind === "hub_public" &&
    (target.publicManagerId === undefined || target.publicManagerId === publicSnapshot.layout.owner.manager_id)) {
    plan.public = buildRollbackOps(publicSnapshot, scope, target.publicOverrides, current.allowedRegionIds);
  }
  if (sources.includes("private") && saved && saved.managerId === managerId &&
    privateSnapshot?.layout.owner.manager_id === managerId) {
    plan.private = buildPrivateRollbackOps(privateSnapshot, scope, saved.override);
  }
  if (sources.includes("sidebar")) {
    plan.sidebar = preferenceEdits(canonicalizeSidebarPrefs(current.sidebarPrefs), target.sidebarPrefs);
  }
  if (sources.includes("overview")) {
    plan.overview = preferenceEdits(canonicalizeOverviewPrefs(current.overviewPrefs), target.overviewPrefs);
  }
  return plan;
}

export function retryFailedLayoutSources(
  plan: LayoutRollbackPlan,
  outcomes: Partial<Record<LayoutRollbackSource, "succeeded" | "failed" | "conflict">>,
): LayoutRollbackPlan {
  return {
    scope: plan.scope,
    managerId: plan.managerId,
    public: outcomes.public === "failed" ? plan.public : [],
    private: outcomes.private === "failed" ? plan.private : [],
    sidebar: outcomes.sidebar === "failed" ? plan.sidebar : [],
    overview: outcomes.overview === "failed" ? plan.overview : [],
  };
}

type RegionTarget = { region_id: UIPlacementRegionID };
type EntryTarget = RegionTarget & { id: UIPlacementID };
type LeafChange<Leaf, Value, Target = EntryTarget> = {
  target: Target;
  leaf: Leaf;
  before: Value | null;
  after: Value | null;
};

export type LayoutLeafChange =
  | LeafChange<"visibility", UIPlacementVisibility>
  | LeafChange<"slot", UIPlacementSlotID>
  | LeafChange<"entry_variant", UIPlacementEntryVariantID>
  | LeafChange<"limit", number, RegionTarget>
  | LeafChange<"variant", UIPlacementVariantID, RegionTarget>
  | LeafChange<"indent", UIPlacementIndent, RegionTarget>
  | LeafChange<"order", readonly UIPlacementID[], RegionTarget>;

export function buildSingleEditUndo(scope: UIPlacementScope, owner: LayoutHistoryOwner, changes: readonly LayoutLeafChange[]) {
  const operations: UIPlacementEdit[] = [];
  for (const change of changes) {
    const { leaf, before, after, target } = change;
    if (leaf === "indent") {
      if (sameIndent(before, after)) continue;
      if (before === null) {
        operations.push({ op: "clear_override", target, leaf });
      } else {
        if (indentHasRemovedField(after, before)) {
          operations.push({ op: "clear_override", target, leaf });
        }
        operations.push({ op: "set_indent", target, indent: { ...before } });
      }
      continue;
    }
    if (before === after) continue;
    if (leaf === "order") {
      if (before) operations.push(...placementOrderEdits(target.region_id, after ?? [], before));
      for (const id of after ?? []) {
        if (!before?.includes(id)) operations.push({ op: "clear_override", target: { ...target, id }, leaf });
      }
    } else if (before === null) {
      operations.push({ op: "clear_override", target, leaf });
    } else {
      switch (leaf) {
        case "visibility": operations.push({ op: "set_visibility", target, visibility: before }); break;
        case "slot": operations.push({ op: "set_slot", target, slot: before }); break;
        case "entry_variant": operations.push({ op: "set_entry_variant", target, variant: before }); break;
        case "limit": operations.push({ op: "set_limit", target, limit: before }); break;
        case "variant": operations.push({ op: "set_variant", target, variant: before }); break;
      }
    }
  }
  return { scope, owner, operations };
}

// ── Per-Scope localStorage Store with 10-Minute Anti-Churn Coalescing ──

const VALID_REASONS = new Set<LayoutSnapshotReason>([
  "pre_edit",
  "settled",
  "before_restore",
  "before_rollback",
]);

function snapshotOwner(payload: LayoutHistoryPayload): LayoutHistoryOwner {
  if (payload.publicManagerId === null && payload.privateSavedPrompts) {
    return { kind: "assistant_private", managerId: payload.privateSavedPrompts.managerId };
  }
  return { kind: "hub_public", managerId: payload.publicManagerId ?? undefined };
}

function snapshot(id: string, scope: string, createdAt: number, reason: LayoutSnapshotReason, payload: LayoutHistoryPayload) {
  return {
    id, scope, createdAt, reason, payload,
    schemaVersion: 2 as const,
    owner: snapshotOwner(payload),
    fingerprint: fnv1a64Hex(JSON.stringify(payload)),
    summary: summarizeLayoutPayload(payload),
  };
}

function parseStoredEntries(raw: string | null, scope: string): LayoutHistoryEntry[] {
  if (!raw) return [];
  try {
    const parsed = JSON.parse(raw) as unknown;
    const list = Array.isArray(parsed)
      ? parsed
      : parsed && typeof parsed === "object" && Array.isArray((parsed as { entries?: unknown }).entries)
        ? (parsed as { entries: unknown[] }).entries
        : [];
    const out: LayoutHistoryEntry[] = [];
    for (const item of list) {
      if (!item || typeof item !== "object") continue;
      const obj = item as Record<string, unknown>;
      if (obj.scope !== undefined && obj.scope !== scope) continue;
      if (obj.schemaVersion !== undefined && obj.schemaVersion !== 1 && obj.schemaVersion !== 2) continue;
      if (typeof obj.id !== "string" || !obj.id) continue;
      if (typeof obj.createdAt !== "number" || !Number.isFinite(obj.createdAt)) continue;
      if (!VALID_REASONS.has(obj.reason as LayoutSnapshotReason)) continue;
      if (!obj.payload || typeof obj.payload !== "object") continue;
      try {
        const payload = canonicalizeLayoutPayload(obj.payload as LayoutHistoryPayload);
        const entry = snapshot(obj.id, scope, obj.createdAt, obj.reason as LayoutSnapshotReason, payload);
        if (obj.schemaVersion === 2) {
          const owner = obj.owner as LayoutHistoryOwner | undefined;
          if (owner?.kind !== entry.owner.kind || owner.managerId !== entry.owner.managerId) continue;
        }
        out.push(entry);
      } catch {
        continue;
      }
    }
    return out;
  } catch {
    return [];
  }
}

function defaultStorage(): Storage | null {
  try {
    return typeof window !== "undefined" ? window.localStorage : null;
  } catch {
    return null;
  }
}

const EMPTY_ENTRIES: readonly LayoutHistoryEntry[] = [];

export function createLayoutHistoryStore(options?: LayoutHistoryStoreOptions): LayoutHistoryStore {
  const browserDefault = options?.storage === undefined && options?.signInScope === undefined;
  const getStorage = () => (options?.storage !== undefined ? options.storage : defaultStorage());
  const now = options?.now ?? (() => Date.now());
  const cooldownMs = options?.cooldownMs ?? LAYOUT_HISTORY_COOLDOWN_MS;
  const maxEntries = Math.max(1, options?.maxEntries ?? LAYOUT_HISTORY_MAX_ENTRIES);
  const currentManager = options?.managerId ?? (browserDefault ? shownManager : () => null);
  const authScoped = browserDefault || options?.signInScope !== undefined;
  const readAuthScope = (): string | null => {
    if (options?.signInScope) return options.signInScope();
    if (browserDefault) return feedCacheScope();
    return "__isolated__";
  };

  const listeners = new Set<() => void>();
  const cache = new Map<string, { key: string | null; raw: string | null; entries: readonly LayoutHistoryEntry[] }>();
  const volatile = new Map<string, readonly LayoutHistoryEntry[]>();
  const views = new WeakMap<readonly LayoutHistoryEntry[], { manager: string | null; entries: readonly LayoutHistoryEntry[] }>();
  const sessions = new Map<string, ActiveEditSession>();
  let activeAuthScope = readAuthScope();
  let seq = 0;

  const notify = () => {
    listeners.forEach((l) => l());
  };

  function cancelAllSessions() {
    for (const session of sessions.values()) {
      if (session.timer !== undefined) clearTimeout(session.timer);
    }
    sessions.clear();
  }

  function syncAuthScope(): string | null {
    const currentAuth = readAuthScope();
    if (currentAuth !== activeAuthScope) {
      activeAuthScope = currentAuth;
      cancelAllSessions();
      volatile.clear();
      cache.clear();
    }
    return currentAuth;
  }

  function storageKey(scope: string, authScope: string | null): string | null {
    const name = `${LAYOUT_HISTORY_STORAGE_PREFIX}${scope}`;
    if (!authScoped) return name;
    if (!authScope) return null;
    if (browserDefault) return scopedKey(authScope, name);
    return `${authScope}:${name}`;
  }

  function loadScope(scope: string): readonly LayoutHistoryEntry[] {
    const authScope = syncAuthScope();
    if (authScoped && !authScope) return EMPTY_ENTRIES;
    const volatileEntries = volatile.get(scope);
    if (volatileEntries) return volatileEntries;
    const storage = getStorage();
    const key = storageKey(scope, authScope);
    if (!key) return EMPTY_ENTRIES;
    let raw: string | null = null;
    if (storage) {
      try {
        raw = storage.getItem(key);
      } catch {
        raw = null;
      }
    }
    const existing = cache.get(scope);
    if (existing && existing.key === key && existing.raw === raw) return existing.entries;
    const entries = parseStoredEntries(raw, scope);
    cache.set(scope, { key, raw, entries });
    return entries;
  }

  function visible(entry: LayoutHistoryEntry, manager: string | null): boolean {
    const saved = entry.payload.privateSavedPrompts;
    return !saved || saved.managerId === manager;
  }

  function getEntries(scope: string): readonly LayoutHistoryEntry[] {
    const all = loadScope(scope);
    const manager = currentManager();
    const view = views.get(all);
    if (view?.manager === manager) return view.entries;
    const entries = all.filter((entry) => visible(entry, manager)).slice(0, maxEntries);
    views.set(all, { manager, entries });
    return entries;
  }

  function persistScope(scope: string, next: readonly LayoutHistoryEntry[], trim?: (entry: LayoutHistoryEntry) => boolean) {
    const authScope = syncAuthScope();
    if (authScoped && !authScope) return;
    const key = storageKey(scope, authScope);
    if (!key) return;
    const storage = getStorage();
    if (!storage) {
      volatile.set(scope, next);
      cache.delete(scope);
      notify();
      return;
    }
    let entries = next;
    for (;;) {
      const raw = entries.length ? JSON.stringify({ version: 2, entries }) : null;
      try {
        if (raw === null) storage.removeItem(key);
        else storage.setItem(key, raw);
        volatile.delete(scope);
        cache.set(scope, { key, raw, entries });
        break;
      } catch {
        const oldest = trim ? entries.findLastIndex(trim) : -1;
        if (oldest <= 0) {
          volatile.set(scope, next);
          cache.delete(scope);
          break;
        }
        entries = entries.filter((_, index) => index !== oldest);
      }
    }
    notify();
  }

  function commitSnapshot(
    scope: string,
    payload: LayoutHistoryPayload,
    reason: LayoutSnapshotReason,
    timestamp: number,
  ): boolean {
    const authScope = syncAuthScope();
    if (authScoped && !authScope) return false;
    const canonical = canonicalizeLayoutPayload(payload);
    const current = loadScope(scope);
    const manager = canonical.privateSavedPrompts?.managerId;
    const sameOwner = (entry: LayoutHistoryEntry) => entry.payload.privateSavedPrompts?.managerId === manager;
    seq += 1;
    const entry = snapshot(`lh-${timestamp.toString(36)}-${seq.toString(36)}`, scope, timestamp, reason, canonical);
    if (current.find(sameOwner)?.fingerprint === entry.fingerprint) return false;
    let retained = 0;
    const older = current.filter((item) => !sameOwner(item) || ++retained < maxEntries);
    persistScope(scope, [entry, ...older], sameOwner);
    return true;
  }

  function cancelSession(scope: string): ActiveEditSession | undefined {
    const session = sessions.get(scope);
    if (!session) return undefined;
    if (session.timer !== undefined) clearTimeout(session.timer);
    sessions.delete(scope);
    return session;
  }

  function scheduleCooldown(scope: string) {
    const session = sessions.get(scope);
    if (!session) return;
    if (session.timer !== undefined) clearTimeout(session.timer);
    session.timer = setTimeout(() => {
      syncAuthScope();
      const active = sessions.get(scope);
      if (!active || active !== session) return;
      const elapsed = now() - active.lastEditAt;
      if (elapsed >= cooldownMs) {
        sealSession(scope, undefined, "settled");
      } else {
        scheduleCooldown(scope);
      }
    }, cooldownMs);
  }

  function sealSession(
    scope: string,
    latestPayload?: LayoutHistoryPayload,
    reason: LayoutSnapshotReason = "settled",
  ): boolean {
    const authScope = syncAuthScope();
    if (authScoped && !authScope) return false;
    const session = cancelSession(scope);
    if (!session?.dirty) return false;
    const target = latestPayload && latestPayload.privateSavedPrompts?.managerId === session.managerId
      ? latestPayload : session.pendingPayload;
    if (!target) return false;
    return commitSnapshot(scope, target, reason, now());
  }

  function recordEdit(
    scope: string,
    preEditPayload: LayoutHistoryPayload,
    postEditPayload?: LayoutHistoryPayload,
  ): { capturedBaseline: boolean } {
    const authScope = syncAuthScope();
    if (authScoped && !authScope) return { capturedBaseline: false };
    const t = now();
    let session = sessions.get(scope);
    const managerId = preEditPayload.privateSavedPrompts?.managerId;
    if (managerId && managerId !== currentManager()) return { capturedBaseline: false };

    // If an existing session has already cooled down (>= cooldownMs since last edit), seal it first.
    if (session && session.dirty && (session.managerId !== managerId || t - session.lastEditAt >= cooldownMs)) {
      const expired = cancelSession(scope)!;
      if (expired.pendingPayload) {
        commitSnapshot(scope, expired.pendingPayload, "settled", expired.lastEditAt);
      }
      session = undefined;
    }

    const postCanonical = postEditPayload && postEditPayload.privateSavedPrompts?.managerId === managerId
      ? canonicalizeLayoutPayload(postEditPayload) : null;
    const postFp = postCanonical ? fingerprintLayoutPayload(postCanonical) : null;

    if (!session) {
      const capturedBaseline = commitSnapshot(scope, preEditPayload, "pre_edit", t);
      const created: ActiveEditSession = {
        managerId,
        scope,
        startedAt: t,
        lastEditAt: t,
        pendingPayload: postCanonical,
        pendingFingerprint: postFp,
        dirty: true,
      };
      sessions.set(scope, created);
      scheduleCooldown(scope);
      return { capturedBaseline };
    }

    session.lastEditAt = t;
    session.dirty = true;
    if (postCanonical && postFp) {
      session.pendingPayload = postCanonical;
      session.pendingFingerprint = postFp;
    }
    scheduleCooldown(scope);
    return { capturedBaseline: false };
  }

  function updatePending(scope: string, payload: LayoutHistoryPayload) {
    const authScope = syncAuthScope();
    if (authScoped && !authScope) return;
    const session = sessions.get(scope);
    if (!session?.dirty || session.managerId !== payload.privateSavedPrompts?.managerId) return;
    const canonical = canonicalizeLayoutPayload(payload);
    const fp = fingerprintLayoutPayload(canonical);
    if (session.pendingFingerprint === fp) return;
    session.pendingPayload = canonical;
    session.pendingFingerprint = fp;
  }

  function captureBeforeAction(
    scope: string,
    currentPayload: LayoutHistoryPayload,
    reason: "pre_edit" | "before_restore" | "before_rollback",
  ): boolean {
    const authScope = syncAuthScope();
    if (authScoped && !authScope) return false;
    if (currentPayload.privateSavedPrompts && currentPayload.privateSavedPrompts.managerId !== currentManager()) return false;
    if (sessions.get(scope)?.managerId !== currentPayload.privateSavedPrompts?.managerId) sealSession(scope);
    else cancelSession(scope);
    return commitSnapshot(scope, currentPayload, reason, now());
  }

  function removeEntry(scope: string, entryId: string): boolean {
    const authScope = syncAuthScope();
    if (authScoped && !authScope) return false;
    const current = loadScope(scope);
    const next = current.filter((entry) => entry.id !== entryId || !visible(entry, currentManager()));
    if (next.length === current.length) return false;
    persistScope(scope, next);
    return true;
  }

  function clearScope(scope: string) {
    const authScope = syncAuthScope();
    const manager = currentManager();
    const session = sessions.get(scope);
    if (!session?.managerId || session.managerId === manager) cancelSession(scope);
    if (authScoped && !authScope) return;
    const current = loadScope(scope);
    persistScope(scope, current.filter((entry) => !visible(entry, manager)));
  }

  const onStorage = (e: StorageEvent) => {
    if (
      e.key === null ||
      e.key === "persona.token" ||
      e.key === "persona.tokenId" ||
      e.key.includes(`:${LAYOUT_HISTORY_STORAGE_PREFIX}`) ||
      e.key.startsWith(LAYOUT_HISTORY_STORAGE_PREFIX)
    ) {
      syncAuthScope();
      volatile.clear();
      cache.clear();
      notify();
    }
  };

  let unsubscribeCredential: (() => void) | undefined;
  let unsubscribeManager: (() => void) | undefined;
  if (browserDefault && typeof window !== "undefined") {
    window.addEventListener("storage", onStorage);
    unsubscribeManager = onManagerChoice(notify);
    unsubscribeCredential = subscribeCredentialOwner(() => {
      activeAuthScope = readAuthScope();
      cancelAllSessions();
      volatile.clear();
      cache.clear();
      notify();
    });
  }

  function dispose() {
    cancelAllSessions();
    volatile.clear();
    cache.clear();
    if (browserDefault && typeof window !== "undefined") {
      window.removeEventListener("storage", onStorage);
    }
    unsubscribeCredential?.();
    unsubscribeCredential = undefined;
    unsubscribeManager?.();
    unsubscribeManager = undefined;
  }

  return {
    getEntries,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    hasActiveSession: (scope: string) => {
      syncAuthScope();
      const session = sessions.get(scope);
      return Boolean(session?.dirty && (!session.managerId || session.managerId === currentManager()));
    },
    recordEdit,
    updatePending,
    sealSession,
    captureBeforeAction,
    removeEntry,
    clearScope,
    dispose,
  };
}

export const layoutHistoryStore = createLayoutHistoryStore();
