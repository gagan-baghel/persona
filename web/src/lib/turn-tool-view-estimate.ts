import { readPersonaToolCall } from "./persona-tool-call";
import type { Step } from "./turns";

export const MAX_TURN_TOOL_VIEWS = 8;

/** Counts candidates for a segment's offscreen height. The lazy renderer validates and deduplicates the cards. */
export function estimateTurnToolViews(steps: readonly Step[]): number {
  let count = 0;
  for (const step of steps) {
    if (step.kind === "fold") count += step.item.fold?.tool_views?.length ?? 0;
    if (step.kind === "tool") {
      if (step.result && !step.result.is_error && readPersonaToolCall(step.use).bareName === "notify_user") count++;
      count += step.result?.tool_views?.length ?? 0;
    }
    if (count >= MAX_TURN_TOOL_VIEWS) return MAX_TURN_TOOL_VIEWS;
  }
  return count;
}
