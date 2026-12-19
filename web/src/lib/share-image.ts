// What a local share-image export draws (#26108): the source types every entry hands the dialog. The entries that open
// it (openShareImage, openShareMessage, openShareSelection) are views/shell/chat/share-image.ts, since they load the ExportImage
// view and lib/ may not import views/ (core/no-panel-imports.lint.test.ts, #26208). A new kind of source adds its type
// here and its entry there.
import type { ForwardChat, ForwardPick } from "./forward";
import type { SelectionSnapshot } from "./selection-snapshot";

/** Messages-based share source: single-message quick share or multi-select Picking. */
export interface ShareImageMessagesSource {
  kind: "messages";
  chat: ForwardChat;
  without: ForwardPick[];
  with: ForwardPick[];
  /** Initial state for "Include questions" (defaults to true when omitted). */
  initialInclude?: boolean;
  /** Optional sync hook (used by Picking to mirror toggle changes back to MessagePick). Return false to cancel. */
  onIncludeChange?: (on: boolean) => boolean | void;
  /** Closes the studio and enters (or returns to) multi-select Picking in the owning chat transcript. */
  onPickInChat?: () => void;
}

/** Selection-based share source: normalized rich-DOM excerpt from a chat message or side reading panel. */
export interface ShareImageSelectionSource {
  kind: "selection";
  chat: ForwardChat;
  role: "user" | "assistant";
  speaker?: string;
  /** Message timestamp (ISO string or epoch ms) shown in the optional heading. */
  ts?: string | number;
  snapshot: SelectionSnapshot;
  /** Optional preceding user question for assistant selections (enables "Include questions"). */
  question?: ForwardPick;
  /** Initial state for "Include questions" (defaults to false for partial excerpts). */
  initialInclude?: boolean;
  /** Closes the studio and enters multi-select Picking in the owning chat transcript. */
  onPickInChat?: () => void;
}

/** Discriminated union for all local share-image sources. */
export type ShareImageSource = ShareImageMessagesSource | ShareImageSelectionSource;

export interface ShareSelectionInput {
  role: "user" | "assistant";
  itemId?: string;
  speaker?: string;
  ts?: string | number;
  snapshot: SelectionSnapshot;
  question?: ForwardPick;
  initialInclude?: boolean;
  onPickInChat?: () => void;
}
