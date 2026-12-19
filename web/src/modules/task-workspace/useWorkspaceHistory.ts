// On-demand paginated history loader for the Task Workspace Completed / Cancelled folds (#23203).
// Fetches zero bytes on initial mount; loads only when a fold is expanded, refreshes page 1 on
// filter/query/refresh changes, appends cursor pages deduplicated by task ID, and smoothly flags
// 404 for older hubs without `/modules/task-workspace/history`.
import { useCallback, useEffect, useRef, useState } from "react";
import { credentialOwner } from "../../lib/api";
import {
  DEFAULT_HISTORY_LIMIT,
  fetchWorkspaceHistory,
  isAbortLikeError,
  isWorkspaceModuleUnavailableError,
  mergeWorkspaceHistoryItems,
  type WorkspaceHistoryItem,
  type WorkspaceHistoryStatus,
} from "./api";

export interface UseWorkspaceHistoryOptions {
  enabled: boolean;
  status: WorkspaceHistoryStatus;
  direction?: string;
  repositories: readonly string[];
  q: string;
  manager?: string;
  owner: string;
  refreshKey: number;
  pageSize?: number;
}

export interface WorkspaceHistoryFeed {
  items: WorkspaceHistoryItem[];
  totalCount: number | null;
  nextCursor?: string;
  loading: boolean;
  loadingMore: boolean;
  error: unknown;
  fallback404: boolean;
  loadMore: () => void;
  retry: () => void;
}

type FeedErrorSource = "initial" | "more" | null;

interface FeedState {
  scopeKey: string;
  filterKey: string;
  items: WorkspaceHistoryItem[];
  totalCount: number | null;
  nextCursor?: string;
  loading: boolean;
  loadingMore: boolean;
  error: unknown;
  errorSource: FeedErrorSource;
  fallback404: boolean;
}

const EMPTY_ITEMS: WorkspaceHistoryItem[] = [];

const INITIAL_STATE: FeedState = {
  scopeKey: "",
  filterKey: "",
  items: EMPTY_ITEMS,
  totalCount: null,
  nextCursor: undefined,
  loading: false,
  loadingMore: false,
  error: null,
  errorSource: null,
  fallback404: false,
};

export function useWorkspaceHistoryFeed({
  enabled,
  status,
  direction,
  repositories,
  q,
  manager,
  owner,
  refreshKey,
  pageSize = DEFAULT_HISTORY_LIMIT,
}: UseWorkspaceHistoryOptions): WorkspaceHistoryFeed {
  const normalizedDirection = direction?.trim() || "";
  const normalizedQ = q.trim();
  const repositoriesKey = repositories.join("\u0000");
  const scopeKey = `${owner}\u0000${manager?.trim() || ""}`;
  const filterKey = `${scopeKey}\u0000${status}\u0000${normalizedDirection}\u0000${repositoriesKey}\u0000${normalizedQ}`;

  const [state, setState] = useState<FeedState>(INITIAL_STATE);
  const [retryTick, setRetryTick] = useState(0);

  const activeFilterRef = useRef(filterKey);
  activeFilterRef.current = filterKey;
  const loadMoreAbortRef = useRef<AbortController | null>(null);
  const stateRef = useRef(state);
  stateRef.current = state;

  // Reset state whenever auth owner or target manager changes.
  useEffect(() => {
    loadMoreAbortRef.current?.abort();
    loadMoreAbortRef.current = null;
    setState(INITIAL_STATE);
  }, [scopeKey]);

  // Abort any in-flight pagination call on unmount or when disabled, clearing stale spinner flags.
  useEffect(() => {
    if (!enabled) {
      loadMoreAbortRef.current?.abort();
      loadMoreAbortRef.current = null;
      setState((prev) =>
        prev.loading || prev.loadingMore ? { ...prev, loading: false, loadingMore: false } : prev,
      );
    }
    return () => {
      loadMoreAbortRef.current?.abort();
      loadMoreAbortRef.current = null;
    };
  }, [enabled]);

  // Load page 1 whenever enabled and scope/filter/query/refresh/retry changes.
  useEffect(() => {
    if (!enabled) return;

    loadMoreAbortRef.current?.abort();
    loadMoreAbortRef.current = null;

    const ac = new AbortController();
    const repoList = repositoriesKey ? repositoriesKey.split("\u0000") : undefined;

    setState((prev) => {
      const sameScope = prev.scopeKey === scopeKey;
      const sameFilter = prev.filterKey === filterKey;
      // Clear stale items immediately when switching direction/repo/search so previous direction rows never flash.
      // Keep `fallback404` sticky within the same (owner, manager) scope until a 200 response clears it so
      // fallback title hydration is not aborted and re-fetched across filter changes on older hubs.
      return {
        scopeKey,
        filterKey,
        items: sameFilter ? prev.items : EMPTY_ITEMS,
        totalCount: sameFilter ? prev.totalCount : null,
        nextCursor: sameFilter ? prev.nextCursor : undefined,
        loading: true,
        loadingMore: false,
        error: null,
        errorSource: null,
        fallback404: sameScope ? prev.fallback404 : false,
      };
    });

    fetchWorkspaceHistory({
      manager,
      owner,
      status,
      direction: normalizedDirection || undefined,
      repositories: repoList,
      q: normalizedQ || undefined,
      limit: pageSize,
      signal: ac.signal,
    })
      .then((page) => {
        if (ac.signal.aborted || credentialOwner() !== owner || activeFilterRef.current !== filterKey) return;
        setState({
          scopeKey,
          filterKey,
          items: page.items,
          totalCount: page.total_count,
          nextCursor: page.next_cursor,
          loading: false,
          loadingMore: false,
          error: null,
          errorSource: null,
          fallback404: false,
        });
      })
      .catch((err) => {
        if (ac.signal.aborted || isAbortLikeError(err) || credentialOwner() !== owner || activeFilterRef.current !== filterKey) {
          return;
        }
        if (isWorkspaceModuleUnavailableError(err)) {
          setState({
            scopeKey,
            filterKey,
            items: EMPTY_ITEMS,
            totalCount: null,
            nextCursor: undefined,
            loading: false,
            loadingMore: false,
            error: null,
            errorSource: null,
            fallback404: true,
          });
          return;
        }
        setState((prev) => ({
          ...prev,
          scopeKey,
          filterKey,
          loading: false,
          loadingMore: false,
          error: err,
          errorSource: "initial",
        }));
      });

    return () => ac.abort();
  }, [enabled, scopeKey, filterKey, status, normalizedDirection, repositoriesKey, normalizedQ, manager, owner, refreshKey, retryTick, pageSize]);

  const loadMore = useCallback(() => {
    const cur = stateRef.current;
    if (
      !enabled ||
      cur.filterKey !== filterKey ||
      cur.loading ||
      cur.loadingMore ||
      cur.fallback404 ||
      !cur.nextCursor
    ) {
      return;
    }

    const cursor = cur.nextCursor;
    const expectedFilter = activeFilterRef.current;
    const repoList = repositoriesKey ? repositoriesKey.split("\u0000") : undefined;

    loadMoreAbortRef.current?.abort();
    const ac = new AbortController();
    loadMoreAbortRef.current = ac;

    setState((prev) =>
      prev.filterKey === expectedFilter
        ? { ...prev, loadingMore: true, error: null, errorSource: null }
        : prev,
    );

    fetchWorkspaceHistory({
      manager,
      owner,
      status,
      direction: normalizedDirection || undefined,
      repositories: repoList,
      q: normalizedQ || undefined,
      limit: pageSize,
      cursor,
      signal: ac.signal,
    })
      .then((page) => {
        if (ac.signal.aborted || credentialOwner() !== owner || activeFilterRef.current !== expectedFilter) return;
        loadMoreAbortRef.current = null;
        setState((prev) =>
          prev.filterKey === expectedFilter
            ? {
                ...prev,
                items: mergeWorkspaceHistoryItems(prev.items, page.items),
                totalCount: page.total_count,
                nextCursor: page.next_cursor,
                loadingMore: false,
                error: null,
                errorSource: null,
              }
            : prev,
        );
      })
      .catch((err) => {
        if (ac.signal.aborted || isAbortLikeError(err) || credentialOwner() !== owner || activeFilterRef.current !== expectedFilter) {
          return;
        }
        loadMoreAbortRef.current = null;
        setState((prev) =>
          prev.filterKey === expectedFilter
            ? {
                ...prev,
                loadingMore: false,
                error: err,
                errorSource: "more",
              }
            : prev,
        );
      });
  }, [enabled, filterKey, status, normalizedDirection, repositoriesKey, normalizedQ, manager, owner, pageSize]);

  const retry = useCallback(() => {
    const cur = stateRef.current;
    if (cur.filterKey === filterKey && cur.errorSource === "more" && cur.items.length > 0 && cur.nextCursor) {
      loadMore();
      return;
    }
    setRetryTick((n) => n + 1);
  }, [filterKey, loadMore]);

  const sameScope = state.scopeKey === scopeKey;
  const sameFilter = state.filterKey === filterKey;

  return {
    items: sameFilter ? state.items : EMPTY_ITEMS,
    totalCount: sameFilter ? state.totalCount : null,
    nextCursor: sameFilter ? state.nextCursor : undefined,
    loading: sameFilter ? state.loading : false,
    loadingMore: sameFilter ? state.loadingMore : false,
    error: sameFilter ? state.error : null,
    fallback404: sameScope ? state.fallback404 : false,
    loadMore,
    retry,
  };
}
