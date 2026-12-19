import { t } from "../i18n";
import { navigate } from "../lib/router";
import { integrationHref } from "../lib/settings-href";
import { Button, IconButton } from "../ui/atoms";
import { Empty } from "../ui/Empty";

export function ModuleUnavailable({ id, title, manager, onToggleSidebar }: {
  id: string;
  title: string;
  manager?: string;
  onToggleSidebar?: () => void;
}) {
  return (
    <div className="flex h-full flex-col">
      <header className="flex h-14 shrink-0 items-center px-3 sm:px-4">
        {onToggleSidebar && <IconButton icon="sidebar" label={t("app.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />}
      </header>
      <div className="flex min-h-0 flex-1 flex-col" role="status">
        <Empty
          icon="gear"
          title={title}
          detail={t("not-found.module_unavailable")}
          action={<Button className="touch-hit" onClick={() => navigate(integrationHref({ kind: "builtin_module", id }, manager))}>{t("sidebar.nav_settings")}</Button>}
        />
      </div>
    </div>
  );
}
