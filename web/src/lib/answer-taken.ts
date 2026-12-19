// What came of an owner's answer the hub took or kept (#25289), read the same way by every view that answers a decision.
// Small and dependency-free so views on the first screen can read it without loading accept-brief.
import { ApiError } from "./api";

/** A refusal by the Agent's computer, nothing typed, of an answer the hub kept (423 or the conversation route's 409 with
 *  `recorded: true`, #25289): not a failed answer. It is recorded, did not reach the Agent, and answering the same round
 *  again sends it, so a client says that instead of the error (`assistant-brief.recorded_refused`). */
export function recordedRefusal(e: unknown): boolean {
  return e instanceof ApiError && e.body?.recorded === true && e.body?.delivered === "none";
}

/** How an answer the hub took stands, from its `delivered` (#25289): "pending" while it is recorded and on its way to
 *  the Agent, "recorded" when no Agent could take it and the supervisor has it, "accepted" once the Agent has it. */
export function answerTaken(delivered: unknown): "accepted" | "recorded" | "pending" {
  return delivered === "pending" ? "pending" : delivered === "none" ? "recorded" : "accepted";
}

/** The answer a blocked round keeps (#25490): recorded, refused by the Agent's computer before anything was typed, and
 *  all the round takes again (#25534); "" for any other ask. Such a round offers Send again, not its options. */
export function blockedChoice(ask: { delivery?: string; chosen?: string } | undefined): string {
  return ask?.delivery === "blocked" ? (ask.chosen?.trim() ?? "") : "";
}
