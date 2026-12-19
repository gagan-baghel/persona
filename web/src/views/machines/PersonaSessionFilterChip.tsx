import { Icon } from "../../ui/icons";
import { t } from "../../i18n";
import { usePersonaSessionFilter } from "./usePersonaSessionFilter";

// PersonaSessionFilterChip is the G20 feedback on a computer's Work tab: while "Only show Persona sessions" is on,
// a filter chip above the session list names the filter, states how many sessions the node hid, and turns the filter
// off in one click through the same route as the Management tab switch. The count is omitted for older hubs/nodes
// that do not report the accounting; the chip and its one-click off still work.
export function PersonaSessionFilterChip({ machineID, manager }: { machineID: string; manager?: string }) {
  const { value, pending, change } = usePersonaSessionFilter(machineID, manager);
  if (!value?.on) return null;
  const hidden = typeof value.hiddenCount === "number" ? value.hiddenCount : null;
  return (
    <div className="flex flex-wrap items-center gap-2" data-testid="persona-filter-chip" role="group"
      aria-label={t("machines-machinedetail.persona_filter_chip_label")}>
      <span
        title={t("machines-machinedetail.persona_filter_chip_title")}
        className="inline-flex max-w-full items-center gap-1.5 rounded-full bg-accent-tint py-1 pl-2.5 pr-1 text-label font-medium text-accent-ink shadow-hairline"
      >
        <Icon name="filter" size={12} stroke={2.2} className="shrink-0" />
        <span className="truncate">{t("machines-machinedetail.persona_filter_chip_label")}</span>
        {hidden !== null && (
          <span className="shrink-0 tabular-nums opacity-80">
            {t("machines-machinedetail.persona_filter_hidden", { count: hidden })}
          </span>
        )}
        <button
          type="button"
          data-testid="persona-filter-chip-off"
          aria-label={t("machines-machinedetail.persona_filter_chip_off")}
          title={t("machines-machinedetail.persona_filter_chip_off")}
          disabled={pending !== null}
          onClick={() => void change(false)}
          className="flex size-4 shrink-0 items-center justify-center rounded-full transition-colors hover:bg-accent/15 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent disabled:opacity-50"
        >
          <Icon name="x" size={10} stroke={2.6} />
        </button>
      </span>
    </div>
  );
}
