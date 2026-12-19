// Preference scope resolution and drift wire contract matching server/internal/assistantwire/pref_scope.go.
import { DEFAULT_TEXT_SIZE, DEFAULT_THEME } from "./settings/appearance-prefs";
import { DEFAULT_SETTINGS_SCROLL_MODE } from "./settings/scroll-mode";
import { feedCacheScope, scopedKey } from "./feed-cache";

export const PREF_SCOPE_RESOLVE_PATH = "/assistant/settings/pref-scope/resolve";
export const PREF_SCOPE_DRIFT_PATH = "/assistant/settings/pref-scope/drift";
export const ACCOUNT_LANGUAGE_PATH = "/settings/account-language";

export const PREF_SCOPE_KEYS = ["device.theme", "device.language", "device.text_size", "device.settings_scroll_mode"] as const;
export type PrefScopeKey = (typeof PREF_SCOPE_KEYS)[number];

export const PREF_SCOPE_POLICIES = ["device-only", "follow-account", "account-only"] as const;
export type PrefScopePolicy = (typeof PREF_SCOPE_POLICIES)[number];

export const PREF_SCOPE_SOURCES = ["account", "device", "default", "none"] as const;
export type PrefScopeSource = (typeof PREF_SCOPE_SOURCES)[number];

export const PREF_SCOPE_REASONS = [
  "pref_scope_disabled", "account_only", "account_only_default", "device_only", "device_only_default",
  "follow_account", "follow_account_device_fallback", "follow_account_default", "account_device_conflict", "no_value",
] as const;
export type PrefScopeReason = (typeof PREF_SCOPE_REASONS)[number];

export type PrefScopeValue = "system" | "light" | "dark" | "en" | "zh-Hans" | "ja" | "small" | "standard" | "large" | "on" | "off";

export const PREF_SCOPE_ALLOWED_VALUES: Record<PrefScopeKey, readonly PrefScopeValue[]> = {
  "device.theme": ["system", "light", "dark"],
  "device.language": ["system", "en", "zh-Hans", "ja"],
  "device.text_size": ["small", "standard", "large"],
  "device.settings_scroll_mode": ["on", "off"],
};

export const PREF_SCOPE_DEFAULTS: Record<PrefScopeKey, PrefScopeValue> = {
  "device.theme": DEFAULT_THEME,
  "device.language": "system",
  "device.text_size": DEFAULT_TEXT_SIZE,
  "device.settings_scroll_mode": DEFAULT_SETTINGS_SCROLL_MODE ? "on" : "off",
};

export interface PrefScopePreference {
  key: PrefScopeKey;
  policy?: PrefScopePolicy;
  account_value?: PrefScopeValue;
  device_value?: PrefScopeValue;
  default_value?: PrefScopeValue;
}

export interface PrefScopeRequest {
  preferences: PrefScopePreference[];
}

export interface PrefScopeResolution {
  key: PrefScopeKey;
  effective_value: PrefScopeValue | "";
  source: PrefScopeSource;
  reason: PrefScopeReason;
}

export interface PrefScopeDriftEntry extends PrefScopeResolution {
  account_value: PrefScopeValue;
  device_value: PrefScopeValue;
}

export interface PrefScopeResolveResponse {
  items: PrefScopeResolution[];
}

export interface PrefScopeDriftResponse {
  items: PrefScopeDriftEntry[];
}

export interface PrefScopeConfig {
  enabled: boolean;
  policies: Record<PrefScopeKey, PrefScopePolicy>;
  accountValues: Partial<Record<PrefScopeKey, PrefScopeValue | null>>;
}

export type PrefScopeDeviceSnapshot = Record<PrefScopeKey, PrefScopeValue>;

const isRecord = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === "object" && !Array.isArray(v);

export const isPrefScopeKey = (v: unknown): v is PrefScopeKey => typeof v === "string" && (PREF_SCOPE_KEYS as readonly string[]).includes(v);
export const isPrefScopePolicy = (v: unknown): v is PrefScopePolicy => typeof v === "string" && (PREF_SCOPE_POLICIES as readonly string[]).includes(v);
export const isPrefScopeSource = (v: unknown): v is PrefScopeSource => typeof v === "string" && (PREF_SCOPE_SOURCES as readonly string[]).includes(v);
export const isPrefScopeReason = (v: unknown): v is PrefScopeReason => typeof v === "string" && (PREF_SCOPE_REASONS as readonly string[]).includes(v);
export const isAllowedPrefScopeValue = (key: PrefScopeKey, v: unknown): v is PrefScopeValue =>
  typeof v === "string" && (PREF_SCOPE_ALLOWED_VALUES[key] as readonly string[]).includes(v);

function isResolutionItem(v: unknown): v is PrefScopeResolution {
  if (!isRecord(v) || !isPrefScopeKey(v.key) || !isPrefScopeSource(v.source) || !isPrefScopeReason(v.reason)) return false;
  return typeof v.effective_value === "string" && (v.effective_value === "" || isAllowedPrefScopeValue(v.key, v.effective_value));
}

export const isPrefScopeResolveResponse = (v: unknown): v is PrefScopeResolveResponse =>
  isRecord(v) && Array.isArray(v.items) && v.items.every(isResolutionItem);

function isDriftItem(v: unknown): v is PrefScopeDriftEntry {
  if (!isResolutionItem(v)) return false;
  const raw = v as unknown as Record<string, unknown>;
  return isAllowedPrefScopeValue(v.key, raw.account_value) && isAllowedPrefScopeValue(v.key, raw.device_value);
}

export const isPrefScopeDriftResponse = (v: unknown): v is PrefScopeDriftResponse =>
  isRecord(v) && Array.isArray(v.items) && v.items.every(isDriftItem);

export function defaultPrefScopeConfig(): PrefScopeConfig {
  return {
    enabled: false,
    policies: { "device.theme": "device-only", "device.language": "device-only", "device.text_size": "device-only", "device.settings_scroll_mode": "device-only" },
    accountValues: {},
  };
}

// Keep account comparison values in the same hub-and-sign-in partition as other persisted account views.
export const prefScopeStorageKey = (manager: string): string | null =>
  manager ? scopedKey(feedCacheScope(), `pref-scope:v1:${manager}`) : null;

export function readPrefScopeConfig(manager: string): PrefScopeConfig {
  const fallback = defaultPrefScopeConfig();
  if (!manager) return fallback;
  try {
    const key = prefScopeStorageKey(manager);
    if (!key) return fallback;
    const raw = localStorage.getItem(key);
    if (!raw) return fallback;
    const parsed: unknown = JSON.parse(raw);
    if (!isRecord(parsed)) return fallback;
    const policies = { ...fallback.policies };
    if (isRecord(parsed.policies)) {
      for (const key of PREF_SCOPE_KEYS) if (isPrefScopePolicy(parsed.policies[key])) policies[key] = parsed.policies[key];
    }
    const accountValues: Partial<Record<PrefScopeKey, PrefScopeValue | null>> = {};
    if (isRecord(parsed.accountValues)) {
      for (const key of PREF_SCOPE_KEYS) {
        const value = parsed.accountValues[key];
        if (value === null || isAllowedPrefScopeValue(key, value)) accountValues[key] = value;
      }
    }
    return { enabled: parsed.enabled === true, policies, accountValues };
  } catch {
    return fallback;
  }
}

export function writePrefScopeConfig(manager: string, config: PrefScopeConfig): void {
  if (!manager) return;
  try {
    const isDefault = !config.enabled && PREF_SCOPE_KEYS.every((k) => config.policies[k] === "device-only" && config.accountValues[k] === undefined);
    const key = prefScopeStorageKey(manager);
    if (!key) return;
    if (isDefault) localStorage.removeItem(key);
    else localStorage.setItem(key, JSON.stringify(config));
  } catch {
    // Ignore blocked storage; in-memory state still serves the open view.
  }
}

export const normalizeDeviceValue = (key: PrefScopeKey, raw: string): PrefScopeValue =>
  isAllowedPrefScopeValue(key, raw) ? raw : PREF_SCOPE_DEFAULTS[key];

export function buildPrefScopeRequest(
  config: PrefScopeConfig,
  deviceValues: PrefScopeDeviceSnapshot,
  accountLanguage?: string,
): PrefScopeRequest {
  const preferences: PrefScopePreference[] = PREF_SCOPE_KEYS.map((key) => {
    const accountOverride = config.accountValues[key];
    const seededAccount = accountOverride === null
      ? undefined
      : accountOverride ??
        (key === "device.language" && accountLanguage && isAllowedPrefScopeValue(key, accountLanguage) ? accountLanguage : undefined);
    const entry: PrefScopePreference = {
      key,
      policy: config.policies[key],
      device_value: normalizeDeviceValue(key, deviceValues[key]),
      default_value: PREF_SCOPE_DEFAULTS[key],
    };
    if (seededAccount !== undefined) entry.account_value = seededAccount;
    return entry;
  });
  return { preferences };
}
