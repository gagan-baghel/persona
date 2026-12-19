// Stream protocol 2 (`assistant_surface_stream`) incremental Surface Patch consumer (RFC 4.5, Phase 2).
// Mirrors `sdk/go/wire/surfacestream.go` and `server/internal/hub/surface_stream.go`:
// - Processes `surface_begin`, `patch_model` (RFC 7396 Merge Patch subset), `patch_section`,
//   `patch_item`, `surface_commit`, and `surface_abort`.
// - Enforces `protocol === 2`, monotonic `seq`, and DataModel budgets/prototype-key rejection.
// - Holds persistent `reply` and `open` actions strictly read-only locked until `surface_commit`
//   arrives with authoritative Hub registration (`registered === true`, `readonly === false`).
import type { SurfaceStreamEnvelope, SurfaceStreamFrame, ViewDisplayMode } from "./extension-wire";
import { onHubEvent } from "./store";
import { isForbiddenProtoKey, validateDataModel, type DataModelMap } from "./view-expr";

export const SURFACE_STREAM_PROTOCOL = 2;

export type SurfaceState = "idle" | "streaming" | "committed" | "aborted";

export interface SurfaceSection {
  key: string;
  title?: string;
  footer?: string;
  items: Record<string, unknown>[];
}

export interface SurfaceSnapshot {
  surfaceId: string;
  state: SurfaceState;
  lastSeq: number;
  readonly: boolean;
  registered: boolean;
  viewKey: string;
  version: number;
  abortReason: string;
  title: string;
  fallback: string;
  displayMode?: ViewDisplayMode;
  model: DataModelMap;
  sections: SurfaceSection[];
}

const isPlainObject = (v: unknown): v is Record<string, unknown> =>
  typeof v === "object" && v !== null && !Array.isArray(v);

/** RFC 7396 JSON Merge Patch subset: null deletes keys, nested objects merge, arrays/primitives replace. */
export function applyMergePatch(base: DataModelMap, patch: DataModelMap): DataModelMap {
  const out: DataModelMap = { ...base };
  for (const [k, pv] of Object.entries(patch)) {
    if (isForbiddenProtoKey(k)) continue;
    if (pv === null) {
      delete out[k];
      continue;
    }
    if (isPlainObject(pv)) {
      const cur = isPlainObject(out[k]) ? (out[k] as DataModelMap) : {};
      out[k] = applyMergePatch(cur, pv);
      continue;
    }
    out[k] = pv;
  }
  return out;
}

/**
 * Stateful reducer for one stream protocol 2 surface (`surface_id`).
 * Maintains immutable `snapshot()` outputs suitable for React `useSyncExternalStore` or state hooks.
 */
export class SurfaceStreamReducer {
  private surfaceId: string;
  private state: SurfaceState = "idle";
  private lastSeq = 0;
  private registered = false;
  private viewKey = "";
  private version = 0;
  private abortReason = "";
  private title = "";
  private fallback = "";
  private displayMode: ViewDisplayMode | undefined;
  private model: DataModelMap = {};
  private sections: SurfaceSection[] = [];

  constructor(surfaceId = "") {
    this.surfaceId = surfaceId;
  }

  /** True while persistent `reply` / `open` actions must stay locked (everything except committed + registered). */
  get readOnly(): boolean {
    return this.state !== "committed" || !this.registered;
  }

  /** Whether an action object may execute right now on this surface (mirrors Go `CanExecuteAction`). */
  canExecuteAction(
    action:
      | {
          reply?: string;
          open?: string;
          push?: unknown;
          pop?: boolean;
          set?: Record<string, unknown>;
          submit?: boolean;
          confirm?: string;
        }
      | undefined,
  ): boolean {
    if (!action || this.state === "idle" || this.state === "aborted") return false;
    const hasReply = typeof action.reply === "string" && action.reply.length > 0;
    const hasOpen = typeof action.open === "string" && action.open.length > 0;
    const hasPush = action.push !== undefined && action.push !== null;
    const hasPop = action.pop === true;
    const hasSet = Boolean(action.set && Object.keys(action.set).length > 0);
    const kinds = Number(hasReply) + Number(hasOpen) + Number(hasPush) + Number(hasPop) + Number(hasSet);
    if (kinds !== 1) return false;
    if (hasSet) return !action.submit && !action.confirm;
    if (action.submit && !hasReply) return false;
    if (hasReply || hasOpen) return !this.readOnly;
    return this.state === "committed";
  }

  /** Applies an authoritative Hub `SurfaceStreamEnvelope` (`assistant_surface_stream` WS event). */
  applyEnvelope(envelope: SurfaceStreamEnvelope): { ok: true } | { ok: false; error: string } {
    if (!envelope || envelope.type !== "assistant_surface_stream" || !envelope.frame) {
      return { ok: false, error: "surface stream: invalid envelope" };
    }
    if (envelope.surface_id && envelope.frame.surface_id && envelope.surface_id !== envelope.frame.surface_id) {
      return {
        ok: false,
        error: `surface stream: envelope surface_id "${envelope.surface_id}" does not match frame surface_id "${envelope.frame.surface_id}"`,
      };
    }
    const res = this.applyFrame(envelope.frame, {
      hubReadonly: envelope.readonly,
    });
    return res;
  }

  /** Applies one `SurfaceStreamFrame` (from WS envelope or JSONL stream). */
  applyFrame(
    frame: SurfaceStreamFrame,
    opts?: { hubReadonly?: boolean },
  ): { ok: true } | { ok: false; error: string } {
    if (!frame || frame.protocol !== SURFACE_STREAM_PROTOCOL) {
      return { ok: false, error: `surface stream: protocol must be ${SURFACE_STREAM_PROTOCOL}` };
    }
    if (!frame.surface_id) {
      return { ok: false, error: "surface stream: surface_id is required" };
    }
    if (!this.surfaceId) {
      this.surfaceId = frame.surface_id;
    } else if (frame.surface_id !== this.surfaceId) {
      return { ok: false, error: `surface stream: surface_id "${frame.surface_id}" does not match "${this.surfaceId}"` };
    }
    if (typeof frame.seq !== "number" || !Number.isSafeInteger(frame.seq) || frame.seq <= 0 || frame.seq <= this.lastSeq) {
      return { ok: false, error: `surface stream: seq ${frame.seq} must be strictly greater than ${this.lastSeq}` };
    }

    switch (frame.op) {
      case "surface_begin": {
        if (this.state !== "idle") {
          return { ok: false, error: `surface stream: surface_begin not allowed in state "${this.state}"` };
        }
        if (frame.ui_version !== 14) {
          return { ok: false, error: `surface stream: ui_version must be 14, got ${String(frame.ui_version)}` };
        }
        if (typeof frame.fallback !== "string" || !frame.fallback.trim()) {
          return { ok: false, error: "surface stream: fallback is required" };
        }
        let initModel: DataModelMap = {};
        if (frame.model !== undefined) {
          const check = validateDataModel(frame.model);
          if (!check.ok) return { ok: false, error: check.error };
          initModel = { ...(frame.model as DataModelMap) };
        }
        this.title = frame.title ?? "";
        this.fallback = frame.fallback;
        this.displayMode = frame.display_mode;
        this.model = initModel;
        this.sections = [];
        this.state = "streaming";
        this.registered = false;
        this.lastSeq = frame.seq;
        return { ok: true };
      }

      case "patch_model": {
        if (this.state !== "streaming") {
          return { ok: false, error: `surface stream: patch_model not allowed in state "${this.state}"` };
        }
        if (!isPlainObject(frame.patch)) {
          return { ok: false, error: "surface stream: patch_model requires patch object" };
        }
        const checkPatch = validateDataModel(frame.patch);
        if (!checkPatch.ok) return { ok: false, error: checkPatch.error };
        const merged = applyMergePatch(this.model, frame.patch);
        const checkMerged = validateDataModel(merged);
        if (!checkMerged.ok) return { ok: false, error: checkMerged.error };
        this.model = merged;
        this.lastSeq = frame.seq;
        return { ok: true };
      }

      case "patch_section": {
        if (this.state !== "streaming") {
          return { ok: false, error: `surface stream: patch_section not allowed in state "${this.state}"` };
        }
        if (!frame.section_key) {
          return { ok: false, error: "surface stream: section_key is required" };
        }
        const idx = this.sections.findIndex((s) => s.key === frame.section_key);
        if (frame.remove) {
          if (idx >= 0) this.sections.splice(idx, 1);
          this.lastSeq = frame.seq;
          return { ok: true };
        }
        if (idx >= 0) {
          const updated: SurfaceSection = {
            ...this.sections[idx],
            ...(frame.title ? { title: frame.title } : {}),
            ...(frame.footer ? { footer: frame.footer } : {}),
          };
          if (frame.before_section && frame.before_section !== frame.section_key) {
            const targetIdx = this.sections.findIndex((s) => s.key === frame.before_section);
            if (targetIdx >= 0) {
              this.sections.splice(idx, 1);
              const pos = this.sections.findIndex((s) => s.key === frame.before_section);
              this.sections.splice(pos, 0, updated);
            } else {
              this.sections[idx] = updated;
            }
          } else {
            this.sections[idx] = updated;
          }
        } else {
          const sec: SurfaceSection = {
            key: frame.section_key,
            ...(frame.title ? { title: frame.title } : {}),
            ...(frame.footer ? { footer: frame.footer } : {}),
            items: [],
          };
          if (frame.before_section) {
            const pos = this.sections.findIndex((s) => s.key === frame.before_section);
            if (pos >= 0) this.sections.splice(pos, 0, sec);
            else this.sections.push(sec);
          } else {
            this.sections.push(sec);
          }
        }
        this.lastSeq = frame.seq;
        return { ok: true };
      }

      case "patch_item": {
        if (this.state !== "streaming") {
          return { ok: false, error: `surface stream: patch_item not allowed in state "${this.state}"` };
        }
        if (!frame.section_key || !frame.item_key) {
          return { ok: false, error: "surface stream: section_key and item_key are required" };
        }
        let secIdx = this.sections.findIndex((s) => s.key === frame.section_key);
        if (secIdx < 0) {
          if (frame.remove) {
            this.lastSeq = frame.seq;
            return { ok: true };
          }
          this.sections.push({ key: frame.section_key, items: [] });
          secIdx = this.sections.length - 1;
        }
        const sec = this.sections[secIdx];
        const items = [...sec.items];
        const itemIdx = items.findIndex((it) => it.key === frame.item_key);
        if (frame.remove) {
          if (itemIdx >= 0) items.splice(itemIdx, 1);
          this.sections[secIdx] = { ...sec, items };
          this.lastSeq = frame.seq;
          return { ok: true };
        }
        if (!isPlainObject(frame.item)) {
          return { ok: false, error: "surface stream: patch_item requires item unless remove is true" };
        }
        const rawItem = frame.item as Record<string, unknown>;
        if (typeof rawItem.key === "string" && rawItem.key && rawItem.key !== frame.item_key) {
          return { ok: false, error: `surface stream: item.key "${rawItem.key}" does not match item_key "${frame.item_key}"` };
        }
        const normalized: Record<string, unknown> = { ...rawItem, key: frame.item_key };
        if (itemIdx >= 0) {
          items[itemIdx] = normalized;
          if (frame.before_item && frame.before_item !== frame.item_key) {
            const targetIdx = items.findIndex((it) => it.key === frame.before_item);
            if (targetIdx >= 0) {
              items.splice(itemIdx, 1);
              const pos = items.findIndex((it) => it.key === frame.before_item);
              items.splice(pos, 0, normalized);
            }
          }
        } else if (frame.before_item) {
          const pos = items.findIndex((it) => it.key === frame.before_item);
          if (pos >= 0) items.splice(pos, 0, normalized);
          else items.push(normalized);
        } else {
          items.push(normalized);
        }
        this.sections[secIdx] = { ...sec, items };
        this.lastSeq = frame.seq;
        return { ok: true };
      }

      case "surface_commit": {
        if (this.state !== "streaming") {
          return { ok: false, error: `surface stream: surface_commit not allowed in state "${this.state}"` };
        }
        this.state = "committed";
        this.lastSeq = frame.seq;
        // Persistent actions unlock ONLY when authoritative Hub registration succeeded and readonly is lifted.
        const hubUnlocked = opts?.hubReadonly !== true;
        if (frame.registered === true && hubUnlocked) {
          this.registered = true;
          this.viewKey = frame.view_key ?? "";
          this.version = typeof frame.version === "number" && frame.version >= 1 ? frame.version : 1;
        } else {
          this.registered = false;
        }
        return { ok: true };
      }

      case "surface_abort": {
        if (this.state === "committed" || this.state === "aborted") {
          return { ok: false, error: `surface stream: surface_abort not allowed in state "${this.state}"` };
        }
        if (typeof frame.fallback === "string" && frame.fallback.trim()) {
          this.fallback = frame.fallback;
        }
        this.state = "aborted";
        this.registered = false;
        this.abortReason = frame.reason ?? "";
        this.lastSeq = frame.seq;
        return { ok: true };
      }

      default:
        return { ok: false, error: `surface stream: unknown op` };
    }
  }

  /** Materializes the current surface into a raw UI v14 View object ready for rendering. */
  buildRawView(): Record<string, unknown> {
    return {
      ...(this.title ? { title: this.title } : {}),
      fallback: this.fallback,
      ...(this.displayMode ? { display_mode: this.displayMode } : {}),
      ...(Object.keys(this.model).length > 0 ? { model: { ...this.model } } : {}),
      sections: this.sections.map((s) => ({
        key: s.key,
        ...(s.title ? { title: s.title } : {}),
        ...(s.footer ? { footer: s.footer } : {}),
        items: s.items.map((it) => ({ ...it })),
      })),
    };
  }

  snapshot(): SurfaceSnapshot {
    return {
      surfaceId: this.surfaceId,
      state: this.state,
      lastSeq: this.lastSeq,
      readonly: this.readOnly,
      registered: this.registered,
      viewKey: this.viewKey,
      version: this.version,
      abortReason: this.abortReason,
      title: this.title,
      fallback: this.fallback,
      displayMode: this.displayMode,
      model: { ...this.model },
      sections: this.sections.map((s) => ({ ...s, items: [...s.items] })),
    };
  }
}

// ── Reactive conversation surface stream store (`assistant_surface_stream`) ──

const EMPTY_SURFACES: Readonly<Record<string, SurfaceSnapshot>> = Object.freeze({});
const reducers = new Map<string, Map<string, SurfaceStreamReducer>>();
let snapshots = new Map<string, Record<string, SurfaceSnapshot>>();
const streamListeners = new Set<() => void>();

function notifyStreamListeners() {
  streamListeners.forEach((l) => l());
}

/** Applies an incoming `assistant_surface_stream` WS event envelope to the conversation's surface store. */
export function applySurfaceStreamEnvelope(raw: Record<string, unknown>): { ok: true; snapshot: SurfaceSnapshot } | { ok: false; error: string } {
  const conversation = typeof raw.conversation === "string" ? raw.conversation : "";
  const surfaceId = typeof raw.surface_id === "string"
    ? raw.surface_id
    : (isPlainObject(raw.frame) && typeof raw.frame.surface_id === "string" ? raw.frame.surface_id : "");
  if (!conversation || !surfaceId || isForbiddenProtoKey(conversation) || isForbiddenProtoKey(surfaceId)) {
    return { ok: false, error: "surface stream: conversation and surface_id are required" };
  }
  const existingConv = reducers.get(conversation);
  const existingReducer = existingConv?.get(surfaceId);
  const reducer = existingReducer ?? new SurfaceStreamReducer(surfaceId);
  const res = reducer.applyEnvelope(raw as unknown as SurfaceStreamEnvelope);
  if (!res.ok) return res;
  if (!existingReducer) {
    let convMap = existingConv;
    if (!convMap) {
      convMap = new Map();
      reducers.set(conversation, convMap);
    }
    convMap.set(surfaceId, reducer);
  }
  const snap = reducer.snapshot();
  const nextConv: Record<string, SurfaceSnapshot> = {
    ...(snapshots.get(conversation) ?? {}),
    [surfaceId]: snap,
  };
  snapshots = new Map(snapshots);
  snapshots.set(conversation, nextConv);
  notifyStreamListeners();
  return { ok: true, snapshot: snap };
}

export function getConversationSurfaces(conversation: string): Readonly<Record<string, SurfaceSnapshot>> {
  return snapshots.get(conversation) ?? EMPTY_SURFACES;
}

export function subscribeSurfaceStreams(listener: () => void): () => void {
  streamListeners.add(listener);
  return () => streamListeners.delete(listener);
}

export function resetSurfaceStreams(): void {
  reducers.clear();
  snapshots = new Map();
  notifyStreamListeners();
}

onHubEvent("assistant_surface_stream", (m) => {
  applySurfaceStreamEnvelope(m);
});

