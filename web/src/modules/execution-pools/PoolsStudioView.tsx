// Master-detail Pools Studio workspace inside the opt-in execution-pools module:
// Left rail offers "Where pools are used" at the top plus the saved pools list with quiet usage counts;
// Right pane switches between the collapsible PoolSlotsBoard and the pool editor (ExecutionPoolsCard).
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, errorText } from "../../lib/api";
import type { ModelConfigurationBody, ModelPurpose } from "../../lib/model-config";
import { cx, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { executionPools, type ExecutionPoolKind, type ExecutionPoolView } from "./api";
import { ensureCorePoolSlots } from "./core-slots";
import { ExecutionPoolsCard } from "./ExecutionPoolsCard";
import { effectiveSlotPool, type PoolBindingSlot } from "./pool-slots";
import { PoolSlotsBoard, poolSlotsSummary, PoolUsageBadge, PoolUsedByLine, SlotRow, usePoolSlots } from "./PoolSlotsBoard";

type PoolFilter = "all" | ExecutionPoolKind;

const selectCls =
  "h-8 w-full min-w-0 cursor-pointer rounded-control bg-field px-2.5 text-submeta text-ink shadow-inset-field outline-none focus:shadow-none focus:inset-ring-1 focus:inset-ring-accent disabled:cursor-default disabled:opacity-60 sm:w-[200px]";

export interface PoolsStudioViewProps {
  onMissing?: () => void;
  onConnections?: () => void;
}

export function PoolsStudioView({ onMissing, onConnections }: PoolsStudioViewProps) {
  ensureCorePoolSlots();

  const [pools, setPools] = useState<ExecutionPoolView[]>([]);
  const [purposes, setPurposes] = useState<ModelPurpose[]>([]);
  const [filter, setFilter] = useState<PoolFilter>("all");
  const [showUsage, setShowUsage] = useState(false);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [slotBusy, setSlotBusy] = useState<string | null>(null);
  const mountedRef = useRef(true);
  const loadSeqRef = useRef(0);
  const slotBusyRef = useRef<string | null>(null);

  const loadData = useCallback(async (fresh = false) => {
    const seq = ++loadSeqRef.current;
    const opts = fresh ? { dedupe: false } : undefined;
    const [poolRes, cfgRes] = await Promise.all([
      executionPools(opts).catch(() => null),
      api<ModelConfigurationBody>("/model-config", opts).catch(() => null),
    ]);
    if (!mountedRef.current || seq !== loadSeqRef.current) return;
    if (poolRes) {
      const nextPools = poolRes.pools ?? [];
      setPools(nextPools);
      setSelectedId((prev) =>
        prev && nextPools.some((p) => p.id === prev) ? prev : nextPools[0]?.id ?? null,
      );
    }
    if (cfgRes) {
      setPurposes(cfgRes.purposes ?? []);
    }
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    void loadData(false);
    const onChanged = () => void loadData(true);
    window.addEventListener("persona:execution-pools-changed", onChanged);
    return () => {
      mountedRef.current = false;
      loadSeqRef.current++;
      window.removeEventListener("persona:execution-pools-changed", onChanged);
    };
  }, [loadData]);

  const slotCtx = useMemo(() => ({ purposes }), [purposes]);
  const poolSlots = usePoolSlots(slotCtx);
  const summary = useMemo(() => poolSlotsSummary(poolSlots, slotCtx), [poolSlots, slotCtx]);

  const filteredPools = useMemo(() => {
    if (filter === "all") return pools;
    return pools.filter((p) => (p.kind === "api" ? "api" : "node") === filter);
  }, [pools, filter]);

  const selectedPool = useMemo(
    () => (selectedId ? pools.find((p) => p.id === selectedId) : undefined),
    [pools, selectedId],
  );

  const handleSlotChange = async (slot: PoolBindingSlot, value: string) => {
    if (!slot.write || slotBusyRef.current !== null) return;
    const poolId = value.startsWith("pool:") ? value.slice("pool:".length) : "";
    if (!poolId && !slot.inheritKey) return;
    slotBusyRef.current = slot.id;
    setSlotBusy(slot.id);
    try {
      await slot.write(poolId, { purposes });
      if (!mountedRef.current) return;
      toast(t("execution-pools.pool_slot_saved", { slot: t(slot.labelKey) }), "ok");
      await loadData(true);
    } catch (e) {
      if (mountedRef.current) toast(errorText(e), "error");
    } finally {
      slotBusyRef.current = null;
      if (mountedRef.current) setSlotBusy(null);
    }
  };

  const renderBinding = (slot: PoolBindingSlot) => {
    const label = t(slot.labelKey);
    if (!slot.write) {
      const followed = effectiveSlotPool(slot, slotCtx).poolId;
      const followedName = followed ? pools.find((p) => p.id === followed)?.name || followed : t("execution-pools.pool_slot_unset");
      return (
        <SlotRow key={slot.id} slotId={slot.id} label={label} hint={t(slot.hintKey)} readOnly>
          <span className="text-submeta text-ink-3">
            {t("execution-pools.pool_slot_follows", {
              follows: t(slot.inheritKey ?? "execution-pools.pool_slot_unset"),
              pool: followedName,
            })}
          </span>
        </SlotRow>
      );
    }
    const poolId = slot.read(slotCtx);
    const currentPool = pools.find((p) => p.id === poolId) ?? null;
    const allowedPools = pools.filter((p) => (p.kind === "api" ? "api" : "node") === slot.requiredKind);
    const currentVal = poolId ? `pool:${poolId}` : "";
    const emptyText = t(slot.inheritKey ?? "execution-pools.pool_slot_unset");
    return (
      <SlotRow key={slot.id} slotId={slot.id} label={label} hint={t(slot.hintKey)} apiOnly={slot.requiredKind === "api"}>
        <select
          aria-label={label}
          className={selectCls}
          value={currentVal}
          disabled={slotBusy !== null}
          onChange={(e) => void handleSlotChange(slot, e.target.value)}
        >
          {slot.inheritKey ? (
            <option value="">{emptyText}</option>
          ) : (
            !poolId && <option value="" disabled>{emptyText}</option>
          )}
          {poolId && !currentPool && <option value={`pool:${poolId}`}>{poolId}</option>}
          {allowedPools.map((p) => (
            <option key={p.id} value={`pool:${p.id}`}>
              {p.name || p.id}
            </option>
          ))}
        </select>
      </SlotRow>
    );
  };

  const summaryLine = [
    summary.slots > 0 ? t("execution-pools.pool_usage_entry_slots", { bound: summary.bound, total: summary.slots }) : "",
    summary.panels > 0 ? t("execution-pools.pool_usage_entry_panels", { count: summary.panels }) : "",
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <div className="flex flex-col gap-5 lg:flex-row lg:items-start" data-testid="pools-studio-view">
      {/* Left Rail: Usage Entry + Saved Pools List */}
      <aside className="flex w-full shrink-0 flex-col overflow-hidden rounded-card bg-surface shadow-card lg:w-[272px]">
        <div className="border-b border-line p-2.5">
          <button
            type="button"
            data-testid="pool-usage-entry"
            aria-pressed={showUsage}
            onClick={() => setShowUsage(true)}
            className={cx(
              "flex w-full items-center gap-2.5 rounded-control px-2.5 py-2 text-left transition-colors",
              showUsage ? "bg-inset shadow-xs ring-1 ring-inset ring-[var(--hairline)]" : "hover:bg-hover/70",
            )}
          >
            <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-control bg-accent-tint text-accent-ink">
              <Icon name="link" size={14} stroke={2} />
            </span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-meta font-medium text-ink">{t("execution-pools.pool_board_title")}</span>
              {summaryLine && <span className="block truncate text-submeta text-ink-3">{summaryLine}</span>}
            </span>
          </button>
        </div>

        <div className="flex items-center gap-1 border-b border-line px-2.5 py-2">
          {(["all", "node", "api"] as const).map((tab) => (
            <button
              key={tab}
              type="button"
              onClick={() => setFilter(tab)}
              className={cx(
                "rounded-control px-2 py-1 text-submeta transition-colors",
                filter === tab ? "bg-inset font-medium text-ink" : "text-ink-3 hover:text-ink-2",
              )}
            >
              {t(`execution-pools.pool_filter_${tab}`)}
            </button>
          ))}
        </div>

        <ul className="divide-y divide-line" data-testid="pools-studio-list">
          {filteredPools.length === 0 ? (
            <li className="px-3.5 py-4 text-submeta text-ink-3">{t("execution-pools.pool_list_empty")}</li>
          ) : (
            filteredPools.map((p) => {
              const active = !showUsage && selectedId === p.id;
              const users = poolSlots.references.get(p.id);
              const isApi = p.kind === "api";
              return (
                <li key={p.id}>
                  <button
                    type="button"
                    data-testid={`pool-list-item-${p.id}`}
                    aria-pressed={active}
                    onClick={() => {
                      setShowUsage(false);
                      setSelectedId(p.id);
                    }}
                    className={cx(
                      "flex w-full items-center gap-2 px-3.5 py-2.5 text-left transition-colors",
                      active ? "bg-inset" : "hover:bg-hover/60",
                    )}
                  >
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-meta font-medium text-ink">{p.name || p.id}</span>
                      <span className="block truncate text-submeta text-ink-3">
                        {isApi
                          ? t("execution-pools.pool_kind_api_short")
                          : t("execution-pools.pool_ready_machines", { count: p.ready_machines?.length ?? 0 })}
                      </span>
                    </span>
                    <PoolUsageBadge users={users} />
                  </button>
                </li>
              );
            })
          )}
        </ul>
      </aside>

      {/* Right Detail Pane */}
      <div className="min-w-0 flex-1">
        {showUsage ? (
          <PoolSlotsBoard slots={poolSlots} ctx={slotCtx} pools={pools} renderBinding={renderBinding} />
        ) : (
          <div className="space-y-3">
            {selectedPool && (
              <div className="flex flex-wrap items-center justify-between gap-2 px-1">
                <h3 className="text-card-title font-semibold text-ink">{selectedPool.name || selectedPool.id}</h3>
                <PoolUsedByLine users={poolSlots.references.get(selectedPool.id)} />
              </div>
            )}
            <ExecutionPoolsCard onMissing={onMissing} onConnections={onConnections} />
          </div>
        )}
      </div>
    </div>
  );
}
