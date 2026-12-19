import { createContext, useContext, useState, type ReactNode } from "react";
import type { PlanNote } from "../../lib/plan-review";
import type { PermissionContext } from "../../lib/permission-context";
import type { Interaction } from "../../lib/types";

export type QuestionDraft = { version: string; page: number; picks: Record<number, string[]>; custom: Record<number, string> };
export type EditorDraft = { version: string; open: boolean; text: string; planNotes?: readonly PlanNote[]; attempt?: { text: string; id: string }; sending?: boolean };
export type EditorChange = (next?: EditorDraft, expected?: EditorDraft) => void;
export type DecisionEditor = { value: EditorDraft; change: EditorChange };

/** A revised plan or an unavailable clarification must not inherit the earlier editor. */
export function editorVersion(ix: Interaction): string | undefined {
  if (ix.kind === "plan") return `${ix.created_at ?? ""}\0${ix.plan ?? ""}`;
  if (ix.kind === "permission" && ix.can_clarify) return ix.created_at ?? "";
}

/** The one mounted interaction in the assistant's decision pager. Drafts live only in this chat's dock. */
export const DecisionCardContext = createContext<{
  interaction: Interaction;
  task: boolean;
  drafts: Map<string, QuestionDraft>;
  editor?: EditorDraft;
  edit: EditorChange;
  navigation?: ReactNode;
  /** What `navigation` does: the cards list it in their ⋯ (#23278, #23279); `navigation` is the button for a card that
   *  cannot take it (one drawn by a module, or one that cannot be answered here: its ⋯ is off with its answers). */
  viewSource?: () => void;
  /** Where the card stands in the run, "‹ 2 / 5 ›" with its arrows, for the card's header (#23279). */
  position?: ReactNode;
  /** The task the card is for, as its header's source (#23279). */
  source?: string;
  /** The transcript-derived background for a permission card, when the dock has the conversation items. */
  permissionContext?: PermissionContext;
  onCollapse?: () => void;
  skipHint?: string;
} | null>(null);

export function useDecisionEditor(version: string): DecisionEditor {
  const pager = useContext(DecisionCardContext);
  const [local, setLocal] = useState<EditorDraft>();
  const stored = pager ? pager.editor : local;
  return {
    value: stored?.version === version ? stored : { version, open: false, text: "" },
    change: pager?.edit ?? ((next, expected) => setLocal((before) => expected && before !== expected ? before : next)),
  };
}
