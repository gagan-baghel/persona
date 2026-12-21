// The note a conversation topic needs before it is marked resolved (#21118): the topics bar (ConversationTopicsBar.tsx)
// opens it from a row's Resolve when the topic has no conclusion yet, since the hub refuses a resolved topic with an
// empty resolution. A chunk of its own, loaded on the first open (LazyOverlay.tsx lazyDialog): only a click shows it, so
// its words stay out of the main conversation's early catalog. The bar keeps the topic, the note and the request.
import { t } from "../../i18n";
import { Button, Dialog } from "../../ui/atoms";

export interface ConversationTopicsResolveDialogProps {
  open: boolean;
  onClose: () => void;
  /** The topic being resolved, shown above the note. */
  topicTitle?: string;
  note: string;
  onNoteChange: (note: string) => void;
  /** The resolve request is on its way. */
  busy: boolean;
  onConfirm: () => void;
}

export default function ConversationTopicsResolveDialog({ open, onClose, topicTitle, note, onNoteChange, busy, onConfirm }: ConversationTopicsResolveDialogProps) {
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t("conversation-topics.resolve_dialog_title")}
      width={460}
      footer={
        <>
          <Button size="sm" tone="quiet" onClick={onClose} testId="topics-resolve-cancel">
            {t("conversation-topics.add_cancel")}
          </Button>
          <Button size="sm" tone="primary" busy={busy} disabled={!note.trim()} onClick={onConfirm} testId="topics-resolve-confirm">
            {t("conversation-topics.action_resolve")}
          </Button>
        </>
      }
    >
      <div data-testid="topics-resolve-dialog" className="flex flex-col gap-2">
        <p className="text-meta font-medium text-ink">{topicTitle}</p>
        <label className="flex flex-col gap-1 text-xs text-ink-2">
          <span>{t("conversation-topics.resolve_note_label")}</span>
          <textarea
            data-testid="topics-resolve-note"
            value={note}
            onChange={(e) => onNoteChange(e.target.value)}
            rows={3}
            maxLength={240}
            autoFocus
            placeholder={t("conversation-topics.resolve_note_placeholder")}
            aria-label={t("conversation-topics.resolve_note_label")}
            className="w-full resize-y rounded-control border border-line bg-surface px-2.5 py-1.5 text-sm text-ink placeholder:text-ink-3 focus:border-line-strong focus:outline-none"
          />
        </label>
        {!note.trim() && <p className="text-submeta leading-relaxed text-ink-3">{t("conversation-topics.resolve_note_required")}</p>}
      </div>
    </Dialog>
  );
}
