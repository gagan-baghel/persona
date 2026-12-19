// The assistant answering agents' questions first (docs/assistant/assistant.md "Assistant answers questions first";
// docs/protocol/protocol.md `interaction`, `interaction_resolved`, `interaction_reanswered`, POST …/reanswer): a question
// card it is still looking at (`delegating`), the context it filled in when it left a question to the user
// (`delegate`), and the questions it answered, which the user may answer again. The pure parts and the two requests;
// the views are views/chat/Delegated.tsx.
import { t } from "../i18n";
import { api, ApiError, enc, errorText } from "./api";
import type { Resolution } from "./answered";
import { itemHeaders } from "./manager-choice";
import type { Interaction, Question } from "./types";
import { timeMs } from "./times";
import { answersIn } from "./delegate-reads";
import { labelsOf, PICKS_SEP } from "./delegate-lines";

export { answersIn, isDelegating } from "./delegate-reads";
export { delegateLines, recommendedLabels, type DelegateLine } from "./delegate-lines";

/** The "Change answer" form's starting point: the answers given so far picked where they are options, typed out where not. */
export function initialPicks(questions: Question[], answers: Record<string, string>): { picked: Record<number, string[]>; custom: Record<number, string> } {
  const picked: Record<number, string[]> = {};
  const custom: Record<number, string> = {};
  questions.forEach((q, i) => {
    const a = (answers[q.question] ?? "").trim();
    const labels = labelsOf(q, a);
    picked[i] = labels ?? [];
    if (!labels && a) custom[i] = a;
  });
  return { picked, custom };
}

/** The form's answers, by question text, as a card sends them: the typed answer, else the picks joined by ", ". */
export function formAnswers(questions: Question[], picked: Record<number, string[]>, custom: Record<number, string>): Record<string, string> {
  const out: Record<string, string> = {};
  questions.forEach((q, i) => {
    out[q.question] = custom[i]?.trim() || (picked[i] ?? []).join(PICKS_SEP);
  });
  return out;
}

/** Whether two answers to `q` say the same: the same words, or a multi-select's same options picked in any order (an
 *  answer in words of its own is compared as written). */
export function sameAnswer(q: Question | undefined, a: string, b: string): boolean {
  if (a.trim() === b.trim()) return true;
  if (!q?.multi_select) return false;
  const x = labelsOf(q, a), y = labelsOf(q, b);
  return Boolean(x?.length && y?.length) && [...x!].sort().join("\n") === [...y!].sort().join("\n");
}

/** The answers in `after` that say something other than `before`: only those go to the agent (an unchanged one would
 *  only repeat what it already went on with). */
export function changedAnswers(before: Record<string, string>, after: Record<string, string>, questions: Question[] = []): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [q, a] of Object.entries(after)) {
    const now = a.trim();
    if (now && !sameAnswer(questions.find((x) => x.question === q), now, (before[q] ?? "").trim())) out[q] = now;
  }
  return out;
}

export function reanswerChanged(before: Record<string, string>, after: Record<string, string>, questions: Question[] = []): boolean {
  return Object.keys(changedAnswers(before, after, questions)).length > 0;
}

/** A question the assistant answered for the user: what it answered and why, and when. */
export interface DelegatedAnswer {
  ix: Interaction;
  answers: Record<string, string>;
  reason: string;
  /** When it was answered (ms). */
  at: number;
}

/** What the user changed a delegated answer to (interaction_reanswered, or this page's own POST …/reanswer). */
export interface Reanswer {
  answers: Record<string, string>;
  at: number;
}

/** What the answers are now: the assistant's, with what the user changed since. */
export function latestAnswers(d: Pick<DelegatedAnswer, "answers">, re?: Reanswer): Record<string, string> {
  return { ...d.answers, ...re?.answers };
}

/** A row of GET /interactions/history. */
export interface InteractionRecord {
  interaction: Interaction;
  status: string;
  resolution?: Resolution | null;
  resolved_at?: string;
}

/** The questions the history says the assistant answered, newest first. */
export function delegatedHistory(records: InteractionRecord[]): DelegatedAnswer[] {
  return records
    .filter((r) => r.status === "resolved" && r.interaction?.kind === "question" && r.resolution?.answered_by === "assistant")
    .map((r) => ({
      ix: r.interaction,
      answers: answersIn(r.resolution?.answers),
      reason: typeof r.resolution?.reason === "string" ? r.resolution.reason : "",
      at: timeMs(r.resolved_at),
    }))
    .sort((a, b) => b.at - a.at);
}

// The hub's most: its limit counts every card of the session, permissions too, before only the assistant's answers are kept.
const HISTORY_LIMIT = 500;

/** The questions the assistant answered in one agent's session (`manager`: the session's, when not the default). */
export async function loadDelegated(mid: string, sid: string, manager?: string): Promise<DelegatedAnswer[]> {
  const headers = itemHeaders(manager);
  const r = await api<{ interactions?: InteractionRecord[] }>(`/interactions/history?machine_id=${enc(mid)}&session_id=${enc(sid)}&limit=${HISTORY_LIMIT}`, headers ? { headers } : {});
  return delegatedHistory(r.interactions ?? []);
}

export type ReanswerResult = { ok: true } | { ok: false; error: string };

/** "Change answer": the user's answers go to the agent as a message (POST …/reanswer); why not, as a sentence. */
export async function reanswer(id: string, answers: Record<string, string>, manager?: string): Promise<ReanswerResult> {
  const headers = itemHeaders(manager);
  try {
    await api(`/interactions/${enc(id)}/reanswer`, { method: "POST", json: { answers }, ...(headers ? { headers } : {}) });
    return { ok: true };
  } catch (e) {
    return { ok: false, error: reanswerError(e) };
  }
}

/** Why a change of answer did not go, by the hub's status (docs/protocol/protocol.md POST …/reanswer); a hub without the
 *  route answers a bare 404. */
export function reanswerError(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 403) return t("chat-delegate.error_answer_only");
    if (e.status === 409) return t("chat-delegate.error_not_delegated");
    if (e.status === 400) return t("chat-delegate.error_no_answer");
    if (e.status === 502) return t("chat-delegate.error_not_sent", { error: e.message });
    if (e.status === 503 && e.code === "assistant_offline") return t("chat-delegate.error_assistant_offline");
    if (e.status === 404 && !e.code) return t("chat-delegate.error_unsupported");
  }
  return t("chat-delegate.error_failed", { error: errorText(e) });
}
