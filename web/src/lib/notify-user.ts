import { readPersonaToolCall } from "./persona-tool-call";
import type { Step } from "./turns";

/** The user-facing content of a successful notify_user call, kept separate from its collapsed execution details. */
export interface NotifyUserCard {
  id: string;
  title?: string;
  body: string;
}

function notificationText(input: Record<string, unknown>, ...keys: string[]): string {
  for (const key of keys) {
    const value = input[key];
    if (typeof value === "string" && value.trim()) return value;
  }
  return "";
}

/** Only a paired, non-error receipt proves that the notification call completed. */
export function notifyUserCard(step: Step): Omit<NotifyUserCard, "id"> | undefined {
  if (step.kind !== "tool" || !step.result || step.result.is_error) return undefined;
  const { bareName, input = {} } = readPersonaToolCall(step.use);
  if (bareName !== "notify_user") return undefined;
  const title = notificationText(input, "title").trim();
  // The current schema calls it body; older or adapted runtimes have used message / text for the same content.
  const body = notificationText(input, "body", "message", "text");
  if (!title && !body.trim()) return undefined;
  return { ...(title ? { title } : {}), body };
}

export function notifyUserCards(steps: readonly Step[]): NotifyUserCard[] {
  return steps.flatMap((step) => {
    if (step.kind !== "tool") return [];
    const card = notifyUserCard(step);
    return card ? [{ ...card, id: `notify-user:${step.use.tool_use_id || step.use.id}` }] : [];
  });
}
