import { useSyncExternalStore } from "react";
import { api } from "../../lib/api";
import { matchNamedFeatureTarget, resolveNamedSettingsLocation } from "../../lib/settings/feature-targets";
import type { FeatureDecision } from "../../lib/types";

export const HUB_CHANGELOG_FEATURE = "hub_changelog";
export const AUTO_POPUP_SETTING = "hub.changelog_auto_popup";
export const MANUAL_READ_SETTING = "sessions.read_settings";
export type ToggleKey = typeof AUTO_POPUP_SETTING | typeof MANUAL_READ_SETTING;

export type ChangeKind = "feature" | "fix" | "performance" | "improvement";

interface PRReference {
  pr_number?: number;
  pr_url?: string;
}

export interface Change extends PRReference {
  kind: ChangeKind | "";
  title: string;
}

export type TryIt =
  | { action: "toggle"; setting_key: string; settings_path: string; enabled: boolean }
  | { action: "open_settings"; setting_key: string; settings_path: string };

export interface Highlight extends PRReference {
  title: string;
  description: string;
  try_it?: TryIt;
}

export interface Changelog {
  head_sha: string;
  since_sha: string;
  locale: string;
  has_user_facing_changes: boolean;
  summary_status: "cached" | "fallback" | "empty";
  summary_pending: boolean;
  truncated: boolean;
  highlights: Highlight[];
  changes: Change[];
  auto_popup_enabled: boolean;
}

interface Preference {
  auto_popup_enabled: boolean;
}

const preferencePath = "/hub/changelog/settings";
let preference: { enabled: boolean | undefined; saving: boolean } = { enabled: undefined, saving: false };
const listeners = new Set<() => void>();
let revision = 0;
let accepted = 0;

function publish(enabled: boolean | undefined, saving = false) {
  if (preference.enabled === enabled && preference.saving === saving) return;
  preference = { enabled, saving };
  listeners.forEach((listen) => listen());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function autoPopupPreference() {
  return preference;
}

export function useAutoPopupPreference() {
  return useSyncExternalStore(subscribe, autoPopupPreference);
}

function readRevision() {
  return preference.saving ? undefined : ++revision;
}

function acceptPreference(result: Preference, read: number | undefined, signal?: AbortSignal) {
  if (read !== undefined && read >= accepted && !signal?.aborted && typeof result.auto_popup_enabled === "boolean") {
    accepted = read;
    publish(result.auto_popup_enabled);
  }
}

export async function loadAutoPopupPreference(signal: AbortSignal) {
  const read = readRevision();
  if (read === undefined) return;
  const result = await api<Preference>(preferencePath, { signal });
  acceptPreference(result, read, signal);
}

export async function saveAutoPopupPreference(enabled: boolean) {
  if (preference.saving) return false;
  const before = preference.enabled;
  accepted = ++revision;
  publish(enabled, true);
  try {
    const result = await api<Preference>(preferencePath, {
      method: "PUT", json: { auto_popup_enabled: enabled }, timeout: 8_000,
    });
    if (typeof result.auto_popup_enabled !== "boolean") throw new Error("Missing changelog preference");
    publish(result.auto_popup_enabled);
    return result.auto_popup_enabled === enabled;
  } catch (error) {
    publish(before);
    throw error;
  }
}

export async function loadChangelog(
  since: string | undefined, lang: string, signal: AbortSignal, background = false,
): Promise<Changelog> {
  const read = readRevision();
  const result = await api<Changelog>("/hub/changelog", {
    query: since ? { since, lang } : { lang }, signal, lane: background ? "background" : undefined, timeout: 5_000,
  });
  acceptPreference(result, read, signal);
  return result;
}

export function prLink({ pr_url, pr_number }: PRReference): string | undefined {
  if (!Number.isSafeInteger(pr_number) || !pr_url) return;
  const match = /^https:\/\/github\.com\/[a-z0-9][a-z0-9-]*\/[a-z0-9_.-]+\/pull\/([1-9]\d*)$/i.exec(pr_url);
  if (match && Number(match[1]) === pr_number) return pr_url;
}

export function safeToggle(action: TryIt | undefined): ToggleKey | undefined {
  if (action?.action !== "toggle" || typeof action.enabled !== "boolean") return;
  if (action.setting_key === MANUAL_READ_SETTING || action.setting_key === AUTO_POPUP_SETTING) return action.setting_key;
}

const SAFE_SETTINGS_PATH = /^\/settings\/[a-z][a-z-]*#[a-z][a-z0-9-]*$/;

export function settingsPath(action: TryIt | undefined, features?: readonly FeatureDecision[] | null): string | undefined {
  if (action?.action !== "open_settings") return;
  const target = matchNamedFeatureTarget(action.setting_key, action.settings_path);
  if (target) {
    if (action.settings_path !== target.labsPath && !SAFE_SETTINGS_PATH.test(action.settings_path)) return;
    return resolveNamedSettingsLocation(target.target, features).path;
  }
  if (SAFE_SETTINGS_PATH.test(action.settings_path)) {
    return action.settings_path;
  }
}
