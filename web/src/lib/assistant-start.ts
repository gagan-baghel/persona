// Assistant conversation starts. The wire request and receipt polling are
// loaded when the user sends a first message, after the local feedback.
export const START_OPS_FEATURE = "assistant_start_ops";

export type StartRetry = { current: { signature: string; id: string } | null };

/** An explicit ID opts into a durable start. Older hubs can answer with the session directly. */
export function startConversation(json: unknown, headers?: HeadersInit, opId?: string, retry?: StartRetry) {
  return import("./assistant-turn").then((turn) => turn.startConversation(json, headers, opId, retry));
}

/** A launcher fallback is shown once per note and conversation. */
export function showLauncherNote(conversation: string, note?: string) {
  if (note) void import("./assistant-turn").then((turn) => turn.showLauncherNote(conversation, note));
}
