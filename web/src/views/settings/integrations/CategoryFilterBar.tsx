// Server-driven open category chips, compact Category Picker popover, source filter bar,
// search field, and collapsible advanced built-in capabilities section (#28451).
// Lives inside the lazy Settings › Integrations chunk so first-screen bundle delta stays 0 B.
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from "react";
import { t } from "../../../i18n";
import type { IntegrationCategoryID, IntegrationCategoryMeta } from "../../../lib/capabilities-catalog-wire";
import { Collapse, cx } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { SearchField } from "../../../ui/SearchField";
import { Group } from "../SettingsParts";
import type { IntegrationListLayout, IntegrationSourceFilter, IntegrationTone } from "./catalog";
import { resolveCategoryIcon } from "./projectedCatalog";

const MAX_QUICK_CATEGORIES = 4;

const DOT_CLASS: Record<IntegrationTone, string> = {
  green: "bg-green",
  orange: "bg-orange",
  red: "bg-red",
  idle: "bg-line-strong",
};

/** Selects up to `limit` highest-frequency non-empty categories while keeping their server order stable. */
export function selectQuickCategories(
  categories: readonly IntegrationCategoryMeta[],
  limit = MAX_QUICK_CATEGORIES,
): IntegrationCategoryMeta[] {
  const nonEmpty = categories.filter((c) => c.count > 0);
  if (nonEmpty.length <= limit) return nonEmpty;
  const topIds = new Set(
    [...nonEmpty]
      .sort((a, b) => (b.count - a.count) || (a.order - b.order))
      .slice(0, limit)
      .map((c) => c.id),
  );
  return nonEmpty.filter((c) => topIds.has(c.id));
}

interface CategoryPickerProps {
  categories: readonly IntegrationCategoryMeta[];
  selectedCategory: IntegrationCategoryID | null;
  totalCount: number;
  selectedIsOverflow: boolean;
  onSelect: (category: IntegrationCategoryID | null) => void;
}

function CategoryPicker({
  categories,
  selectedCategory,
  totalCount,
  selectedIsOverflow,
  onSelect,
}: CategoryPickerProps) {
  const [open, setOpen] = useState(false);
  const [alignRight, setAlignRight] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const listId = useId();
  const activeMeta = selectedCategory ? categories.find((c) => c.id === selectedCategory) : undefined;

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(event.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown, true);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown, true);
    };
  }, [open]);

  if (categories.length === 0) return null;

  const toggleOpen = () => {
    setOpen((prev) => {
      if (!prev && triggerRef.current && typeof window !== "undefined") {
        const rect = triggerRef.current.getBoundingClientRect();
        // Keep the 16rem (256px) menu cleanly inside the viewport on both desktop and phone.
        setAlignRight(rect.left + 264 > window.innerWidth - 12);
      }
      return !prev;
    });
  };

  const choose = (next: IntegrationCategoryID | null) => {
    onSelect(next);
    setOpen(false);
    triggerRef.current?.focus();
  };

  return (
    <div ref={rootRef} className="relative shrink-0">
      <button
        ref={triggerRef}
        type="button"
        data-integrations-category-picker
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        onClick={toggleOpen}
        className={cx(
          "inline-flex h-7 shrink-0 items-center gap-1.5 rounded-full px-2.5 text-label whitespace-nowrap transition-colors",
          selectedIsOverflow && activeMeta
            ? "bg-ink font-medium text-surface"
            : open
              ? "bg-hover font-medium text-ink shadow-hairline"
              : "bg-surface text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
        )}
      >
        <Icon
          name={selectedIsOverflow && activeMeta ? resolveCategoryIcon(activeMeta.icon) : "filter"}
          size={12}
          className="shrink-0"
        />
        <span className="max-w-36 truncate">
          {selectedIsOverflow && activeMeta ? activeMeta.label : t("settings-integrations.categories_picker")}
        </span>
        {selectedIsOverflow && activeMeta ? (
          <span className="tabular-nums opacity-80">{activeMeta.count}</span>
        ) : (
          <span className="tabular-nums text-ink-3">{categories.length}</span>
        )}
        <Icon
          name="chevron"
          size={11}
          stroke={2}
          className="shrink-0 motion-safe:transition-transform"
          style={{ transform: open ? "rotate(180deg)" : "none" }}
        />
      </button>

      {open && (
        <div
          id={listId}
          role="listbox"
          aria-label={t("settings-integrations.categories_label")}
          data-integrations-category-menu
          className={cx(
            "absolute z-30 mt-1.5 max-h-72 w-64 overflow-y-auto overscroll-contain rounded-card bg-surface p-1 shadow-menu ring-1 ring-line",
            alignRight ? "right-0" : "left-0",
          )}
        >
          <button
            type="button"
            role="option"
            aria-selected={selectedCategory === null}
            data-category-option="all"
            onClick={() => choose(null)}
            className={cx(
              "flex w-full items-center gap-2 rounded-control px-2.5 py-1.5 text-left text-label transition-colors",
              selectedCategory === null ? "bg-accent-tint font-medium text-accent-ink" : "text-ink hover:bg-hover",
            )}
          >
            <Icon name="grid" size={13} className="shrink-0 opacity-80" />
            <span className="min-w-0 flex-1 truncate">{t("settings-integrations.categories_all")}</span>
            <span className={cx("tabular-nums text-submeta", selectedCategory === null ? "text-accent-ink" : "text-ink-3")}>
              {totalCount}
            </span>
            <span className="flex w-3.5 shrink-0 justify-end">
              {selectedCategory === null && <Icon name="check" size={12} stroke={2.2} />}
            </span>
          </button>

          <div className="my-1 border-t border-line" />

          {categories.map((cat) => {
            const active = selectedCategory === cat.id;
            return (
              <button
                key={cat.id}
                type="button"
                role="option"
                aria-selected={active}
                data-category-option={cat.id}
                onClick={() => choose(active ? null : cat.id)}
                className={cx(
                  "flex w-full items-center gap-2 rounded-control px-2.5 py-1.5 text-left text-label transition-colors",
                  active ? "bg-accent-tint font-medium text-accent-ink" : "text-ink hover:bg-hover",
                )}
              >
                <Icon name={resolveCategoryIcon(cat.icon)} size={13} className="shrink-0 opacity-80" />
                <span className="min-w-0 flex-1 truncate">{cat.label}</span>
                <span className={cx("tabular-nums text-submeta", active ? "text-accent-ink" : "text-ink-3")}>
                  {cat.count}
                </span>
                <span className="flex w-3.5 shrink-0 justify-end">
                  {active && <Icon name="check" size={12} stroke={2.2} />}
                </span>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

export interface CapabilityControlsBarProps {
  categories: readonly IntegrationCategoryMeta[];
  sourceFilter: IntegrationSourceFilter;
  onSourceFilter: (next: IntegrationSourceFilter) => void;
  sourceCounts: Record<IntegrationSourceFilter, number>;
  hasRedAttention: boolean;
  selectedCategory: IntegrationCategoryID | null;
  onSelectCategory: (next: IntegrationCategoryID | null) => void;
  searchQuery: string;
  onSearchChange: (next: string) => void;
  hideUnconfigured: boolean;
  onHideUnconfigured: (next: boolean) => void;
  listLayout: IntegrationListLayout;
  onListLayout: (next: IntegrationListLayout) => void;
  loaded: boolean;
}

export function CapabilityControlsBar({
  categories,
  sourceFilter,
  onSourceFilter,
  sourceCounts,
  hasRedAttention,
  selectedCategory,
  onSelectCategory,
  searchQuery,
  onSearchChange,
  hideUnconfigured,
  onHideUnconfigured,
  listLayout,
  onListLayout,
  loaded,
}: CapabilityControlsBarProps) {
  const nonEmptyCategories = useMemo(() => categories.filter((c) => c.count > 0), [categories]);
  const quickCategories = useMemo(() => selectQuickCategories(nonEmptyCategories), [nonEmptyCategories]);
  const quickIds = useMemo(() => new Set(quickCategories.map((c) => c.id)), [quickCategories]);
  const selectedIsOverflow = selectedCategory !== null && !quickIds.has(selectedCategory);

  const sourceChips: { id: IntegrationSourceFilter; label: string; count?: number; dot?: "red" | "orange" }[] = [
    { id: "all", label: t("settings-integrations.source_all"), count: sourceCounts.all },
    { id: "installed", label: t("settings-integrations.source_installed"), count: sourceCounts.installed },
    { id: "builtin", label: t("settings-integrations.source_builtin"), count: sourceCounts.builtin },
    ...(sourceCounts.attention > 0 || sourceFilter === "attention"
      ? [{
          id: "attention" as const,
          label: t("settings-integrations.filter_attention"),
          count: sourceCounts.attention,
          dot: (hasRedAttention ? "red" : "orange") as "red" | "orange",
        }]
      : []),
  ];

  return (
    <div data-integrations-controls className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div
          role="group"
          aria-label={t("settings-integrations.source_filter_label")}
          data-integrations-source-filters
          className="flex flex-wrap items-center gap-1.5"
        >
          {sourceChips.map((chip) => {
            const active = sourceFilter === chip.id;
            return (
              <button
                key={chip.id}
                type="button"
                data-integration-source-filter={chip.id}
                data-integration-filter={chip.id}
                aria-pressed={active}
                onClick={() => onSourceFilter(chip.id)}
                className={cx(
                  "inline-flex h-7 shrink-0 items-center gap-1.5 rounded-full px-3 text-label whitespace-nowrap transition-colors",
                  active
                    ? "bg-ink font-medium text-surface"
                    : "bg-surface text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
                )}
              >
                {chip.dot && (
                  <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", DOT_CLASS[chip.dot])} />
                )}
                <span>{chip.label}</span>
                {loaded && chip.count !== undefined && (
                  <span className={cx("tabular-nums", active ? "opacity-80" : "text-ink-3")}>{chip.count}</span>
                )}
              </button>
            );
          })}
        </div>

        <div data-integrations-search className="w-full sm:w-60">
          <SearchField
            value={searchQuery}
            onChange={onSearchChange}
            placeholder={t("settings-integrations.search_placeholder")}
            label={t("settings-integrations.search_label")}
            tone="surface"
            size="sm"
          />
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <div
          role="group"
          aria-label={t("settings-integrations.categories_label")}
          data-integrations-filters
          data-integrations-categories
          className="flex max-w-full items-center gap-1.5"
        >
          <div className="flex min-w-0 items-center gap-1.5 overflow-x-auto py-0.5 scrollbar-none">
            {quickCategories.map((cat) => {
              const active = selectedCategory === cat.id;
              return (
                <button
                  key={cat.id}
                  type="button"
                  data-integration-category={cat.id}
                  aria-pressed={active}
                  onClick={() => onSelectCategory(active ? null : cat.id)}
                  className={cx(
                    "inline-flex h-7 shrink-0 items-center gap-1.5 rounded-full px-2.5 text-label whitespace-nowrap transition-colors",
                    active
                      ? "bg-ink font-medium text-surface"
                      : "bg-surface text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
                  )}
                >
                  <Icon name={resolveCategoryIcon(cat.icon)} size={12} className="shrink-0 opacity-85" />
                  <span>{cat.label}</span>
                  <span className={cx("tabular-nums", active ? "opacity-80" : "text-ink-3")}>{cat.count}</span>
                </button>
              );
            })}
          </div>

          <CategoryPicker
            categories={nonEmptyCategories}
            selectedCategory={selectedCategory}
            totalCount={sourceCounts.all}
            selectedIsOverflow={selectedIsOverflow}
            onSelect={onSelectCategory}
          />

          {selectedCategory !== null && (
            <button
              type="button"
              data-integrations-clear-category
              onClick={() => onSelectCategory(null)}
              aria-label={t("settings-integrations.clear_category")}
              className="inline-flex h-7 shrink-0 items-center gap-1 rounded-full px-2 text-label whitespace-nowrap text-ink-3 transition-colors hover:bg-hover hover:text-ink"
            >
              <Icon name="x" size={12} className="shrink-0" />
            </button>
          )}
        </div>

        <div data-integrations-view-prefs className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            role="switch"
            aria-checked={hideUnconfigured}
            data-integrations-hide-unconfigured
            onClick={() => onHideUnconfigured(!hideUnconfigured)}
            className={cx(
              "inline-flex h-7 shrink-0 items-center gap-1.5 rounded-full px-2.5 text-label whitespace-nowrap transition-colors",
              hideUnconfigured
                ? "bg-accent-tint font-medium text-accent-ink ring-1 ring-inset ring-accent/40"
                : "bg-surface text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
            )}
          >
            <Icon name={hideUnconfigured ? "eyeOff" : "eye"} size={13} className="shrink-0" />
            <span>{t("settings-integrations.hide_unconfigured")}</span>
          </button>
          <div
            role="radiogroup"
            aria-label={t("settings-integrations.layout_label")}
            data-integrations-layout-switch
            className="inline-flex h-7 shrink-0 items-center rounded-full bg-inset p-0.5 shadow-hairline"
          >
            {(
              [
                { id: "flat", icon: "list", labelKey: "settings-integrations.layout_flat" },
                { id: "grouped", icon: "layers", labelKey: "settings-integrations.layout_grouped_category" },
              ] as const
            ).map((option) => {
              const active = listLayout === option.id;
              return (
                <button
                  key={option.id}
                  type="button"
                  role="radio"
                  aria-checked={active}
                  data-integration-layout={option.id}
                  onClick={() => onListLayout(option.id)}
                  className={cx(
                    "inline-flex h-6 shrink-0 items-center gap-1 rounded-full px-2.5 text-label whitespace-nowrap transition-colors",
                    active
                      ? "bg-surface font-medium text-ink shadow-hairline"
                      : "text-ink-3 hover:text-ink-2",
                  )}
                >
                  <Icon name={option.icon} size={12} className="shrink-0" />
                  <span>{t(option.labelKey)}</span>
                </button>
              );
            })}
          </div>
        </div>
      </div>
    </div>
  );
}

export function AdvancedBuiltinGroup({
  count,
  open,
  onToggle,
  children,
}: {
  count: number;
  open: boolean;
  onToggle: () => void;
  children: ReactNode;
}) {
  const contentId = useId();
  return (
    <div data-integration-group="advanced-builtin">
      <Group anchor="advanced-builtin">
        <button
          type="button"
          data-integrations-advanced-toggle
          aria-expanded={open}
          aria-controls={contentId}
          onClick={onToggle}
          className="flex w-full items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-hover"
        >
          <span className="flex size-8 shrink-0 items-center justify-center rounded-control bg-inset text-ink-2 shadow-hairline">
            <Icon name="sliders" size={14} />
          </span>
          <span className="min-w-0 flex-1">
            <span className="block truncate text-meta font-medium text-ink">
              {t("settings-integrations.group_advanced_builtin", { count })}
            </span>
            <span className="mt-0.5 block truncate text-submeta text-ink-3">
              {t("settings-integrations.group_advanced_builtin_hint")}
            </span>
          </span>
          <Icon
            name="chevron"
            size={12}
            stroke={2}
            className="shrink-0 text-ink-3 motion-safe:transition-transform"
            style={{ transform: open ? "none" : "rotate(-90deg)" }}
          />
        </button>
        <Collapse open={open}>
          <div id={contentId} data-integrations-advanced-items className="divide-y divide-line border-t border-line">
            {children}
          </div>
        </Collapse>
      </Group>
    </div>
  );
}
