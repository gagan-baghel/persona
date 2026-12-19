// Compatibility entry points for the optional Space Conversations extension.
// No built-in domain-space navigation is mounted without the extension.
import { useEffect } from "react";
import { useExtensionPlace, useExtensionPlacesLoaded } from "../../lib/extension-slots";
import { integrationHref } from "../../lib/settings-href";
import { useChosenManager } from "../../lib/manager-choice";
import { navigate } from "../../lib/router";
import { Empty } from "../assistant/parts";
import { Button, Loading } from "../../ui/atoms";
import { t } from "../../i18n";

export function SpaceExtensionEntry({ slug, fresh }: { slug?: string; fresh?: boolean }) {
  const manager = useChosenManager() ?? undefined;
  const place = useExtensionPlace("space-conversations", "home", manager);
  const loaded = useExtensionPlacesLoaded(manager);
  useEffect(() => {
    if (!place) return;
    const ui = fresh ? "new" : slug ? "space" : "home";
    const state = ui === "space" ? `?state=${encodeURIComponent(slug ?? "")}` : "";
    navigate(`/extension/space-conversations/${ui}${state}`, true);
  }, [place, slug, fresh]);
  if (place || !loaded) return <div className="flex h-full items-center justify-center"><Loading /></div>;
  return (
    <div className="flex h-full flex-col justify-center pb-[10vh]">
      <Empty icon="layers" title={t("spaces.extension_required_title")} action={<Button icon="extension" onClick={() => navigate(integrationHref({ kind: "list" }))}>{t("spaces.extension_install")}</Button>}>
        {t("spaces.extension_required_body")}
      </Empty>
    </div>
  );
}
