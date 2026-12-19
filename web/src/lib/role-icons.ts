import { useSyncExternalStore } from "react";
import courierIcon from "../assets/rpg-roles/courier.webp";
import goblinIcon from "../assets/rpg-roles/goblin.webp";
import orcIcon from "../assets/rpg-roles/orc.webp";
import skeletonIcon from "../assets/rpg-roles/skeleton.webp";
import watcherEyeIcon from "../assets/rpg-roles/watcher-eye.webp";
import wizardIcon from "../assets/rpg-roles/wizard.webp";
import wraithIcon from "../assets/rpg-roles/wraith.webp";
export type RoleIconSlot = "main_chat" | "direction_lead" | "task_leader" | "worker" | "subagent" | "supervision" | "scheduled_task";
export type RpgRole = "wizard" | "wraith" | "orc" | "goblin" | "skeleton" | "watcher-eye" | "courier";
export type RoleIconId = RoleIconSlot | RpgRole;

export const ROLE_ICON_SLOTS: readonly RoleIconSlot[] = [
  "main_chat",
  "direction_lead",
  "task_leader",
  "worker",
  "subagent",
  "supervision",
  "scheduled_task",
];

export const RPG_ROLE_TO_SLOT: Record<RpgRole, RoleIconSlot> = {
  wizard: "main_chat",
  wraith: "direction_lead",
  orc: "task_leader",
  goblin: "worker",
  skeleton: "subagent",
  "watcher-eye": "supervision",
  courier: "scheduled_task",
};

export const SLOT_TO_RPG_ROLE: Record<RoleIconSlot, RpgRole> = {
  main_chat: "wizard",
  direction_lead: "wraith",
  task_leader: "orc",
  worker: "goblin",
  subagent: "skeleton",
  supervision: "watcher-eye",
  scheduled_task: "courier",
};

export interface RoleIconPack {
  id: string;
  assets: Record<RoleIconSlot, string>;
}

export const DEFAULT_ROLE_ICON_PACK: RoleIconPack = {
  id: "rpg-pixel",
  assets: {
    main_chat: wizardIcon,
    direction_lead: wraithIcon,
    task_leader: orcIcon,
    worker: goblinIcon,
    subagent: skeletonIcon,
    supervision: watcherEyeIcon,
    scheduled_task: courierIcon,
  },
};

export const ROLE_ICON_OVERRIDES_KEY = "persona.labs.role_icon_overrides";
export const ROLE_ICON_CANVAS_SIZE = 96;
export const MAX_ROLE_ICON_FILE_BYTES = 5 * 1024 * 1024;
export const MAX_ROLE_ICON_DATA_URL_LENGTH = 120_000;

const ALLOWED_IMAGE_TYPES = new Set([
  "image/png",
  "image/webp",
  "image/jpeg",
  "image/gif",
  "image/svg+xml",
]);

const DATA_URL_RE = /^data:image\/(?:webp|png);base64,[A-Za-z0-9+/=]+$/;

export type RoleIconOverrides = Partial<Record<RoleIconSlot, string>>;

export type RoleIconOverrideError = "invalid_format" | "too_large" | "storage_error" | "decode_error";

export type RoleIconOverrideResult = { ok: true } | { ok: false; reason: RoleIconOverrideError };

export function normalizeRoleSlot(role: RoleIconId): RoleIconSlot {
  return role in RPG_ROLE_TO_SLOT ? RPG_ROLE_TO_SLOT[role as RpgRole] : (role as RoleIconSlot);
}

export function isValidRoleIconDataUrl(value: unknown): value is string {
  return typeof value === "string" && value.length <= MAX_ROLE_ICON_DATA_URL_LENGTH && DATA_URL_RE.test(value);
}

const EMPTY_OVERRIDES: RoleIconOverrides = Object.freeze({});
let cachedRaw: string | null | undefined = undefined;
let cachedSnapshot: RoleIconOverrides = EMPTY_OVERRIDES;
const listeners = new Set<() => void>();

function notify(): void {
  for (const listener of listeners) listener();
}

function readRawStorage(): string | null {
  try {
    return typeof localStorage === "undefined" ? null : localStorage.getItem(ROLE_ICON_OVERRIDES_KEY);
  } catch {
    return null;
  }
}

function parseOverrides(raw: string | null): RoleIconOverrides {
  if (!raw) return EMPTY_OVERRIDES;
  try {
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return EMPTY_OVERRIDES;
    const next: RoleIconOverrides = {};
    let count = 0;
    for (const slot of ROLE_ICON_SLOTS) {
      const value = (parsed as Record<string, unknown>)[slot];
      if (isValidRoleIconDataUrl(value)) {
        next[slot] = value;
        count++;
      }
    }
    return count > 0 ? Object.freeze(next) : EMPTY_OVERRIDES;
  } catch {
    return EMPTY_OVERRIDES;
  }
}

export function readRoleIconOverrides(): RoleIconOverrides {
  const raw = readRawStorage();
  if (raw === cachedRaw) return cachedSnapshot;
  cachedRaw = raw;
  cachedSnapshot = parseOverrides(raw);
  return cachedSnapshot;
}

function writeOverrides(next: RoleIconOverrides): RoleIconOverrideResult {
  const cleaned: RoleIconOverrides = {};
  let count = 0;
  for (const slot of ROLE_ICON_SLOTS) {
    const value = next[slot];
    if (isValidRoleIconDataUrl(value)) {
      cleaned[slot] = value;
      count++;
    }
  }
  try {
    if (typeof localStorage === "undefined") return { ok: false, reason: "storage_error" };
    if (count === 0) {
      localStorage.removeItem(ROLE_ICON_OVERRIDES_KEY);
      cachedRaw = null;
      cachedSnapshot = EMPTY_OVERRIDES;
    } else {
      const serialized = JSON.stringify(cleaned);
      localStorage.setItem(ROLE_ICON_OVERRIDES_KEY, serialized);
      cachedRaw = serialized;
      cachedSnapshot = Object.freeze(cleaned);
    }
    notify();
    return { ok: true };
  } catch {
    return { ok: false, reason: "storage_error" };
  }
}

export function setRoleIconOverride(role: RoleIconId, dataUrl: string): RoleIconOverrideResult {
  if (typeof dataUrl !== "string" || !DATA_URL_RE.test(dataUrl)) {
    return { ok: false, reason: "invalid_format" };
  }
  if (dataUrl.length > MAX_ROLE_ICON_DATA_URL_LENGTH) {
    return { ok: false, reason: "too_large" };
  }
  const slot = normalizeRoleSlot(role);
  const current = readRoleIconOverrides();
  return writeOverrides({ ...current, [slot]: dataUrl });
}

export function clearRoleIconOverride(role: RoleIconId): void {
  const slot = normalizeRoleSlot(role);
  const current = readRoleIconOverrides();
  if (!(slot in current)) return;
  const next = { ...current };
  delete next[slot];
  writeOverrides(next);
}

export function resetAllRoleIconOverrides(): void {
  writeOverrides({});
}

export function subscribeRoleIconOverrides(listener: () => void): () => void {
  listeners.add(listener);
  if (typeof window === "undefined") return () => { listeners.delete(listener); };
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key === ROLE_ICON_OVERRIDES_KEY) {
      cachedRaw = undefined;
      listener();
    }
  };
  window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", onStorage);
  };
}

export function useRoleIconOverrides(): RoleIconOverrides {
  return useSyncExternalStore(subscribeRoleIconOverrides, readRoleIconOverrides, readRoleIconOverrides);
}

export function resolveRoleIconSrc(
  role: RoleIconId,
  overrides: RoleIconOverrides = readRoleIconOverrides(),
  pack: RoleIconPack = DEFAULT_ROLE_ICON_PACK,
): string {
  const slot = normalizeRoleSlot(role);
  const custom = overrides[slot];
  if (isValidRoleIconDataUrl(custom)) return custom;
  return pack.assets[slot];
}

export function useRoleIconSrc(role: RoleIconId): string {
  const overrides = useRoleIconOverrides();
  return resolveRoleIconSrc(role, overrides);
}

export async function encodeRoleIconFile(file: File): Promise<{ ok: true; dataUrl: string } | { ok: false; reason: RoleIconOverrideError }> {
  if (!ALLOWED_IMAGE_TYPES.has(file.type)) {
    return { ok: false, reason: "invalid_format" };
  }
  if (file.size > MAX_ROLE_ICON_FILE_BYTES) {
    return { ok: false, reason: "too_large" };
  }
  if (typeof document === "undefined" || typeof URL === "undefined" || typeof URL.createObjectURL !== "function") {
    return { ok: false, reason: "decode_error" };
  }
  const objectUrl = URL.createObjectURL(file);
  try {
    const img = await new Promise<HTMLImageElement>((resolve, reject) => {
      const el = new Image();
      el.onload = () => resolve(el);
      el.onerror = () => reject(new Error("decode_error"));
      el.src = objectUrl;
    });
    const width = img.naturalWidth || img.width;
    const height = img.naturalHeight || img.height;
    if (!width || !height) return { ok: false, reason: "decode_error" };

    const canvas = document.createElement("canvas");
    canvas.width = ROLE_ICON_CANVAS_SIZE;
    canvas.height = ROLE_ICON_CANVAS_SIZE;
    const ctx = canvas.getContext("2d");
    if (!ctx) return { ok: false, reason: "decode_error" };

    ctx.clearRect(0, 0, ROLE_ICON_CANVAS_SIZE, ROLE_ICON_CANVAS_SIZE);
    const scale = Math.min(ROLE_ICON_CANVAS_SIZE / width, ROLE_ICON_CANVAS_SIZE / height);
    const drawW = width * scale;
    const drawH = height * scale;
    const offsetX = (ROLE_ICON_CANVAS_SIZE - drawW) / 2;
    const offsetY = (ROLE_ICON_CANVAS_SIZE - drawH) / 2;
    ctx.drawImage(img, offsetX, offsetY, drawW, drawH);

    let dataUrl = canvas.toDataURL("image/webp", 0.9);
    if (!dataUrl.startsWith("data:image/webp;base64,")) {
      dataUrl = canvas.toDataURL("image/png");
    }
    if (dataUrl.length > MAX_ROLE_ICON_DATA_URL_LENGTH && dataUrl.startsWith("data:image/webp;base64,")) {
      dataUrl = canvas.toDataURL("image/webp", 0.72);
    }
    if (!DATA_URL_RE.test(dataUrl)) return { ok: false, reason: "invalid_format" };
    if (dataUrl.length > MAX_ROLE_ICON_DATA_URL_LENGTH) return { ok: false, reason: "too_large" };
    return { ok: true, dataUrl };
  } catch {
    return { ok: false, reason: "decode_error" };
  } finally {
    URL.revokeObjectURL(objectUrl);
  }
}
