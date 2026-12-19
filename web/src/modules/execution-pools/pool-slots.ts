// Declarative two-layer execution pool slots registry inside the execution-pools module:
//   - Binding slots hold a single pool reference with read/write adapters and optional inheritance (`inheritFrom`).
//   - Component panels list many references and load their UI component lazily only when expanded.
// Groups order them; lazy source loaders keep first-screen cost at zero and avoid reverse module imports.
import type { ComponentType } from "react";
import { api, enc } from "../../lib/api";
import type { ModelPurpose } from "../../lib/model-config";
import { MANAGER_HEADER } from "../../lib/manager-choice";

export type PoolSlotKind = "node" | "api";

export interface PoolBindingContext {
  purposes: readonly ModelPurpose[];
  routing?: { triagePoolId?: string; namingPoolId?: string } | null;
}

export interface PoolWriteContext {
  purposes: readonly ModelPurpose[];
  manager?: string;
}

export interface PoolSlotGroup {
  id: string;
  labelKey: string;
  order?: number;
  defaultOpen?: boolean;
}

export interface PoolBindingSlot {
  id: string;
  group: string;
  order?: number;
  labelKey: string;
  hintKey: string;
  inheritKey?: string;
  inheritFrom?: string;
  requiredKind: PoolSlotKind;
  purposeIds: readonly string[];
  ownerModule?: string;
  read: (ctx: PoolBindingContext) => string;
  write?: (poolId: string, ctx: PoolWriteContext) => Promise<void>;
}

export interface PoolSlotReference {
  poolId: string;
  label: string;
}

export interface PoolPanelPool {
  id: string;
  name?: string;
  kind?: PoolSlotKind;
}

export interface PoolPanelProps {
  pools: readonly PoolPanelPool[];
  onChanged: () => void;
}

export interface PoolComponentPanel {
  id: string;
  group: string;
  order?: number;
  titleKey: string;
  hintKey: string;
  ownerModule?: string;
  references?: () => Promise<readonly PoolSlotReference[]>;
  load: () => Promise<ComponentType<PoolPanelProps>>;
}

type PurposeWithPool = ModelPurpose & { pool?: string };

/** Reads the saved pool reference from the first matching purpose in ctx. */
export function purposePool(...purposeIds: string[]) {
  return (ctx: PoolBindingContext): string => {
    for (const id of purposeIds) {
      const p = ctx.purposes.find((x) => x.id === id) as PurposeWithPool | undefined;
      if (p?.pool?.trim()) return p.pool.trim();
    }
    return "";
  };
}

/** Saves a pool reference ("" clears it) onto every matching purpose via PATCH /model-config/purposes/{id}. */
export async function savePurposePool(
  purposeIds: readonly string[],
  poolId: string,
  purposes: readonly ModelPurpose[],
  manager?: string,
): Promise<void> {
  const headers = manager ? { [MANAGER_HEADER]: manager } : undefined;
  for (const id of purposeIds) {
    const p = purposes.find((x) => x.id === id);
    if (!p) continue;
    await api(`/model-config/purposes/${enc(id)}`, {
      method: "PATCH",
      headers,
      json: { revision: p.revision, pool: poolId || null },
    });
  }
}

/** Declares a binding slot backed by one or more model-config purposes' `pool` field. */
export function purposePoolSlot(
  spec: Omit<PoolBindingSlot, "read" | "write"> & { purposeIds: readonly string[] },
): PoolBindingSlot {
  return {
    ...spec,
    read: purposePool(...spec.purposeIds),
    write: (poolId, ctx) => savePurposePool(spec.purposeIds, poolId, ctx.purposes, ctx.manager),
  };
}

const groups = new Map<string, PoolSlotGroup>();
const slots = new Map<string, PoolBindingSlot>();
const panels = new Map<string, PoolComponentPanel>();
const listeners = new Set<() => void>();
let version = 0;

function changed() {
  version++;
  for (const l of listeners) l();
}

function claim(id: string) {
  if (slots.has(id) || panels.has(id)) {
    throw new Error(`pool slot or panel "${id}" is already registered`);
  }
}

export function registerPoolBindingSlot(slot: PoolBindingSlot): void {
  if (slots.get(slot.id) === slot) return;
  claim(slot.id);
  slots.set(slot.id, slot);
  changed();
}

export function registerPoolPanel(panel: PoolComponentPanel): void {
  if (panels.get(panel.id) === panel) return;
  claim(panel.id);
  panels.set(panel.id, panel);
  changed();
}

export function registerPoolSlotGroup(group: PoolSlotGroup): void {
  if (groups.get(group.id) === group) return;
  if (groups.has(group.id)) throw new Error(`pool slot group "${group.id}" is already registered`);
  groups.set(group.id, group);
  changed();
}

const byOrder = <T extends { order?: number; id: string }>(a: T, b: T) =>
  (a.order ?? 100) - (b.order ?? 100) || a.id.localeCompare(b.id);

export const poolBindingSlots = (): PoolBindingSlot[] => [...slots.values()].sort(byOrder);
export const poolBindingSlot = (id: string): PoolBindingSlot | undefined => slots.get(id);
export const poolPanels = (): PoolComponentPanel[] => [...panels.values()].sort(byOrder);

/** Groups in order; a group named by a slot or panel without explicit registration renders last under its id. */
export function poolSlotGroups(): PoolSlotGroup[] {
  const named = new Set([...slots.values(), ...panels.values()].map((s) => s.group));
  const out = [...groups.values()];
  for (const id of named) if (!groups.has(id)) out.push({ id, labelKey: id, order: 1000 });
  return out.sort(byOrder);
}

export function subscribePoolSlots(l: () => void): () => void {
  listeners.add(l);
  return () => listeners.delete(l);
}
export const poolSlotsVersion = () => version;

const sources: Array<() => Promise<unknown>> = [];
let sourcesLoaded: Promise<void> | null = null;

/** Adds a lazy source module whose side effects register slots/panels on demand (zero first-screen cost). */
export function addPoolSlotSource(load: () => Promise<unknown>): void {
  if (sources.includes(load)) return;
  sources.push(load);
  sourcesLoaded = null;
}

/** Loads every declared source once; individual load failures are ignored so other sources still register. */
export function loadPoolSlotSources(): Promise<void> {
  sourcesLoaded ??= Promise.all(sources.map((load) => load().catch(() => undefined))).then(() => undefined);
  return sourcesLoaded;
}

/** Test hook: clear registered slots, panels, and groups not matched by `keep`. */
export function resetPoolSlotsForTest(keep: (id: string) => boolean = () => false): void {
  for (const id of [...slots.keys()]) if (!keep(id)) slots.delete(id);
  for (const id of [...panels.keys()]) if (!keep(id)) panels.delete(id);
  for (const id of [...groups.keys()]) if (!keep(id)) groups.delete(id);
  changed();
}

/** The effective pool for a slot: its own reference, or recursively the pool of `inheritFrom` when unset. */
export function effectiveSlotPool(
  slot: PoolBindingSlot,
  ctx: PoolBindingContext,
  seen = new Set<string>(),
): { poolId: string; inherited: boolean } {
  const own = slot.read(ctx);
  if (own || !slot.inheritFrom || seen.has(slot.id)) return { poolId: own, inherited: false };
  seen.add(slot.id);
  const parent = slots.get(slot.inheritFrom);
  if (!parent) return { poolId: "", inherited: false };
  const up = effectiveSlotPool(parent, ctx, seen);
  return { poolId: up.poolId, inherited: Boolean(up.poolId) };
}

/** Maps each poolId to the human-readable labels of every binding slot and component panel item referencing it. */
export function poolReferenceIndex(
  bindings: readonly PoolBindingSlot[],
  ctx: PoolBindingContext,
  panelRefs: Readonly<Record<string, readonly PoolSlotReference[] | undefined>>,
  label: (slot: PoolBindingSlot) => string,
): Map<string, string[]> {
  const out = new Map<string, string[]>();
  const add = (poolId: string, who: string) => {
    if (!poolId) return;
    const list = out.get(poolId) ?? [];
    if (!list.includes(who)) list.push(who);
    out.set(poolId, list);
  };
  for (const s of bindings) {
    const id = s.read(ctx);
    if (id) add(id, label(s));
  }
  for (const refs of Object.values(panelRefs)) {
    for (const r of refs ?? []) add(r.poolId, r.label);
  }
  return out;
}
