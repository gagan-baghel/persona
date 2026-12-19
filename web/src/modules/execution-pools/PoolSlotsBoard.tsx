// Collapsible "Where pools are used" board for the execution-pools module: renders every registered binding slot and
// lazy component panel as settings-style cards grouped by `PoolSlotGroup`, persisting folding state per browser.
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore, type ComponentType, type ReactNode } from "react";
import { moduleOn, useModuleStates } from "../../core/module-host";
import { t } from "../../i18n";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import {
  loadPoolSlotSources,
  poolBindingSlots,
  poolPanels,
  poolReferenceIndex,
  poolSlotGroups,
  poolSlotsVersion,
  subscribePoolSlots,
  type PoolBindingContext,
  type PoolBindingSlot,
  type PoolComponentPanel,
  type PoolPanelPool,
  type PoolPanelProps,
  type PoolSlotReference,
} from "./pool-slots";

export const POOL_SLOTS_FOLD_KEY = "persona.poolSlotsFolding";

type Folding = Record<string, boolean>;

function readFolding(): Folding {
  try {
    const raw = localStorage.getItem(POOL_SLOTS_FOLD_KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : {};
    return parsed && typeof parsed === "object" ? (parsed as Folding) : {};
  } catch {
    return {};
  }
}

function writeFolding(f: Folding) {
  try {
    localStorage.setItem(POOL_SLOTS_FOLD_KEY, JSON.stringify(f));
  } catch {
    // private mode: folding lasts for the page
  }
}

const present = (owner?: string) => !owner || moduleOn(owner);

/** Registered slots and panels whose owner module is on, their ordered groups, and pool reference index. */
export function usePoolSlots(ctx: PoolBindingContext) {
  const version = useSyncExternalStore(subscribePoolSlots, poolSlotsVersion, poolSlotsVersion);
  useEffect(() => {
    void loadPoolSlotSources();
  }, []);
  const modules = useModuleStates();
  const bindings = useMemo(
    () => poolBindingSlots().filter((s) => present(s.ownerModule)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [version, modules],
  );
  const panels = useMemo(
    () => poolPanels().filter((p) => present(p.ownerModule)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [version, modules],
  );
  const groups = useMemo(
    () => poolSlotGroups().filter((g) => bindings.some((s) => s.group === g.id) || panels.some((p) => p.group === g.id)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [version, bindings, panels],
  );
  const [panelRefs, setPanelRefs] = useState<Record<string, readonly PoolSlotReference[] | undefined>>({});
  const reloadRefs = useCallback(async () => {
    const pairs = await Promise.all(
      panels.map(async (p) => [p.id, p.references ? await p.references().catch(() => undefined) : undefined] as const),
    );
    setPanelRefs(Object.fromEntries(pairs));
  }, [panels]);
  useEffect(() => {
    void reloadRefs();
  }, [reloadRefs]);
  const references = useMemo(
    () => poolReferenceIndex(bindings, ctx, panelRefs, (s) => t(s.labelKey)),
    [bindings, ctx, panelRefs],
  );
  return { bindings, panels, groups, panelRefs, references, reloadRefs };
}

interface BoardProps {
  slots: ReturnType<typeof usePoolSlots>;
  ctx: PoolBindingContext;
  pools: readonly PoolPanelPool[];
  renderBinding: (slot: PoolBindingSlot) => ReactNode;
  children?: ReactNode;
}

/** Counts settable binding slots currently naming a pool across the board. */
export function poolSlotsSummary(slots: ReturnType<typeof usePoolSlots>, ctx: PoolBindingContext) {
  const settable = slots.bindings.filter((s) => s.write);
  return { bound: settable.filter((s) => s.read(ctx)).length, slots: settable.length, panels: slots.panels.length };
}

/** Collapsible settings-style cards for all registered pool binding slots and component panels. */
export function PoolSlotsBoard({ slots, ctx, pools, renderBinding, children }: BoardProps) {
  const [folding, setFolding] = useState<Folding>(readFolding);
  const isOpen = (key: string, byDefault: boolean) => folding[key] ?? byDefault;
  const toggle = (key: string, byDefault: boolean) =>
    setFolding((f) => {
      const next = { ...f, [key]: !(f[key] ?? byDefault) };
      writeFolding(next);
      return next;
    });

  if (slots.groups.length === 0) return null;

  return (
    <div className="mx-auto max-w-3xl" data-testid="pool-slots-board">
      <header className="mb-4">
        <h3 className="text-card-title font-semibold text-ink">{t("execution-pools.pool_board_title")}</h3>
        <p className="mt-1 text-submeta text-ink-3">{t("execution-pools.pool_board_hint")}</p>
      </header>
      {children}
      {slots.groups.map((g) => {
        const key = `group:${g.id}`;
        const open = isOpen(key, g.defaultOpen ?? true);
        const groupSlots = slots.bindings.filter((s) => s.group === g.id);
        const groupPanels = slots.panels.filter((p) => p.group === g.id);
        const groupSettable = groupSlots.filter((s) => s.write);
        const bound = groupSettable.filter((s) => s.read(ctx)).length;
        const refs = groupPanels.reduce((n, p) => n + (slots.panelRefs[p.id]?.length ?? 0), 0);
        return (
          <section key={g.id} data-pool-slot-group={g.id} className="mb-5">
            <button
              type="button"
              aria-expanded={open}
              data-testid={`pool-slot-group-toggle-${g.id}`}
              onClick={() => toggle(key, g.defaultOpen ?? true)}
              className="group mb-1.5 flex w-full items-center gap-1.5 rounded-control px-1 py-0.5 text-left"
            >
              <span className="text-submeta font-medium text-ink-3 group-hover:text-ink-2">{t(g.labelKey)}</span>
              <Icon
                name="chevronRight"
                size={10}
                stroke={2}
                className={cx("text-ink-3 transition-transform duration-150 motion-reduce:transition-none", open && "rotate-90")}
              />
              <span className="ml-auto text-submeta text-ink-3" data-testid={`pool-slot-group-summary-${g.id}`}>
                {[
                  groupSettable.length ? t("execution-pools.pool_group_bound", { bound, total: groupSettable.length }) : "",
                  groupPanels.length ? t("execution-pools.pool_group_refs", { count: refs }) : "",
                ]
                  .filter(Boolean)
                  .join(" · ")}
              </span>
            </button>
            {open && (
              <div className="divide-y divide-line overflow-hidden rounded-card bg-surface shadow-card">
                {groupSlots.map((s) => renderBinding(s))}
                {groupPanels.map((p) => (
                  <PanelRow
                    key={p.id}
                    panel={p}
                    refs={slots.panelRefs[p.id]}
                    open={isOpen(`panel:${p.id}`, false)}
                    onToggle={() => toggle(`panel:${p.id}`, false)}
                    pools={pools}
                    onChanged={() => void slots.reloadRefs()}
                  />
                ))}
              </div>
            )}
          </section>
        );
      })}
    </div>
  );
}

/** One binding slot's row: label, optional API-only tag, one-line hint, and control. */
export function SlotRow({
  slotId,
  label,
  hint,
  apiOnly,
  readOnly,
  children,
}: {
  slotId: string;
  label: string;
  hint: string;
  apiOnly?: boolean;
  readOnly?: boolean;
  children: ReactNode;
}) {
  return (
    <div
      data-pool-slot={slotId}
      data-pool-slot-readonly={readOnly ? slotId : undefined}
      className="flex flex-col gap-2 px-4 py-2.5 sm:flex-row sm:items-center sm:gap-3"
    >
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-1.5">
          <span className="truncate text-meta text-ink">{label}</span>
          {apiOnly && (
            <span className="shrink-0 rounded-full bg-accent-tint px-1.5 py-0.5 text-submeta font-medium text-accent-ink">
              {t("execution-pools.pool_kind_api_short")}
            </span>
          )}
        </div>
        <div className="mt-0.5 truncate text-submeta text-ink-3">{hint}</div>
      </div>
      <div className="flex shrink-0 items-center gap-2 text-submeta text-ink-2 max-sm:w-full">{children}</div>
    </div>
  );
}

function PanelRow({
  panel,
  refs,
  open,
  onToggle,
  pools,
  onChanged,
}: {
  panel: PoolComponentPanel;
  refs: readonly PoolSlotReference[] | undefined;
  open: boolean;
  onToggle: () => void;
  pools: readonly PoolPanelPool[];
  onChanged: () => void;
}) {
  const [Panel, setPanel] = useState<ComponentType<PoolPanelProps> | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (!open || Panel) return;
    let live = true;
    panel
      .load()
      .then((c) => live && setPanel(() => c))
      .catch(() => live && setFailed(true));
    return () => {
      live = false;
    };
  }, [open, Panel, panel]);

  const distinct = refs ? new Set(refs.map((r) => r.poolId)).size : 0;
  return (
    <div data-pool-panel={panel.id}>
      <button
        type="button"
        aria-expanded={open}
        data-testid={`pool-panel-toggle-${panel.id}`}
        onClick={onToggle}
        className="flex w-full items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-hover"
      >
        <div className="min-w-0 flex-1">
          <div className="truncate text-meta text-ink">{t(panel.titleKey)}</div>
          <div className="mt-0.5 truncate text-submeta text-ink-3">{t(panel.hintKey)}</div>
        </div>
        {refs && (
          <span className="shrink-0 text-submeta text-ink-3" data-testid={`pool-panel-summary-${panel.id}`}>
            {t("execution-pools.pool_panel_summary", { count: refs.length, pools: distinct })}
          </span>
        )}
        <Icon
          name="chevronRight"
          size={12}
          stroke={2}
          className={cx("shrink-0 text-ink-3 transition-transform duration-150 motion-reduce:transition-none", open && "rotate-90")}
        />
      </button>
      {open && (
        <div className="border-t border-line bg-inset/40">
          {Panel ? (
            <Panel pools={pools} onChanged={onChanged} />
          ) : failed ? (
            <p className="px-4 py-3 text-submeta text-red">{t("execution-pools.pool_panel_failed")}</p>
          ) : (
            <p className="px-4 py-3 text-submeta text-ink-3">{t("execution-pools.pool_panel_loading")}</p>
          )}
        </div>
      )}
    </div>
  );
}

/** Quiet reference count badge for a pool row, with referrer names in its tooltip. */
export function PoolUsageBadge({ users }: { users: readonly string[] | undefined }) {
  if (!users?.length) return null;
  return (
    <span
      data-testid="pool-usage-badge"
      title={t("execution-pools.pool_used_by", { names: users.join(", ") })}
      aria-label={t("execution-pools.pool_used_by_count", { count: users.length })}
      className="inline-flex shrink-0 items-center gap-0.5 text-submeta text-ink-3"
    >
      <Icon name="link" size={10} stroke={2} />
      {users.length}
    </span>
  );
}

/** Summary line naming what references the selected pool. */
export function PoolUsedByLine({ users }: { users: readonly string[] | undefined }) {
  if (!users?.length) return null;
  return (
    <span data-testid="pool-used-by" className="inline-flex min-w-0 items-center gap-1 text-submeta text-ink-3">
      <Icon name="link" size={11} stroke={2} className="shrink-0" />
      <span className="truncate">
        {t("execution-pools.pool_used_by", { names: users.join(t("execution-pools.pool_used_by_separator")) })}
      </span>
    </span>
  );
}
