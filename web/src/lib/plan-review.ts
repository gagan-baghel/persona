import { t } from "../i18n";
import { api } from "./api";
import type { InteractionRecord } from "./delegate";
import { stampedHeaders } from "./manager-choice";
import { timeNs } from "./times";
import type { Interaction } from "./types";

export type PlanNote = { partStart: number; section: number; anchor: string; text: string };

export function planFeedback(notes: readonly PlanNote[], general: string): string {
  const extra = general.trim();
  if (!notes.length) return extra;
  const splitPlan = notes.some(({ partStart }) => partStart > 0);
  return [
    t("chat-interactions.plan_notes", { count: notes.length }),
    ...notes.map(({ section, anchor, text }, index) => `> ${splitPlan ? index + 1 : section}. ${anchor}\n\n${text}`),
    ...(extra ? [`${t("chat-interactions.plan_more_feedback")}\n\n${extra}`] : []),
  ].join("\n\n");
}

export function planLinesText(text: string): string {
  return text.replace(/\r\n?/g, "\n").trimEnd();
}

/** The hub returns the source session's history newest first. The cursor avoids reading later cards. The client still
 * checks scope and position because older hubs can return the unfiltered history for this route. */
export async function loadPreviousPlan(
  { id, machine_id, session_id, manager, created_at }: Pick<Interaction, "id" | "machine_id" | "session_id" | "manager" | "created_at">,
  signal: AbortSignal,
): Promise<string | undefined> {
  const now = timeNs(created_at);
  const query: Record<string, string> = { machine_id, session_id, kind: "plan", limit: "12" };
  if (now !== null && created_at) {
    query.before = created_at;
    query.before_id = id;
  }
  const { interactions } = await api<{ interactions?: InteractionRecord[] }>("/interactions/history", {
    query, signal, headers: stampedHeaders(manager), skipManagerSelection: true,
  });
  const scoped = (interactions ?? []).map((record) => record.interaction).filter((card) => card?.kind === "plan" &&
    card.machine_id === machine_id && card.session_id === session_id && (!card.manager || card.manager === manager));
  const current = scoped.findIndex((card) => card.id === id);
  const previous = scoped.slice(current + 1).find((card) => {
    if (card.id === id || !card.plan?.trim()) return false;
    const at = timeNs(card.created_at);
    if (at === null || now === null) return current >= 0;
    return at < now || at === now && card.id < id;
  });
  return previous?.plan;
}
