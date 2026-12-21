// The lazy entry for local share-image export (#26108): the multi-select PickBar, single-message menus and the selection
// toolbars (transcript and side reading panel) all open the dialog through here. It lives in views/, not lib/, because
// it loads the ExportImage view, and lib/ may not import views/ (core/no-panel-imports.lint.test.ts, #26208). The source
// types stay in lib/share-image.ts. Only type imports at top level, so nothing of the dialog is on the first screen
// (FIRST_SCREEN_BUDGET); the dialog and html-to-image load on first use.
import type { ForwardChat, ForwardPick } from "../../../lib/forward";
import type { ShareImageSource, ShareSelectionInput } from "../../../lib/share-image";

/** Lazily loads `ExportImage` and opens the singleton share-image preview dialog. */
export async function openShareImage(source: ShareImageSource): Promise<void> {
  const { mountShareImage } = await import("./ExportImage");
  mountShareImage(source);
}

/** Computes a single message's `without` / `with` picks via `pickQuestions` and opens the share-image dialog. */
export async function openShareMessage(
  chat: ForwardChat,
  pick: ForwardPick,
  options?: { onPickInChat?: () => void },
): Promise<void> {
  const { singleMessagePicks } = await import("../../../lib/pick-export");
  const { without, with: withQuestions } = singleMessagePicks(chat, pick);
  await openShareImage({
    kind: "messages",
    chat,
    without,
    with: withQuestions,
    ...(options?.onPickInChat ? { onPickInChat: options.onPickInChat } : {}),
  });
}

/** Resolves optional message metadata (timestamp and preceding user question) and opens the selection share dialog. */
export async function openShareSelection(chat: ForwardChat, input: ShareSelectionInput): Promise<void> {
  let question = input.question;
  let ts = input.ts;
  if (input.itemId && chat.items.length > 0) {
    if (ts === undefined) {
      ts = chat.items.find((it) => it.id === input.itemId)?.ts;
    }
    if (input.role === "assistant" && !question) {
      const { pickQuestions } = await import("../../../lib/pick-export");
      question = pickQuestions([...chat.items]).get(input.itemId)?.at(-1);
    }
  }
  await openShareImage({
    kind: "selection",
    chat,
    role: input.role,
    speaker: input.speaker,
    ts,
    snapshot: input.snapshot,
    question,
    initialInclude: input.initialInclude,
    ...(input.onPickInChat ? { onPickInChat: input.onPickInChat } : {}),
  });
}
