// Switch all models (docs/assistant/model-config.md "Switch all models"): preview, apply and undo through the
// selected Manager. The hub decides every change; this file only calls it and words what it said.
import { t } from "../i18n";
import { api } from "./api";
import { MANAGER_HEADER } from "./manager-choice";
import type { ModelConfigurationBody } from "./model-config";
import type {
  ModelConversationPicks,
  ModelDirectionLead,
  ModelDirectionPin,
  ModelDirectionPinRequest,
  ModelDirectionPins,
  ModelSwitchAllRequest,
  ModelSwitchAllResult,
  ModelSwitchSources,
} from "./model-switch-all-wire";

const managerHeaders = (manager?: string) => (manager ? { [MANAGER_HEADER]: manager } : undefined);

/** The catalog offers Switch all models only when the Manager and the Hub both support it. */
export function canSwitchAll(catalog: ModelConfigurationBody | null | undefined): boolean {
  return catalog?.switch_all === true;
}

export const modelSwitchSources = (manager?: string) =>
  api<ModelSwitchSources>("/model-config/switch-sources", { headers: managerHeaders(manager) });

export function switchAllModels(request: ModelSwitchAllRequest, manager?: string): Promise<ModelSwitchAllResult> {
  return api<ModelSwitchAllResult>("/model-config/switch-all", { method: "POST", json: request, headers: managerHeaders(manager) });
}

/** The direction pins and, from a server that lists them, every direction lead (docs/assistant/model-config.md
 *  "Direction pins"). */
export const directionPins = (manager?: string) =>
  api<ModelDirectionPins>("/model-config/direction-pins", { headers: managerHeaders(manager) });

/** Pins direction lead `direction` (a launcher provider, an optional model and effort) for itself and its Agents. */
export const putDirectionPin = (direction: string, pin: ModelDirectionPinRequest, manager?: string) =>
  api<ModelDirectionPin>(`/model-config/direction-pins/${encodeURIComponent(direction)}`, { method: "PUT", json: pin, headers: managerHeaders(manager) });

/** Returns direction lead `direction` to the defaults. */
export const deleteDirectionPin = (direction: string, manager?: string) =>
  api<{ removed: boolean }>(`/model-config/direction-pins/${encodeURIComponent(direction)}`, { method: "DELETE", headers: managerHeaders(manager) });

/** The conversations with a model of their own (each says whether it is pinned) and the scheduled tasks with theirs. */
export const conversationPicks = (manager?: string) =>
  api<ModelConversationPicks>("/model-config/conversation-picks", { headers: managerHeaders(manager) });

/** Display name of a direction lead: the hub's title when non-blank, else the 8-char short session id. */
export function directionLeadTitle(lead: Pick<ModelDirectionLead, "direction_id" | "title">): string {
  const title = lead.title?.trim();
  if (title) return title;
  return lead.direction_id.length > 8 ? lead.direction_id.slice(0, 8) : lead.direction_id;
}

/** How many pinned directions and pinned conversations (not leads) a switch will leave alone. The hub skips a direction
 *  pin only while its conversation still leads (a former lead's pin is kept but not applied), so with the server's
 *  `leads` list only current leads' pins count; an older server without `leads` counts every pin, as before. */
export function pinnedCounts(pins: ModelDirectionPins | null, picks: ModelConversationPicks | null): { directions: number; conversations: number } {
  const current = pins?.leads ? new Set(pins.leads.map((l) => l.direction_id)) : null;
  const leads = new Set((pins?.pins ?? []).map((p) => p.direction_id).filter((id) => !current || current.has(id)));
  const conversations = (picks?.conversations ?? []).filter((c) => c.pinned && !leads.has(c.session_id)).length;
  return { directions: leads.size, conversations };
}

/**
 * assistant.follow_defaults_across_agents (docs/assistant/model-config.md "Handing off to another kind of agent") and
 * whether it can take effect: a handoff is a conversation segment switch, so it also needs conversation segments on.
 */
export interface FollowAcrossAgents {
  on: boolean;
  segments: boolean;
}

interface AssistantFollowAcross {
  manager?: string;
  follow_defaults_across_agents?: boolean;
}

async function segmentsOn(manager?: string): Promise<boolean> {
  // An unreadable answer says nothing about segments: no warning rather than a wrong one.
  return api<{ enabled?: boolean }>("/assistant/segments", { headers: managerHeaders(manager) }).then((r) => r.enabled !== false, () => true);
}

/** The setting as the server has it; null from a server without it (the card then shows no switch). */
export async function followAcrossAgents(manager?: string): Promise<FollowAcrossAgents | null> {
  const [info, segments] = await Promise.all([api<AssistantFollowAcross>("/assistant", { headers: managerHeaders(manager) }), segmentsOn(manager)]);
  return typeof info.follow_defaults_across_agents === "boolean" ? { on: info.follow_defaults_across_agents, segments } : null;
}

/** Saves the setting; refuses an answer that did not take it (another assistant, an older server). */
export async function setFollowAcrossAgents(on: boolean, manager?: string): Promise<FollowAcrossAgents> {
  const saved = await api<AssistantFollowAcross>("/assistant", { method: "PUT", json: { follow_defaults_across_agents: on }, headers: managerHeaders(manager) });
  if ((manager && saved.manager && saved.manager !== manager) || saved.follow_defaults_across_agents !== on) {
    throw new Error(t("settings-assistantsettings.save_failed", { error: "" }));
  }
  return { on, segments: await segmentsOn(manager) };
}
