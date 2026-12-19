// Owner controls for the named Manager's built-in modules and process restart (#19908).
// Browser visibility preferences live in core/module-switch.ts.
import { t } from "../../i18n";
import { api, ApiError, enc, errorText } from "../api";
import { MANAGER_HEADER } from "../manager-choice";

export type AssistantModuleSwitchState = "enabled" | "disabled";

export interface AssistantModulesView {
  enabled: string[];
  disabled: string[];
  opt_in: string[];
  loaded: string[];
  restart_required: boolean;
}

export interface ManagerRestartResponse {
  ok: boolean;
  manager: string;
  mode?: string;
}

function stringList(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((x): x is string => typeof x === "string") : [];
}

export function normalizeAssistantModulesView(raw: Partial<AssistantModulesView> | null | undefined): AssistantModulesView {
  return {
    enabled: stringList(raw?.enabled),
    disabled: stringList(raw?.disabled),
    opt_in: stringList(raw?.opt_in),
    loaded: stringList(raw?.loaded),
    restart_required: raw?.restart_required === true,
  };
}

/** Whether a module is saved as enabled in the Assistant's module switch view. */
export function isModuleSavedEnabled(view: AssistantModulesView, id: string): boolean {
  if (view.disabled.includes(id)) return false;
  if (view.enabled.includes(id)) return true;
  return view.loaded.includes(id);
}

/** Older Managers without GET/PUT /api/v1/assistant/modules return 404/405/501; fall back cleanly. */
export function isAssistantModulesUnsupported(e: unknown): boolean {
  return e instanceof ApiError && (e.status === 404 || e.status === 405 || e.status === 501);
}

/** Reads the named Manager's built-in module switch state, always sending X-Persona-Manager. */
export async function getAssistantModules(
  manager: string,
  opts: { signal?: AbortSignal; dedupe?: boolean } = {},
): Promise<AssistantModulesView> {
  const raw = await api<Partial<AssistantModulesView>>("/assistant/modules", {
    headers: { [MANAGER_HEADER]: manager },
    signal: opts.signal,
    dedupe: opts.dedupe,
  });
  return normalizeAssistantModulesView(raw);
}

/** Persists one built-in module switch ("enabled" | "disabled") on the named Manager. */
export async function setAssistantModuleState(
  manager: string,
  moduleId: string,
  state: AssistantModuleSwitchState,
  signal?: AbortSignal,
): Promise<AssistantModulesView> {
  const raw = await api<Partial<AssistantModulesView>>("/assistant/modules", {
    method: "PUT",
    headers: { [MANAGER_HEADER]: manager },
    json: { module: moduleId, state },
    signal,
  });
  return normalizeAssistantModulesView(raw);
}

/** Requests a controlled restart of the named Manager through the Hub. */
export function restartManager(manager: string, signal?: AbortSignal): Promise<ManagerRestartResponse> {
  return api<ManagerRestartResponse>(`/managers/${enc(manager)}/restart`, {
    method: "POST",
    signal,
  });
}

/** Maps Manager restart refusals (409/503) to localized, actionable copy. */
export function restartManagerError(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.code === "not_supervised") return t("settings-labs.manager_restart_err_not_supervised");
    if (e.code === "restart_unsupported") return t("settings-labs.manager_restart_err_restart_unsupported");
    if (e.code === "manager_quiesced") return t("settings-labs.manager_restart_err_quiesced");
    if (e.code === "assistant_offline") return t("settings-labs.manager_restart_err_offline");
    if (e.status === 404 && !e.code) return t("settings-labs.manager_restart_err_restart_unsupported");
  }
  return errorText(e);
}
