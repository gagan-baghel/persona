import { isObject } from "./extension-ui-read";
import { sameManager } from "./manager-choice";
import { decisionDismissed, reviewState } from "./supervision";
import { byTime } from "./times";
import { isCancelled, openAsk, type Todo } from "./todos";
import type { Interaction } from "./types";

/** Resolve evidence through the hub's projected ask ID, within the to-do's manager. */
export function linkedDecisionEvidence(todo: Todo, interactions: readonly Interaction[]) {
  return (todo.view?.asks ?? []).flatMap((ask) => {
    if (!ask.interaction) return [];
    const interaction = interactions.find((ix) => ix.kind === "question" && ix.id === ask.interaction && sameManager(ix.manager, todo.manager));
    const raw = interaction?.context_view;
    if (!isObject(raw) || typeof raw.fallback !== "string" || !raw.fallback.trim()) return [];
    return [{ id: ask.id, label: ask.text || interaction?.questions?.[0]?.question, raw }];
  });
}

/** Open cross-direction to-do decisions waiting on the owner (`needs_user` / decide / cannot), longest waiting first. */
export function homeNeedsYouDecisions(todos: readonly Todo[], interactions: readonly Interaction[] = []): Todo[] {
  return todos
    .filter((t) => {
      if (t.done_at || isCancelled(t) || decisionDismissed(t)) return false;
      const a = openAsk(t);
      const ok = reviewState(t) === "needs_user" || a?.outcome === "decide" || a?.outcome === "cannot";
      const v = t.view;
      if (!v) return ok;
      if (v.section !== "needs_you") return false;
      if (v.reason === "agent_asks") return linkedDecisionEvidence(t, interactions).length > 0;
      return ok || v.reason === "owner_decides";
    })
    .sort((a, b) => byTime(decisionSinceAt(a), decisionSinceAt(b)) || a.id.localeCompare(b.id));
}

/**
 * Conservative decision freshness for the Overview read model. The lifecycle source is the same server
 * projection the digest uses (lifecycle_state/expires_at); these rules only decide which visual group a
 * still-open decision belongs to. They never close, dismiss or re-title a row.
 *
 * `last_reviewed_at` is deliberately NOT read here: the lifecycle sweep stamps it on every claim/renewal of
 * ordinary unchanged work (server stale_todo.go, lifecycle/loop.go), so it is bookkeeping, not evidence that a
 * decision is still current. `needs_recheck` is likewise not a demotion: the sweep sets it on every unanswered ask
 * after its first ~24h review, and the digest scores it up, so such asks stay in the urgent group.
 */
export const DECISION_REVALIDATE_AGE_MS = 14 * 24 * 60 * 60 * 1000;

/** Explicit server verdicts that the decision's premise is gone (the ask expired, or its recipient is invalid). */
const REVALIDATE_LIFECYCLE_STATES = new Set(["expired", "recipient_invalid"]);

export type DecisionRevalidationReason = "lifecycle_state" | "source_expired" | "aged";
export type DecisionFreshnessGroup = "current" | "recheck";

export interface DecisionFreshness {
  group: DecisionFreshnessGroup;
  reasons: DecisionRevalidationReason[];
}

function parseClock(value: string | null | undefined): number | undefined {
  if (!value) return undefined;
  const ms = Date.parse(value);
  return Number.isFinite(ms) ? ms : undefined;
}

/** When the owner decision began waiting: the ask round, the latest supervision review, then row clocks. */
export function decisionSinceAt(todo: Todo): string | undefined {
  return openAsk(todo)?.asked_at || todo.supervision?.reviews?.at(-1)?.at || todo.updated_at || todo.created_at;
}

/** The same waiting start as epoch milliseconds, or undefined when no clock parses. */
export function decisionWaitingSince(todo: Todo): number | undefined {
  return parseClock(decisionSinceAt(todo));
}

/**
 * Classify one already-selected decision. Every signal is conservative: a row moves to the revalidation group
 * only on an explicit terminal server state (expired/recipient_invalid), a past source expiry, or the owner
 * decision having waited at least DECISION_REVALIDATE_AGE_MS. No lifecycle bookkeeping clock can bypass the age rule.
 */
export function decisionFreshness(todo: Todo, now: number = Date.now()): DecisionFreshness {
  const reasons: DecisionRevalidationReason[] = [];
  const state = (todo.lifecycle_state ?? "").trim().toLowerCase();
  if (REVALIDATE_LIFECYCLE_STATES.has(state)) reasons.push("lifecycle_state");

  const expiresAt = parseClock(todo.expires_at);
  if (expiresAt !== undefined && expiresAt <= now) reasons.push("source_expired");

  const since = decisionWaitingSince(todo);
  if (since !== undefined && now - since >= DECISION_REVALIDATE_AGE_MS) reasons.push("aged");

  return { group: reasons.length > 0 ? "recheck" : "current", reasons };
}

export interface DecisionPartition {
  /** Urgent decisions with a fresh server signal; the headline "needs you" count uses these. */
  current: Todo[];
  /** Stale/expired-source/no-fresh-evidence decisions kept accessible in the lower revalidation group. */
  recheck: Todo[];
  /** Stable reason codes per recheck id, for tests and future per-row hints. */
  recheckReasons: Record<string, DecisionRevalidationReason[]>;
}

/** Partition an already-ordered decision list while preserving its order inside each group. */
export function partitionDecisionTodos(todos: readonly Todo[], now: number = Date.now()): DecisionPartition {
  const out: DecisionPartition = { current: [], recheck: [], recheckReasons: {} };
  for (const todo of todos) {
    const freshness = decisionFreshness(todo, now);
    if (freshness.group === "recheck") {
      out.recheck.push(todo);
      out.recheckReasons[todo.id] = freshness.reasons;
    } else {
      out.current.push(todo);
    }
  }
  return out;
}
