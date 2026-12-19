// Typed client for the opt-in setup routes:
// A1 onboard presets, A5 capability readiness matrix, A6 cross-device resumable onboarding.
import { api, ApiError, credentialOwner, getToken } from "../../lib/api";
import { deviceId } from "../../lib/device-id";
import { MANAGER_HEADER } from "../../lib/manager-choice";

export const PRESET_IDS = ["daily", "development", "multi_machine", "read_only"] as const;
export type OnboardPresetId = (typeof PRESET_IDS)[number];
export const PRESET_KEYS = [
  "assistant.readonly_mode",
  "assistant.task_workspace_preference",
  "assistant.auto_supervision_mode",
  "assistant.autopull_idle_directions",
] as const;
export type OnboardPresetKey = (typeof PRESET_KEYS)[number];
export type OnboardPresetValue = { kind: "text"; text: string; boolean?: false } | { kind: "boolean"; boolean?: boolean; text?: "" };
export interface OnboardPresetSetting { key: OnboardPresetKey; value: OnboardPresetValue }
export interface OnboardPreset { id: OnboardPresetId; settings: OnboardPresetSetting[] }
export interface OnboardPresetCatalog { presets: OnboardPreset[] }
export interface OnboardPresetRequest { preset: OnboardPresetId; changes?: OnboardPresetSetting[] }
export interface OnboardPresetDiff { key: OnboardPresetKey; before?: OnboardPresetValue; after: OnboardPresetValue }
export interface OnboardPresetPreview { preset: OnboardPreset; changes: OnboardPresetDiff[] }
export interface OnboardPresetApplyResponse { preview: OnboardPresetPreview; applied: boolean }

export type CapabilityMatrixState = "ok" | "degraded" | "blocked";
export type CapabilityMatrixId = "model" | "launcher" | "hub" | "push" | "channel";
export type CapabilityMatrixReason = "no_model" | "no_launcher" | "hub_offline" | "push_disabled" | "no_channel";
export type CapabilityMatrixAction = "configure_model" | "install_launcher" | "reconnect_hub" | "enable_push" | "connect_channel";
export interface CapabilityMatrixEntry {
  id: CapabilityMatrixId; state: CapabilityMatrixState; code?: CapabilityMatrixReason; next?: CapabilityMatrixAction; queued?: boolean;
}
export interface CapabilityMatrix { version: number; state: CapabilityMatrixState; capabilities: CapabilityMatrixEntry[] }

export const ONBOARDING_STEP_IDS = ["computer", "claude", "model", "first_message"] as const;
export type OnboardingStepId = (typeof ONBOARDING_STEP_IDS)[number];
export type OnboardingStepStatus = "pending" | "completed" | "skipped";
export type OnboardingStatus = "not_started" | "in_progress" | "complete";
export type OnboardingAction = "start" | "complete" | "skip";
export interface OnboardingStep { id: OnboardingStepId; status: OnboardingStepStatus; updated_at?: string }
export interface OnboardingReceipt { id: string; device_id: string; action: OnboardingAction; step_id?: OnboardingStepId; created_at: string }
export interface OnboardingState {
  version: number; enabled: boolean; owner_id: string; status: OnboardingStatus; next_step_id?: OnboardingStepId;
  steps: OnboardingStep[]; receipts: OnboardingReceipt[]; started_at?: string; updated_at?: string; completed_at?: string;
}
export interface OnboardingReply { state: OnboardingState; receipt?: OnboardingReceipt; duplicate: boolean }
export interface SetupScope { manager: string; owner: string; token: string }
export type SetupErrorKind = "forbidden" | "unsupported" | "unavailable" | "conflict" | "error";

const PRESET_ID_SET = new Set<string>(PRESET_IDS);
const PRESET_KEY_SET = new Set<string>(PRESET_KEYS);
const MATRIX_STATES = new Set<string>(["ok", "degraded", "blocked"]);
const MATRIX_IDS = new Set<string>(["model", "launcher", "hub", "push", "channel"]);
const STEP_IDS = new Set<string>(ONBOARDING_STEP_IDS);
const STEP_STATUSES = new Set<string>(["pending", "completed", "skipped"]);
const ONBOARDING_STATUSES = new Set<string>(["not_started", "in_progress", "complete"]);
let receiptSeq = 0;

export const captureSetupScope = (manager: string): SetupScope => ({ manager, owner: credentialOwner(), token: getToken() });
export const isSetupScopeCurrent = (scope: SetupScope, currentManager: string): boolean =>
  currentManager === scope.manager && credentialOwner() === scope.owner && getToken() === scope.token;
export const presetBooleanValue = (value: OnboardPresetValue): boolean => value.kind === "boolean" && value.boolean === true;

export function makeOnboardingReceiptId(action: OnboardingAction, stepId?: OnboardingStepId): string {
  const rand = typeof crypto !== "undefined" && typeof crypto.randomUUID === "function"
    ? crypto.randomUUID() : `${Date.now().toString(36)}-${++receiptSeq}`;
  return (stepId ? `rcpt-${action}-${stepId}-${rand}` : `rcpt-${action}-${rand}`).slice(0, 128);
}

export function classifySetupError(err: unknown): SetupErrorKind {
  if (!(err instanceof ApiError)) return "error";
  if (err.status === 403) return "forbidden";
  if (err.status === 404) return "unsupported";
  if (err.status === 503) return "unavailable";
  return err.status === 409 ? "conflict" : "error";
}

const isObj = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const isPresetValue = (v: unknown): v is OnboardPresetValue =>
  isObj(v) && ((v.kind === "text" && typeof v.text === "string" && v.text.length > 0) ||
    (v.kind === "boolean" && (v.boolean === undefined || typeof v.boolean === "boolean")));
const isPreset = (v: unknown): v is OnboardPreset =>
  isObj(v) && typeof v.id === "string" && PRESET_ID_SET.has(v.id) && Array.isArray(v.settings) &&
  v.settings.every((s) => isObj(s) && typeof s.key === "string" && PRESET_KEY_SET.has(s.key) && isPresetValue(s.value));
const isPresetCatalog = (v: unknown): v is OnboardPresetCatalog =>
  isObj(v) && Array.isArray(v.presets) && v.presets.length > 0 && v.presets.every(isPreset);
const isPresetPreview = (v: unknown): v is OnboardPresetPreview =>
  isObj(v) && isPreset(v.preset) && Array.isArray(v.changes) &&
  v.changes.every((c) => isObj(c) && typeof c.key === "string" && PRESET_KEY_SET.has(c.key) &&
    (c.before === undefined || isPresetValue(c.before)) && isPresetValue(c.after));
const isPresetApplyResponse = (v: unknown): v is OnboardPresetApplyResponse =>
  isObj(v) && typeof v.applied === "boolean" && isPresetPreview(v.preview);
const isCapabilityMatrix = (v: unknown): v is CapabilityMatrix =>
  isObj(v) && typeof v.version === "number" && typeof v.state === "string" && MATRIX_STATES.has(v.state) &&
  Array.isArray(v.capabilities) && v.capabilities.length > 0 &&
  v.capabilities.every((r) => isObj(r) && typeof r.id === "string" && MATRIX_IDS.has(r.id) &&
    typeof r.state === "string" && MATRIX_STATES.has(r.state));
const isOnboardingReply = (v: unknown): v is OnboardingReply =>
  isObj(v) && isObj(v.state) && typeof v.state.enabled === "boolean" &&
  typeof v.state.status === "string" && ONBOARDING_STATUSES.has(v.state.status) && Array.isArray(v.state.steps) &&
  v.state.steps.every((s) => isObj(s) && typeof s.id === "string" && STEP_IDS.has(s.id) &&
    typeof s.status === "string" && STEP_STATUSES.has(s.status));

function scopedCall<T>(scope: SetupScope, path: string, opts: { method?: "GET" | "POST"; json?: unknown; signal?: AbortSignal } = {}): Promise<T> {
  return api<T>(path, {
    method: opts.method ?? "GET",
    json: opts.json,
    signal: opts.signal,
    dedupe: false,
    headers: { [MANAGER_HEADER]: scope.manager },
    token: scope.token,
    tokenOwner: scope.owner,
    skipManagerSelection: true,
    isAuthContextCurrent: () => credentialOwner() === scope.owner && getToken() === scope.token,
  });
}

export async function fetchOnboardPresets(scope: SetupScope, signal?: AbortSignal): Promise<OnboardPresetCatalog | null> {
  const res = await scopedCall<unknown>(scope, "/assistant/onboard-presets", { signal });
  return isPresetCatalog(res) ? res : null;
}
export async function previewOnboardPreset(scope: SetupScope, req: OnboardPresetRequest, signal?: AbortSignal): Promise<OnboardPresetPreview> {
  const res = await scopedCall<unknown>(scope, "/assistant/onboard-presets/preview", { method: "POST", json: req, signal });
  if (!isPresetPreview(res)) throw new Error("invalid preset preview response");
  return res;
}
export async function applyOnboardPreset(scope: SetupScope, req: OnboardPresetRequest, signal?: AbortSignal): Promise<OnboardPresetApplyResponse> {
  const res = await scopedCall<unknown>(scope, "/assistant/onboard-presets/apply", { method: "POST", json: req, signal });
  if (!isPresetApplyResponse(res)) throw new Error("invalid preset apply response");
  return res;
}
export async function fetchCapabilityMatrix(scope: SetupScope, signal?: AbortSignal): Promise<CapabilityMatrix | null> {
  const res = await scopedCall<unknown>(scope, "/assistant/capability-matrix", { signal });
  return isCapabilityMatrix(res) ? res : null;
}
export async function fetchOnboarding(scope: SetupScope, signal?: AbortSignal): Promise<OnboardingReply | null> {
  const res = await scopedCall<unknown>(scope, "/assistant/onboarding", { signal });
  return isOnboardingReply(res) ? res : null;
}
export async function startOnboarding(scope: SetupScope, receiptId: string, signal?: AbortSignal): Promise<OnboardingReply> {
  const res = await scopedCall<unknown>(scope, "/assistant/onboarding/start", {
    method: "POST", json: { device_id: deviceId().id, receipt_id: receiptId }, signal,
  });
  if (!isOnboardingReply(res)) throw new Error("invalid onboarding reply");
  return res;
}
export async function settleOnboardingStep(
  scope: SetupScope, action: "complete" | "skip", stepId: OnboardingStepId, receiptId: string, signal?: AbortSignal,
): Promise<OnboardingReply> {
  const res = await scopedCall<unknown>(scope, `/assistant/onboarding/${action}`, {
    method: "POST", json: { device_id: deviceId().id, receipt_id: receiptId, step_id: stepId }, signal,
  });
  if (!isOnboardingReply(res)) throw new Error("invalid onboarding reply");
  return res;
}
