// Settings › Models › Computer groups: names computers by location without mixing in project routing rules.
import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { ApiError, errorText } from "../../lib/api";
import { isRevisionConflict } from "../../lib/execution";
import {
  executionTopology,
  saveExecutionTopology,
  type ExecutionTopologyView,
  type TopologyZone,
} from "./api";
import { useStore } from "../../lib/store";
import { Button, Loading, toast } from "../../ui/atoms";
import { unusedId } from "./ids";
import { Group, SettingsHint } from "../../views/settings/SettingsParts";

const inputCls =
  "h-9 w-full rounded-control bg-field px-3 text-meta text-ink shadow-inset-field outline-none placeholder:text-ink-3 focus:shadow-[inset_0_0_0_1px_var(--accent)] disabled:opacity-60";

export function TopologyZonesCard() {
  const machines = useStore((s) => s.machines);
  const [topo, setTopo] = useState<ExecutionTopologyView | null>(null);
  const [error, setError] = useState("");
  const [missing, setMissing] = useState(false);
  const [zoneDraft, setZoneDraft] = useState<{ name: string; machines: string[] } | null>(null);
  const [busy, setBusy] = useState(false);
  const [round, setRound] = useState(0);
  const mountedRef = useRef(true);
  const busyRef = useRef(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const reload = () => {
    setTopo(null);
    setRound((n) => n + 1);
  };

  useEffect(() => {
    let live = true;
    executionTopology()
      .then((tp) => {
        if (!live) return;
        setTopo({ revision: tp.revision ?? 0, zones: tp.zones ?? [], project_routes: tp.project_routes ?? [] });
        setError("");
      })
      .catch((e) => {
        if (!live) return;
        setTopo(null);
        if (e instanceof ApiError && e.status === 404) setMissing(true);
        else setError(errorText(e));
      });
    return () => {
      live = false;
    };
  }, [round]);

  const handleSaveError = (e: unknown) => {
    if (isRevisionConflict(e)) {
      toast(t("execution-pools.pool_conflict"));
      reload();
    } else {
      toast(errorText(e));
    }
  };

  const handleAddZone = async () => {
    if (busyRef.current || !zoneDraft || !zoneDraft.name.trim() || !topo) return;
    const id = unusedId(zoneDraft.name, "zone", new Set(topo.zones.map((z) => z.id)));
    const nextZones: TopologyZone[] = [
      ...topo.zones,
      { id, name: zoneDraft.name.trim(), machines: zoneDraft.machines },
    ];
    busyRef.current = true;
    setBusy(true);
    try {
      const saved = await saveExecutionTopology(
        { zones: nextZones, project_routes: topo.project_routes },
        topo.revision,
      );
      if (!mountedRef.current) return;
      setTopo({ revision: saved.revision, zones: saved.zones ?? [], project_routes: saved.project_routes ?? [] });
      setZoneDraft(null);
      toast(t("execution-pools.pool_topology_saved"));
    } catch (e) {
      if (mountedRef.current) handleSaveError(e);
    } finally {
      busyRef.current = false;
      if (mountedRef.current) setBusy(false);
    }
  };

  const handleDeleteZone = async (id: string) => {
    if (busyRef.current || !topo) return;
    busyRef.current = true;
    setBusy(true);
    try {
      const saved = await saveExecutionTopology(
        { zones: topo.zones.filter((z) => z.id !== id), project_routes: topo.project_routes },
        topo.revision,
      );
      if (!mountedRef.current) return;
      setTopo({ revision: saved.revision, zones: saved.zones ?? [], project_routes: saved.project_routes ?? [] });
      toast(t("execution-pools.pool_topology_saved"));
    } catch (e) {
      if (mountedRef.current) handleSaveError(e);
    } finally {
      busyRef.current = false;
      if (mountedRef.current) setBusy(false);
    }
  };

  if (missing) return null;
  if (error) {
    return (
      <Group title={t("execution-pools.zones_title")} footer={t("execution-pools.zones_footer")} anchor="execution-zones">
        <SettingsHint>{error}</SettingsHint>
      </Group>
    );
  }
  if (!topo) {
    return (
      <Group title={t("execution-pools.zones_title")} footer={t("execution-pools.zones_footer")} anchor="execution-zones">
        <div className="px-4 py-4">
          <Loading />
        </div>
      </Group>
    );
  }

  const machineName = (id: string) => machines.find((m) => m.id === id)?.name || id;

  return (
    <Group
      title={t("execution-pools.zones_title")}
      footer={t("execution-pools.zones_footer")}
      anchor="execution-zones"
      right={(
        <Button size="sm" tone="quiet" onClick={() => setZoneDraft({ name: "", machines: [] })}>
          + {t("execution-pools.zones_add")}
        </Button>
      )}
    >
      <div className="flex flex-col gap-2 px-4 py-3">
        {topo.zones.map((z) => (
          <div key={z.id} className="flex items-center justify-between gap-2 rounded-control bg-inset px-3 py-2 text-submeta">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium text-ink">{z.name || z.id}</span>
              <span className="text-submeta text-ink-3">
                {(z.machines ?? []).map(machineName).join(", ") || "-"}
              </span>
            </div>
            <Button size="sm" tone="quiet" disabled={busy} onClick={() => void handleDeleteZone(z.id)}>
              {t("execution-pools.pool_delete")}
            </Button>
          </div>
        ))}
        {topo.zones.length === 0 && !zoneDraft && (
          <div className="text-submeta text-ink-3">{t("execution-pools.zones_empty")}</div>
        )}
        {zoneDraft && (
          <div className="flex flex-col gap-2 rounded-control bg-inset p-2.5">
            <input
              className={inputCls}
              value={zoneDraft.name}
              onChange={(e) => setZoneDraft({ ...zoneDraft, name: e.target.value })}
              placeholder={t("execution-pools.zones_name_placeholder")}
            />
            {machines.length > 0 && (
              <div className="flex flex-wrap gap-2">
                {machines.map((m) => (
                  <label key={m.id} className="inline-flex cursor-pointer items-center gap-1.5 text-submeta">
                    <input
                      type="checkbox"
                      checked={zoneDraft.machines.includes(m.id)}
                      onChange={(e) => {
                        const next = e.target.checked
                          ? [...zoneDraft.machines, m.id]
                          : zoneDraft.machines.filter((x) => x !== m.id);
                        setZoneDraft({ ...zoneDraft, machines: next });
                      }}
                    />
                    <span>{m.name || m.id}</span>
                  </label>
                ))}
              </div>
            )}
            <div className="flex gap-2">
              <Button size="sm" tone="primary" disabled={busy || !zoneDraft.name.trim()} onClick={() => void handleAddZone()}>
                {t("execution.channel_save")}
              </Button>
              <Button size="sm" tone="quiet" onClick={() => setZoneDraft(null)}>
                {t("common.cancel")}
              </Button>
            </div>
          </div>
        )}
      </div>
    </Group>
  );
}
