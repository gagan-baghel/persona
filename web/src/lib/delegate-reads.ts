// What the store and the attention signals read about a delegated question on every first screen: whether the
// assistant is still deciding on it, and its answers as sent on the wire. Their own file because the rest of
// delegate.ts (the context lines, the answer-again form and its requests) loads with views/chat/Delegated.tsx.
import type { Interaction } from "./types";

/** The assistant is still deciding whether it may answer this question for the user: nothing was pushed yet, and an
 *  answer given here wins. Only questions are ever delegated. */
export function isDelegating(ix: Interaction): boolean {
  return ix.kind === "question" && ix.delegating === true;
}

/** A question's answers as sent on the wire: only the text ones. */
export function answersIn(v: unknown): Record<string, string> {
  if (!v || typeof v !== "object" || Array.isArray(v)) return {};
  return Object.fromEntries(Object.entries(v as Record<string, unknown>).filter((e): e is [string, string] => typeof e[1] === "string"));
}
