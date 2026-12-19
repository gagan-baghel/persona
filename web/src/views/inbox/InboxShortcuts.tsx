// The Inbox's single keys, listed (the ? key, or the item's ⋯ › Keyboard shortcuts): lib/inbox-keys.ts holds them.
import { useSyncExternalStore } from "react";
import { INBOX_KEYS, type InboxKey } from "../../lib/inbox-keys";
import { t } from "../../i18n";
import { Dialog } from "../../ui/atoms";

let shown = false;
const listeners = new Set<() => void>();
const emit = () => listeners.forEach((l) => l());

export function openInboxShortcuts() {
  shown = true;
  emit();
}

function close() {
  shown = false;
  emit();
}

const WORDS: Record<InboxKey, string> = {
  next: "inbox-quick.key_next",
  previous: "inbox-quick.key_previous",
  done: "inbox-quick.key_done",
  todo: "inbox-quick.key_todo",
  background: "inbox-quick.key_background",
  draft: "inbox-quick.key_draft",
  ask: "inbox-quick.key_ask",
  help: "inbox-quick.key_help",
};

/** Mounted once on the Inbox page. */
export function InboxShortcutsHost({ showTodo = true }: { showTodo?: boolean }) {
  const open = useSyncExternalStore((l) => (listeners.add(l), () => void listeners.delete(l)), () => shown, () => shown);
  if (!open) return null;
  return (
    <Dialog open onClose={close} title={t("inbox-quick.keys_title")} width={340}>
      <dl className="grid grid-cols-[auto_1fr] items-center gap-x-3 gap-y-2" data-inbox-keys>
        {INBOX_KEYS.filter((k) => showTodo || k.does !== "todo").map((k) => (
          <div key={k.key} className="contents">
            <dt><kbd className="inline-flex h-6 min-w-6 items-center justify-center rounded-[6px] bg-field px-1.5 font-sans text-label font-medium text-ink shadow-inset-field">{k.key}</kbd></dt>
            <dd className="text-meta text-ink-2">{t(WORDS[k.does])}</dd>
          </div>
        ))}
      </dl>
      <p className="mt-3 text-submeta text-ink-3">{t("inbox-quick.keys_note")}</p>
    </Dialog>
  );
}
