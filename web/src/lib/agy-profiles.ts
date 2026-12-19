// Antigravity account profiles on a machine's node (docs/integrations/runtimes.md, server/internal/node/agy_profiles.go).
// Each machine can host multiple isolated AGY accounts; the hub's /api/v1/machines/{mid}/agy-profiles proxies to the node's
// agy.profiles.* RPCs (server/internal/assistantwire/agy_profiles.go). This module owns the REST client the settings UI calls.
import { api, enc } from "./api";

export type AgyPoolMode = "explicit" | "auto_fallback" | "pooled";

export function crossAccount(mode: AgyPoolMode | undefined | null): boolean {
  return mode === "auto_fallback" || mode === "pooled";
}

export interface AgyProfileView {
  id?: string;
  display_name?: string;
  launcher?: string;
  enabled?: boolean;
  signed_in?: boolean;
  duplicate_of?: string;
  active_sessions?: number;
  isolation_mode?: string;
  pool_mode?: AgyPoolMode;
  login_command?: string;
  headless_login_command?: string;
  gemini_5h?: number;
  claude_gpt_5h?: number;
}

export interface AgyProfilesResponse {
  profiles: AgyProfileView[];
  pool_mode?: AgyPoolMode;
}

export interface AgyProfileChange {
  id?: string;
  display_name?: string | null;
  enabled?: boolean;
  pool_mode?: AgyPoolMode;
  confirm_non_isolated?: boolean;
}

export interface AgyProfileAddInput {
  id: string;
  display_name?: string;
}

export const AGY_PROFILE_ID_RE = /^[a-z0-9][a-z0-9_-]{0,31}$/;

export function isValidAgyProfileID(id: string): boolean {
  return AGY_PROFILE_ID_RE.test(id) && id !== "default" && id !== "native";
}

export function isValidAgyProfileName(name: string): boolean {
  return name.length <= 128 && !/[@\r\n\t\x00]/.test(name);
}

// ── REST client ──

export async function loadAgyProfiles(mid: string, signal?: AbortSignal): Promise<AgyProfilesResponse> {
  return api<AgyProfilesResponse>(`/machines/${enc(mid)}/agy-profiles`, { signal });
}

export async function addAgyProfile(mid: string, input: AgyProfileAddInput): Promise<AgyProfilesResponse> {
  return api<AgyProfilesResponse>(`/machines/${enc(mid)}/agy-profiles`, { method: "POST", json: input });
}

export async function patchAgyProfile(mid: string, change: AgyProfileChange): Promise<AgyProfilesResponse> {
  return api<AgyProfilesResponse>(`/machines/${enc(mid)}/agy-profiles`, { method: "PATCH", json: change });
}

export async function deleteAgyProfile(mid: string, id: string): Promise<AgyProfilesResponse> {
  return api<AgyProfilesResponse>(`/machines/${enc(mid)}/agy-profiles?id=${enc(id)}`, { method: "DELETE" });
}
