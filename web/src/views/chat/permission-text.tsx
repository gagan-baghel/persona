import { useCallback, useEffect, useId, useState } from "react";
import { t } from "../../i18n";
import type { Resolution } from "../../lib/answered";
import { useComposition } from "../../lib/ime";
import { allowBody, denyBody } from "../../lib/quick-answers";
import { normalizeDraftLineEndings } from "../../lib/sha256";
import type { Interaction } from "../../lib/types";
import { VOICE_LINT_EDIT_REASONS, type VoiceLintEditReason } from "../../lib/voice-lint-wire";
import { Button, cx } from "../../ui/atoms";

const EDIT_REASON_LABELS: Record<VoiceLintEditReason, string> = {
  too_long: "chat-interactions.edit_reason_too_long",
  tone: "chat-interactions.edit_reason_tone",
  fact_error: "chat-interactions.edit_reason_fact_error",
  overstepped: "chat-interactions.edit_reason_overstepped",
  other: "chat-interactions.edit_reason_other",
};

export interface PermissionTextOptions {
  reviewing?: boolean;
  busy?: boolean;
  denying?: boolean;
  onDeny?: (body: Resolution) => void;
}

/** Progressive-disclosure text editing and deny notes for server-declared editable permission cards. The original
 * Allow/Deny stay plain everywhere else; only an actual text change sends edited_text, Always never carries it, and
 * any non-empty deny note blocks every Allow path until submitted or cleared. */
export function usePermissionText(ix: Interaction, options: PermissionTextOptions = {}) {
  const { reviewing = false, busy = false, denying = false, onDeny } = options;
  const original = ix.editable_text ?? "";
  const [editing, setEditing] = useState(false);
  const [denyOpen, setDenyOpen] = useState(false);
  const [text, setText] = useState(original);
  const [note, setNote] = useState("");
  const [editReason, setEditReason] = useState<VoiceLintEditReason | null>(null);
  const denyNoteId = useId();
  const editReasonLabelId = useId();
  const ime = useComposition();
  const { onBlur: resetIme } = ime;
  useEffect(() => {
    setText(original);
    setNote("");
    setEditReason(null);
    setEditing(false);
    setDenyOpen(false);
    resetIme();
  }, [ix.id, ix.created_at, original, resetIme]);

  const changed = normalizeDraftLineEndings(text) !== normalizeDraftLineEndings(original);
  const trimmedNote = note.trim();
  const hasDenyNote = ix.editable_text !== undefined && trimmedNote !== "";
  const showReasonChips = changed || denyOpen || hasDenyNote;
  useEffect(() => {
    if (!showReasonChips && editReason !== null) setEditReason(null);
  }, [showReasonChips, editReason]);
  const hasValidText = !changed || text.trim() !== "";
  const canAllow = hasValidText && !hasDenyNote;
  const locked = reviewing || busy;
  const allow = (): Resolution | null => {
    if (!canAllow) return null;
    if (!changed) return allowBody();
    return editReason ? { allow: true, edited_text: text, edit_reason: editReason } : { allow: true, edited_text: text };
  };
  const deny = (): Resolution => {
    const base = hasDenyNote ? { allow: false, message: trimmedNote } : denyBody();
    return editReason ? { ...base, edit_reason: editReason } : base;
  };
  const submitDeny = () => {
    if (locked || !hasDenyNote) return;
    onDeny?.(deny());
  };
  const applyText = useCallback((next: string) => {
    setText(next);
    setEditing(true);
  }, []);
  const editor = ix.editable_text === undefined ? null : (
    <fieldset disabled={locked} className="mt-2 flex min-w-0 flex-col gap-2" data-permission-text>
      <div className="flex flex-wrap gap-2">
        <Button tone="quiet" expanded={editing} onClick={() => setEditing((v) => !v)}>
          {t(editing ? "chat-interactions.hide_edit" : "chat-interactions.edit_text")}
        </Button>
        <Button tone="quiet" expanded={denyOpen} onClick={() => setDenyOpen((v) => {
          if (v) resetIme();
          return !v;
        })}>
          {t(denyOpen ? "chat-interactions.hide_deny_note" : "chat-interactions.deny_note")}
        </Button>
      </div>
      {editing && (
        <label className="flex flex-col gap-1 text-xs text-ink-3">
          {t("chat-interactions.edit_text_label")}
          <textarea
            value={text}
            onChange={(e) => setText(e.target.value)}
            rows={4}
            aria-label={t("chat-interactions.edit_text_label")}
            className="min-h-24 resize-y rounded-control bg-field px-2.5 py-2 text-sm leading-relaxed text-ink outline-none placeholder:text-ink-3 focus:ring-2 focus:ring-accent"
          />
        </label>
      )}
      {denyOpen && (
        <div className="flex flex-col gap-1">
          <label htmlFor={denyNoteId} className="text-xs text-ink-3">
            {t("chat-interactions.deny_note_label")}
          </label>
          <div className="flex items-center gap-1.5">
            <input
              id={denyNoteId}
              autoFocus
              value={note}
              onChange={(e) => setNote(e.target.value)}
              {...ime.handlers}
              onBlur={ime.onBlur}
              onKeyDown={(e) => {
                if (e.key !== "Enter" || e.repeat || e.shiftKey || e.ctrlKey || e.metaKey || e.altKey || ime.busy(e.nativeEvent)) return;
                e.preventDefault();
                e.stopPropagation();
                submitDeny();
              }}
              placeholder={t("chat-interactions.deny_note_placeholder")}
              aria-label={t("chat-interactions.deny_note_label")}
              className="h-8 min-w-0 flex-1 rounded-control bg-field px-2.5 text-sm text-ink outline-none placeholder:text-ink-3 focus:ring-2 focus:ring-accent"
            />
            <Button
              tone={hasDenyNote ? "primary" : "secondary"}
              busy={denying}
              disabled={locked || !hasDenyNote}
              onClick={submitDeny}
            >
              {t("chat-interactions.reason_deny_submit")}
            </Button>
          </div>
        </div>
      )}
      {hasDenyNote && (
        <div role="status" data-deny-note-guard className="flex flex-wrap items-center justify-between gap-2 rounded-control bg-inset px-2.5 py-1.5 text-xs text-attention shadow-hairline">
          <span className="min-w-0 flex-1 leading-snug">
            <span className="block">{t("chat-interactions.reason_blocks_allow")}</span>
            {!denyOpen && <span data-deny-note-preview title={trimmedNote} className="block truncate text-ink-2">{trimmedNote}</span>}
          </span>
          <Button size="sm" tone="quiet" disabled={locked} onClick={() => setNote("")}>
            {t("chat-interactions.clear_deny_note")}
          </Button>
        </div>
      )}
      {changed && !hasDenyNote && <p className="text-xs text-ink-3">{t("chat-interactions.edited_pending")}</p>}
      {showReasonChips && (
        <div role="group" aria-labelledby={editReasonLabelId} className="flex flex-col gap-1" data-edit-reason-chips>
          <span id={editReasonLabelId} className="text-label text-ink-3">{t("chat-interactions.edit_reason_label")}</span>
          <div className="flex flex-wrap gap-1.5">
            {VOICE_LINT_EDIT_REASONS.map((reason) => {
              const selected = editReason === reason;
              return (
                <button
                  key={reason}
                  type="button"
                  disabled={locked}
                  aria-pressed={selected}
                  data-edit-reason={reason}
                  onClick={() => setEditReason((cur) => (cur === reason ? null : reason))}
                  className={cx(
                    "rounded-control px-2 py-0.5 text-label transition-colors shadow-hairline",
                    selected ? "bg-ink text-surface" : "bg-surface text-ink-2 enabled:hover:bg-hover enabled:hover:text-ink",
                  )}
                >
                  {t(EDIT_REASON_LABELS[reason])}
                </button>
              );
            })}
          </div>
        </div>
      )}
    </fieldset>
  );
  return {
    editor,
    allow,
    deny,
    text,
    applyText,
    changed,
    canAllow,
    hasDenyNote,
    denyOpen,
    composing: editing || denyOpen || hasDenyNote,
  };
}
