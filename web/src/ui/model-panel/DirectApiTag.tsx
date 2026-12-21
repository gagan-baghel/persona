// Compact neutral tag shown beside a direct API provider's name in the lazy model panel, kept out of ProviderMark.tsx
// so the first-screen ModelPill never pulls model-panel copy into the startup catalog.
import { t } from "../../i18n";
import { cx } from "../atoms";
import { isDirectApiEngine } from "./ProviderMark";

export function DirectApiTag({ engine, direct, className }: { engine?: string | null; direct?: boolean; className?: string }) {
  if (!isDirectApiEngine(engine, direct)) return null;
  return (
    <span
      data-direct-api-badge=""
      title={t("ui-modelpanel.direct_api")}
      className={cx(
        "inline-flex shrink-0 items-center rounded-full bg-inset px-1 py-0.5 text-submeta leading-none font-medium whitespace-nowrap text-ink-3 shadow-hairline",
        className,
      )}
    >
      {t("ui-modelpanel.direct_api_badge")}
    </span>
  );
}
