import type { Item, Session } from "./types";

export interface AutoClassifierFailure {
  /** Stable identifier of the latest failed item so dismissal resets on a newer failure. */
  id: string;
}

const CLASSIFIER_FAILURE_RE =
  /server-side auto mode classifier gave no verdict|auto mode classifier (?:gave no verdict|is unavailable|failed|timed out|could not)|auto mode (?:cannot|can't) (?:determine the safety|check actions|evaluate)|auto mode could not evaluate/i;

function itemErrorText(item: Item): string {
  return typeof item.text === "string" ? item.text : "";
}

/** Detects when a session running in Auto-review (`auto`) is blocked because the model provider does not support
 *  the auto-mode safety classifier. Clears automatically once the session leaves `auto` mode or a newer tool succeeds. */
export function detectAutoClassifierFailure(session: Session | undefined, items: readonly Item[]): AutoClassifierFailure | null {
  if (!session || session.assistant || session.permission_mode !== "auto") return null;
  if (session.turn_error && CLASSIFIER_FAILURE_RE.test(session.turn_error)) {
    return { id: `turn:${session.turn_error}` };
  }
  for (let i = items.length - 1; i >= 0; i--) {
    const item = items[i];
    if (item.kind === "tool_result" && !item.is_error) {
      // A newer tool call completed normally in auto mode; do not surface an older failure.
      return null;
    }
    const text = itemErrorText(item);
    if (text && CLASSIFIER_FAILURE_RE.test(text)) {
      return { id: item.id || `seq:${item.seq}` };
    }
  }
  return null;
}
