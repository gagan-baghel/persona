import { formatList, t } from "../../i18n";
import { CLIENT_PLATFORM } from "../../lib/api";
import { PLATFORMS, type Platform } from "../../lib/extension-wire";
import { Pill } from "../../ui/atoms";

export function ExtensionClientSupport({ clients, compact }: { clients?: readonly Platform[]; compact?: boolean }) {
  if (!clients?.length) return null;
  const names = PLATFORMS.filter((platform) => clients.includes(platform)).map((platform) => t(`settings-extensions.client_${platform}`));
  const text = names.length === 1 && clients.length === 1
    ? t("settings-extensions.client_only", { platform: names[0] })
    : formatList(names, { type: "unit", style: "short" });
  const badge = text ? <Pill wrap>{text}</Pill> : null;
  if (compact) return badge;
  return (
    <div className="flex flex-col items-start gap-1">
      {badge}
      {!clients.includes(CLIENT_PLATFORM) && (
        <p role="note" className="text-label leading-relaxed text-ink-2">{t("settings-extensions.client_unavailable")}</p>
      )}
    </div>
  );
}
