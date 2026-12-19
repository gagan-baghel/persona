// Abort-safe cold-read task title hydration for Task Workspace surfaces (#19908 P4-7).
// Marks a task ID settled only after a successful read or a deterministic non-abort error;
// aborted reads leave the ID eligible for retry on the next render or dependency change.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  getCachedTaskDetail,
  getCachedTaskList,
  readTaskDetail,
  setCachedTaskDetail,
  type TaskSummary,
} from "../../features/tasks";
import { credentialOwner } from "../../lib/api";
import { isAbortLikeError } from "./api";

export interface HydratedTaskMeta {
  title: string;
  updated_at?: string;
  waitReason?: string;
  manager?: string;
}

const DEFAULT_MAX_BATCH = 16;

export function useTaskTitleHydration({
  taskIds,
  manager,
  owner,
  knownTasks,
  maxBatch = DEFAULT_MAX_BATCH,
}: {
  taskIds: readonly string[];
  manager?: string;
  owner: string;
  knownTasks?: ReadonlyMap<string, TaskSummary>;
  maxBatch?: number;
}) {
  const scope = `${owner}\u0000${manager?.trim() || ""}`;
  const [hydrated, setHydrated] = useState<{ scope: string; byId: Record<string, HydratedTaskMeta> }>({
    scope,
    byId: {},
  });
  const [batchEpoch, setBatchEpoch] = useState(0);
  const settledRef = useRef(new Set<string>());
  const inFlightRef = useRef(new Map<string, AbortController>());

  useEffect(() => {
    settledRef.current.clear();
    for (const ac of inFlightRef.current.values()) ac.abort();
    inFlightRef.current.clear();
    setHydrated({ scope, byId: {} });
  }, [scope]);

  const activeById = useMemo(
    () => (hydrated.scope === scope ? hydrated.byId : {}),
    [hydrated, scope],
  );

  const uniqueIdsKey = useMemo(() => {
    const uniq: string[] = [];
    const seen = new Set<string>();
    for (const raw of taskIds) {
      const id = raw.trim();
      if (!id || seen.has(id)) continue;
      seen.add(id);
      uniq.push(id);
    }
    return uniq.join("\u0001");
  }, [taskIds]);

  useEffect(() => {
    if (!uniqueIdsKey) return;
    const ids = uniqueIdsKey.split("\u0001");
    const missing: string[] = [];
    const limit = Math.max(1, maxBatch);
    let hasMore = false;
    const scopedList = getCachedTaskList(manager)?.tasks;
    const defaultList = manager ? getCachedTaskList(undefined)?.tasks : undefined;

    for (const id of ids) {
      if (settledRef.current.has(id) || inFlightRef.current.has(id)) continue;
      if (knownTasks?.get(id)?.title?.trim()) continue;
      if (getCachedTaskDetail(manager, id)?.detail.task.title?.trim()) continue;
      if (scopedList?.some((item) => item.id === id && item.title?.trim())) continue;
      if (defaultList?.some((item) => item.id === id && item.title?.trim())) continue;
      if (missing.length >= limit) {
        hasMore = true;
        break;
      }
      missing.push(id);
    }
    if (!missing.length) return;

    const ac = new AbortController();
    let remaining = missing.length;
    let settledInBatch = 0;
    const finishOne = (settled: boolean) => {
      if (settled) settledInBatch++;
      remaining--;
      if (remaining === 0 && hasMore && settledInBatch > 0 && !ac.signal.aborted && credentialOwner() === owner) {
        setBatchEpoch((n) => n + 1);
      }
    };

    for (const id of missing) {
      inFlightRef.current.set(id, ac);
      readTaskDetail(id, { manager, signal: ac.signal, owner })
        .then((res) => {
          if (inFlightRef.current.get(id) === ac) inFlightRef.current.delete(id);
          if (ac.signal.aborted || credentialOwner() !== owner) {
            finishOne(false);
            return;
          }
          settledRef.current.add(id);
          setCachedTaskDetail(res.task.manager || manager, id, res);
          setHydrated((prev) => ({
            scope,
            byId: {
              ...(prev.scope === scope ? prev.byId : {}),
              [id]: {
                title: res.task.title,
                updated_at: res.task.updated_at,
                waitReason: res.task.wait?.reason,
                manager: res.task.manager,
              },
            },
          }));
          finishOne(true);
        })
        .catch((err) => {
          if (inFlightRef.current.get(id) === ac) inFlightRef.current.delete(id);
          if (ac.signal.aborted || isAbortLikeError(err) || credentialOwner() !== owner) {
            // Aborted read: keep id eligible for retry on the next render or effect.
            finishOne(false);
            return;
          }
          // Deterministic terminal failure: avoid spamming retries for unknown/inaccessible tasks.
          settledRef.current.add(id);
          finishOne(true);
        });
    }

    return () => {
      ac.abort();
      for (const id of missing) {
        if (inFlightRef.current.get(id) === ac) inFlightRef.current.delete(id);
      }
    };
  }, [uniqueIdsKey, manager, owner, scope, knownTasks, maxBatch, batchEpoch]);

  const resolveTaskTitle = useCallback(
    (id: string, fallback?: string): string => {
      const fromKnown = knownTasks?.get(id)?.title?.trim();
      if (fromKnown) return fromKnown;
      const fromDetail = getCachedTaskDetail(manager, id)?.detail.task.title?.trim();
      if (fromDetail) return fromDetail;
      const fromScoped = getCachedTaskList(manager)?.tasks.find((item) => item.id === id)?.title?.trim();
      if (fromScoped) return fromScoped;
      const fromDefault = manager
        ? getCachedTaskList(undefined)?.tasks.find((item) => item.id === id)?.title?.trim()
        : undefined;
      if (fromDefault) return fromDefault;
      const fromHydrated = activeById[id]?.title?.trim();
      if (fromHydrated) return fromHydrated;
      return fallback ?? id;
    },
    [knownTasks, manager, activeById],
  );

  return { hydratedById: activeById, resolveTaskTitle };
}
