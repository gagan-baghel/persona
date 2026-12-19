import { t } from "../../i18n";
import { BASE } from "../../lib/base";
import { navigate } from "../../lib/router";
import { settingsHref } from "../../lib/settings-href";
import { useInboxTwin } from "../settings/inbox-twin";

export function InboxTwinNotice({ manager, onNavigate, className = "" }: { manager: string; onNavigate?: () => void; className?: string }) {
  const { state } = useInboxTwin(manager);
  if (state?.kind !== "ready" || state.enabled) return null;
  const target = `${settingsHref("persona", null, false, manager)}#inbox-twin`;
  return (
    <div className={`flex flex-wrap items-center justify-between gap-x-2 rounded-control bg-inset px-3 py-2 text-label text-ink-2 ${className}`}>
      <span>{t("settings-inbox-twin.off")}</span>
      <a href={BASE + target} className="inline-flex min-h-8 items-center font-medium text-accent-ink hover:underline pointer-coarse:min-h-11"
        onClick={(event) => {
          if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
          event.preventDefault();
          navigate(target);
          onNavigate?.();
        }}>
        {state.writable ? t("settings-inbox-twin.enable") : t("settings-inbox-twin.open_settings")}
      </a>
    </div>
  );
}
