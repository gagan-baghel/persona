import type { Interaction } from "./types";

export function isConversationReplyCard(
  ix: Pick<Interaction, "kind" | "tool_name" | "tool_use_id" | "folded_as" | "folded_side" | "questions">,
): boolean {
  return ix.kind === "question" &&
    ix.tool_name === "persona_triage" &&
    !ix.tool_use_id &&
    !ix.folded_as &&
    !ix.folded_side &&
    Boolean(ix.questions?.length) &&
    (ix.questions?.[0]?.options?.length ?? 0) === 0;
}
