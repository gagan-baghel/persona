import { t } from "../../i18n";
import { conversationPage } from "../../lib/conversation-page";
import { href, navigate } from "../../lib/router";
import { useStore } from "../../lib/store";

/** On the main chat and its empty composer after auto-rotation. */
export function MainRotationNotice({ sid, manager }: { sid?: string; manager?: string }) {
  const assistant = useStore((s) => s.assistant);
  const from = assistant?.main_rotated_from;
  if (!from?.machine_id || !from.session_id || (assistant?.main || undefined) !== sid ||
      from.session_id === sid || (manager && assistant?.manager && manager !== assistant.manager)) return null;
  const to = conversationPage(from.session_id, from.machine_id, assistant?.manager, undefined, true);
  return (
    <div role="status" className="flex shrink-0 flex-wrap items-center justify-center gap-x-2 px-4 text-label text-ink-2">
      <span>{t("assistant-assistantchat.main_rotated")}</span>
      <a href={href(to)} className="inline-flex min-h-11 items-center rounded-control px-1 text-accent hover:underline"
        onClick={(e) => {
          if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          navigate(to);
        }}>
        {t("assistant-assistantchat.open_rotated_main")}
      </a>
    </div>
  );
}
