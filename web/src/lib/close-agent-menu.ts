// Close affordances are read when an Agent or pane menu opens.
import { t } from "../i18n";
import type { MenuItem } from "../ui/menu-model";
import { closeOffer } from "./agent-archives";
import { openCloseAgent } from "./close-agent";
import { getSession, getState } from "./store";
import type { Session } from "./types";

/** What a menu row that closes session s does: open "Close…", or, busy where its node has no plain close, stay
 *  disabled saying why. Undefined: there is nothing to close it with (offline, the assistant's). */
export function closeAgentAction(s: Session, features: readonly string[] = getState().features): Pick<MenuItem, "onSelect" | "disabled" | "detail"> | undefined {
  const offer = closeOffer(s, features);
  if (offer === "no") return undefined;
  if (offer === "busy") return { onSelect: () => {}, disabled: true, detail: t("agentmenus.close_busy") };
  return { onSelect: () => openCloseAgent(s) };
}

/** closeAgentAction for the session machine mid lists as sid (a pane's agent); undefined for one this page doesn't list. */
export function closeListedAgent(mid: string, sid: string): Pick<MenuItem, "onSelect" | "disabled" | "detail"> | undefined {
  const s = getSession(mid, sid);
  return s ? closeAgentAction(s) : undefined;
}
