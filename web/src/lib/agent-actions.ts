// What the Agents list's menus do (iOS AgentRowMenu / SpaceMenuItems): pin, mute, hand to Persona. Each change shows at
// once and is put back if the hub refuses it.
import { t } from "../i18n";
import { toast } from "../ui/atoms";
import { agentHandoffText } from "./agent-handoff";
import { isAgentOrigin } from "./agent-filter";
import { isBroadHideAgentIntroducedUnread, isHideAgentIntroducedUnread } from "./agents-display";
import { api, errorText } from "./api";
import { activityOf } from "./format";
import { interruptAgent, type InterruptAck } from "./interrupt-agent";
import { canMarkAgentSeen } from "./seen-outbox";
import { askPersona } from "./outbox";
import { isPinned, isSpacePinned, movedPin, spaceKey, togglePin, toggleSpacePin, toggled, type AgentPins } from "./pins";
import { isMuted, toggleMute } from "./session-actions";
import { getState, refresh, saveMutes, savePins } from "./store";
import type { Session } from "./types";

export { canMarkAgentSeen, interruptAgent, type InterruptAck };

export function canPromoteUnread(s: Session, muted = false): boolean {
  if (muted || activityOf(s) !== "unread" || !isHideAgentIntroducedUnread()) return false;
  if (s.background_unread !== undefined) return s.background_unread === true;
  return isAgentOrigin(s) && isBroadHideAgentIntroducedUnread();
}

export async function promoteUnreadSession(machineId: string, sessionId: string, promoted = true): Promise<void> {
  await api(`/sessions/${encodeURIComponent(machineId)}/${encodeURIComponent(sessionId)}/unread-promote`, {
    method: "POST",
    json: { promoted },
  });
}

export async function keepInUnread(s: Session, notify: (message: string, tone: "ok" | "error") => void = toast): Promise<void> {
  try {
    await promoteUnreadSession(s.machine_id, s.session_id, true);
    await refresh();
    notify(t("agentmenus.kept_in_unread"), "ok");
  } catch (e) {
    notify(t("agentmenus.keep_in_unread_failed", { error: errorText(e) }), "error");
  }
}

async function putPins(next: AgentPins, done: string) {
  try {
    await savePins(next);
    toast(done, "ok");
  } catch (e) {
    toast(t("lib-agent-actions.save_failed", { error: errorText(e) }), "error");
  }
}

export function flipPin(s: Session) {
  const pins = getState().pins;
  return putPins(togglePin(s, pins), isPinned(s, pins) ? t("lib-agent-actions.unpinned") : t("lib-agent-actions.pinned"));
}

/** A pinned Agent dragged next to another in the Pinned group (keys as lib/pins.ts agentKey). The new order shows at
 *  once and goes to the hub, which tells the other browsers; a refusal puts it back and says so. */
export async function movePin(key: string, target: string, after: boolean) {
  const pins = getState().pins;
  const next = movedPin(pins, key, target, after);
  if (next === pins) return;
  try {
    await savePins(next);
  } catch (e) {
    toast(t("lib-agent-actions.save_failed", { error: errorText(e) }), "error");
  }
}

export function flipSpacePin(machineId: string, spaceName: string) {
  const pins = getState().pins;
  return putPins(toggleSpacePin(machineId, spaceName, pins), isSpacePinned(machineId, spaceName, pins) ? t("lib-agent-actions.space_unpinned") : t("lib-agent-actions.space_pinned"));
}

async function putMutes(next: ReturnType<typeof getState>["mutes"], done: string) {
  try {
    await saveMutes(next);
    toast(done, "ok");
  } catch (e) {
    toast(t("lib-agent-actions.save_failed", { error: errorText(e) }), "error");
  }
}

/** One agent's notifications: its own switch sits on top of its space's. */
export function flipMute(s: Session) {
  const next = toggleMute(s, getState().mutes);
  return putMutes(next, isMuted(s, next) ? t("lib-agent-actions.muted") : t("lib-agent-actions.unmuted"));
}

/** A space's notifications (the agents turned back on inside it keep theirs). */
export function flipSpaceMute(machineId: string, spaceName: string) {
  const m = getState().mutes;
  const key = spaceKey(machineId, spaceName);
  return putMutes({ ...m, spaces: toggled(m.spaces, key) }, m.spaces.includes(key) ? t("lib-agent-actions.space_unmuted") : t("lib-agent-actions.space_muted"));
}

/** "Hand to Persona": the agent goes to Persona's main conversation (a new one becomes it when there is none), and the page
 * moves there (the app's askPersona). */
export async function handToPersona(s: Session, machineName?: string) {
  try {
    await askPersona(agentHandoffText(s, machineName));
  } catch (e) {
    toast(t("lib-agent-actions.send_failed", { error: errorText(e) }), "error");
  }
}
