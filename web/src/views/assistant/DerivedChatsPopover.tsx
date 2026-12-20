// Derived worker sessions and linked todos in a floating panel beside the sidebar when clicking a Persona conversation
// or dispatched task row, mirroring AllChatsPopover beside Main Chat while keeping the selected view open.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  closedHistoryError,
  loadConversationHistoryPage,
  loadOlderClosed,
  TODO_RELATED_CONVERSATION_FEATURE,
} from "../../features/tasks/closed-history";
import { errorText } from "../../lib/api";
import { t } from "../../i18n";
import { conversationPage, spacePage } from "../../lib/conversation-page";
import { conversationTitle } from "../../lib/conversations";
import { shortTime } from "../../lib/format";
import { defaultManager } from "../../lib/manager-choice";
import { machineWithHub } from "../../lib/mesh";
import { href, navigate, type Route } from "../../lib/router";
import {
  resolveConversationDerived,
  resolveTaskDerived,
  type DerivedTodoSummary,
  type RelatedSession,
  type SessionRelationLink,
} from "../../lib/session-relations";
import { useStore } from "../../lib/store";
import { stateName } from "../../lib/state-labels";
import type { Todo } from "../../lib/todos";
import type { Session } from "../../lib/types";
import { useChildSessions } from "../../lib/use-child-sessions";
import { cx } from "../../ui/atoms";
import { SidebarFilterSegments } from "../SidebarFilterSegments";
import { Icon } from "../../ui/icons";
import { StatusMark } from "../../ui/StatusMark";
import { usePopoverPointerLeave } from "./usePopoverPointerLeave";
import { currentMacTitlebarInset } from "../../lib/mac-chrome";

const WIDTH = 340;
const GAP = 6;
const AUTO_HISTORY_PAGES = 8;

export type DerivedPopoverTarget =
  | { kind: "conversation"; conversation: Session }
  | { kind: "task"; key: string; title: string; todo?: Todo; sessions: Session[] };

type FilterKind = "all" | "active" | "todos";
type PopoverEntry =
  | { kind: "worker"; key: string; route: Route; item: RelatedSession }
  | { kind: "todo"; key: string; route: Route; todo: DerivedTodoSummary };

function workerRoute(row: SessionRelationLink): Route {
  if (row.assistant && row.space) return spacePage(row.space, row.sid);
  if (row.assistant) return conversationPage(row.sid, row.mid, row.manager, undefined, true);
  return { name: "session", sid: row.sid, mid: row.mid };
}

function todoRoute(todo: DerivedTodoSummary): Route {
  return { name: "todos", id: todo.id, ...(todo.manager ? { manager: todo.manager } : {}) };
}

function markStateOf(state: RelatedSession["state"]): "needs_you" | "working" | "idle" {
  if (state === "needs_you") return "needs_you";
  if (state === "working") return "working";
  return "idle";
}

export function DerivedChatsPopover({ open, onClose, anchor, target, conversations, activeKey, closeOnPointerLeave = false, openedByKeyboard = false, initialPointerOutside = false }: {
  open: boolean;
  onClose: () => void;
  /** The sidebar conversation or task row it opens from: panel sits flush right of the sidebar. */
  anchor: HTMLElement | null;
  target: DerivedPopoverTarget;
  conversations: Session[];
  /** Currently open route key (`s:<mid>/<sid>`, `session:<mid>/<sid>`, or `j:<sid>`), drawn lit. */
  activeKey: string;
  /** Auto-close after a short debounce once a mouse pointer leaves both anchor and panel. */
  closeOnPointerLeave?: boolean;
  /** True when opened from keyboard or non-mouse input so an outside resting cursor does not dismiss it. */
  openedByKeyboard?: boolean;
  /** True when a mouse pointer already left the anchor before this lazy popover finished mounting. */
  initialPointerOutside?: boolean;
}) {
  const panel = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [composingSearch, setComposingSearch] = useState(false);
  const [filter, setFilter] = useState<FilterKind>("active");
  const [olderOpen, setOlderOpen] = useState(false);
  const [at, setAt] = useState(0);
  const [place, setPlace] = useState<{ left: number; top: number; maxHeight: number } | null>(null);

  const cached = useStore((s) => Object.values(s.sessions).flat());
  const summaries = useStore((s) => s.sessionSummaries);
  const todos = useStore((s) => s.todos);
  const machines = useStore((s) => s.machines);
  const assistant = useStore((s) => s.assistant);
  const historyPaging = useRef({ autoPages: 0, attempted: false });
  const isConversation = target.kind === "conversation";
  const targetManager = isConversation ? target.conversation.manager || defaultManager() : undefined;
  const targetConversationId = isConversation ? target.conversation.session_id : "";
  const supportsRelatedFilter = useStore((s) => s.features.includes(TODO_RELATED_CONVERSATION_FEATURE));
  const useScopedHistory = isConversation && supportsRelatedFilter;
  const closedCursor = useStore((s) => targetManager ? s.closedCursors[targetManager] : undefined);
  const storeClosedLoading = useStore((s) => s.closedLoading);
  const storeHistoryError = useStore((s) => targetManager ? closedHistoryError(s, targetManager) : null);
  const nextGlobalCursor = closedCursor?.has_more ? closedCursor.next_cursor : "";
  const targetKey = isConversation ? `c:${target.conversation.session_id}` : `t:${target.key}`;
  const headerTitle = isConversation ? conversationTitle(target.conversation) : target.title;

  const [convPaging, setConvPaging] = useState<{
    key: string;
    cursor: string;
    hasMore: boolean;
    loading: boolean;
    error: string | null;
    attempted: boolean;
  }>({ key: "", cursor: "", hasMore: true, loading: false, error: null, attempted: false });
  const convAbort = useRef<AbortController | null>(null);
  const currentConvPaging = convPaging.key === targetKey
    ? convPaging
    : { key: targetKey, cursor: "", hasMore: true, loading: false, error: null, attempted: false };

  const closedLoading = useScopedHistory ? currentConvPaging.loading : storeClosedLoading;
  const historyError = useScopedHistory ? currentConvPaging.error : storeHistoryError;
  const nextCursor = useScopedHistory ? (currentConvPaging.hasMore ? currentConvPaging.cursor : "") : nextGlobalCursor;
  const hasOlderClosed = useScopedHistory ? Boolean(nextGlobalCursor) && currentConvPaging.hasMore : Boolean(nextGlobalCursor);

  const { rows: children } = useChildSessions(
    isConversation ? target.conversation.machine_id : "",
    isConversation ? target.conversation.session_id : "",
    open && isConversation,
    open && isConversation,
  );
  const machineNames = useMemo(() => new Map(machines.map((m) => [m.id, machineWithHub(m.id, machines)])), [machines]);

  const {
    derivedTodos,
    derivedTotal,
    derivedActiveCount,
    derivedRecentAndActive,
    derivedOlder,
    originConversation,
  } = useMemo(() => {
    const mergedSessions = [...cached, ...summaries, ...children];
    if (target.kind === "conversation") {
      return resolveConversationDerived({
        conversation: target.conversation,
        sessions: mergedSessions,
        conversations,
        todos,
        machineNames,
      });
    }
    return resolveTaskDerived({
      title: target.title,
      todo: target.todo,
      todos,
      taskSessions: target.sessions,
      sessions: mergedSessions,
      conversations,
      main: assistant?.main
        ? { sid: assistant.main, mid: assistant.main_machine_id || assistant.machine_id, manager: assistant.manager }
        : undefined,
      machineNames,
    });
  }, [target, cached, summaries, children, conversations, todos, machineNames, assistant]);

  const hasDerived = derivedTotal > 0 || derivedTodos.length > 0;
  const showTodosSection = isConversation && derivedTodos.length > 0;

  const { primaryWorkers, olderWorkers, shownTodos, entries, indexByKey } = useMemo(() => {
    const q = query.trim().toLowerCase();
    const matchWorker = (w: RelatedSession) => !q || `${w.label}\n${w.machineName ?? ""}`.toLowerCase().includes(q);
    const matchTodo = (td: DerivedTodoSummary) => !q || td.title.toLowerCase().includes(q);

    let nextPrimary: RelatedSession[] = [];
    let nextOlder: RelatedSession[] = [];
    let nextTodos: DerivedTodoSummary[] = [];

    if (filter === "active") {
      nextPrimary = [...derivedRecentAndActive, ...derivedOlder].filter((w) => w.state !== "done" && matchWorker(w));
      nextTodos = showTodosSection ? derivedTodos.filter((td) => td.state !== "done" && matchTodo(td)) : [];
    } else if (filter === "todos") {
      nextTodos = showTodosSection ? derivedTodos.filter(matchTodo) : [];
    } else if (q) {
      // Searching searches across both recent and historical batches without hiding collapsed older items.
      nextPrimary = [...derivedRecentAndActive, ...derivedOlder].filter(matchWorker);
      nextTodos = showTodosSection ? derivedTodos.filter(matchTodo) : [];
    } else {
      nextPrimary = derivedRecentAndActive;
      nextOlder = derivedOlder;
      nextTodos = showTodosSection ? derivedTodos : [];
    }

    const list: PopoverEntry[] = [
      ...nextPrimary.map((item): PopoverEntry => ({ kind: "worker", key: `w:${item.key}`, route: workerRoute(item), item })),
      ...(olderOpen ? nextOlder.map((item): PopoverEntry => ({ kind: "worker", key: `w:${item.key}`, route: workerRoute(item), item })) : []),
      ...nextTodos.map((todo): PopoverEntry => ({ kind: "todo", key: `t:${todo.id}`, route: todoRoute(todo), todo })),
    ];
    const idxMap = new Map(list.map((entry, idx) => [entry.key, idx]));
    return { primaryWorkers: nextPrimary, olderWorkers: nextOlder, shownTodos: nextTodos, entries: list, indexByKey: idxMap };
  }, [query, filter, olderOpen, derivedRecentAndActive, derivedOlder, derivedTodos, showTodosSection]);

  useLayoutEffect(() => {
    if (!open || !anchor) return;
    const side = anchor.closest("[data-sidebar-root]")?.getBoundingClientRect() ?? anchor.getBoundingClientRect();
    const row = anchor.getBoundingClientRect();
    // its top stays below the macOS titlebar strip, where clicks would drag the window
    const lo = currentMacTitlebarInset() + 8;
    const tall = Math.min(560, innerHeight - lo - 8);
    const top = Math.max(lo, Math.min(row.top - 24, innerHeight - tall - 8));
    setPlace({ left: Math.min(side.right + GAP, innerWidth - WIDTH - 8), top, maxHeight: innerHeight - top - 8 });
    setQuery("");
    setComposingSearch(false);
    setFilter("active");
    setOlderOpen(false);
    setAt(0);
  }, [open, anchor, targetKey]);

  const loadHistory = useCallback(() => {
    if (!targetManager) return;
    if (useScopedHistory && targetConversationId) {
      if (currentConvPaging.loading) return;
      convAbort.current?.abort();
      const ac = new AbortController();
      convAbort.current = ac;
      const cursor = currentConvPaging.cursor;
      const reqKey = targetKey;
      setConvPaging({ key: reqKey, cursor, hasMore: currentConvPaging.hasMore, loading: true, error: null, attempted: true });
      void loadConversationHistoryPage({
        conversationId: targetConversationId,
        manager: targetManager,
        cursor: cursor || undefined,
        signal: ac.signal,
      }).then((res) => {
        if (ac.signal.aborted) return;
        setConvPaging({ key: reqKey, cursor: res.nextCursor, hasMore: res.hasMore, loading: false, error: null, attempted: true });
      }).catch((reason) => {
        if (ac.signal.aborted) return;
        setConvPaging({ key: reqKey, cursor, hasMore: true, loading: false, error: errorText(reason), attempted: true });
      });
      return;
    }
    historyPaging.current.attempted = true;
    void loadOlderClosed(targetManager);
  }, [targetManager, useScopedHistory, targetConversationId, currentConvPaging.loading, currentConvPaging.cursor, currentConvPaging.hasMore, targetKey]);

  useEffect(() => {
    historyPaging.current = { autoPages: 0, attempted: false };
    convAbort.current?.abort();
    convAbort.current = null;
    setConvPaging({ key: targetKey, cursor: "", hasMore: true, loading: false, error: null, attempted: false });
    return () => {
      convAbort.current?.abort();
      convAbort.current = null;
    };
  }, [open, targetKey, targetManager]);

  useEffect(() => {
    if (!open || closedLoading || hasDerived) return;
    if (useScopedHistory) {
      if (!nextGlobalCursor || !currentConvPaging.hasMore) return;
      if (currentConvPaging.error && currentConvPaging.attempted) return;
      const paging = historyPaging.current;
      if (paging.autoPages >= AUTO_HISTORY_PAGES) return;
      paging.autoPages += 1;
      loadHistory();
      return;
    }
    if (!nextCursor) return;
    const paging = historyPaging.current;
    // A new opening gets a fresh attempt. A failure at the current cursor waits for a retry.
    if ((historyError && paging.attempted) || paging.autoPages >= AUTO_HISTORY_PAGES) return;
    paging.autoPages += 1;
    loadHistory();
  }, [open, targetKey, useScopedHistory, currentConvPaging.hasMore, currentConvPaging.error, currentConvPaging.attempted, nextCursor, closedLoading, historyError, hasDerived, loadHistory]);

  const positioned = place !== null;
  useLayoutEffect(() => {
    if (open && positioned) input.current?.focus();
  }, [open, positioned, targetKey]);

  usePopoverPointerLeave({
    enabled: closeOnPointerLeave,
    open,
    anchor,
    panelRef: panel,
    panelReady: positioned,
    keepOpen: query.trim().length > 0 || composingSearch,
    onClose,
    openedByKeyboard,
    initialPointerOutside,
  });

  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => {
      const el = e.target as Node;
      if (!panel.current?.contains(el) && !anchor?.contains(el)) onClose();
    };
    document.addEventListener("pointerdown", away, true);
    return () => document.removeEventListener("pointerdown", away, true);
  }, [open, anchor, onClose]);

  if (!open || !place) return null;

  const go = (to: Route) => {
    navigate(to);
    onClose();
  };

  const onKey = (e: React.KeyboardEvent) => {
    if (e.key === "Escape") {
      e.preventDefault();
      onClose();
      return;
    }
    if ((e.target as HTMLElement).closest("button")) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setAt((i) => Math.max(0, Math.min(entries.length - 1, i + (e.key === "ArrowDown" ? 1 : -1))));
    } else if (e.key === "Enter" && entries[at] && !e.nativeEvent.isComposing) {
      e.preventDefault();
      go(entries[at].route);
    }
  };

  const summaryCount = derivedTotal || derivedTodos.length;
  const summaryText = derivedActiveCount > 0
    ? t("assistant-history.derived_summary_active", { active: derivedActiveCount, total: summaryCount })
    : t("assistant-history.derived_summary", { total: summaryCount });

  const renderWorkerRow = (item: RelatedSession) => {
    const i = indexByKey.get(`w:${item.key}`) ?? -1;
    const to = workerRoute(item);
    const current = activeKey === `s:${item.key}` || activeKey === `session:${item.key}` || activeKey === `j:${item.sid}`;
    const machine = item.machineName || t("session-relations.unknown_machine");
    const statusText = item.state === "needs_you"
      ? t("assistant-history.derived_status_needs")
      : item.state === "working"
        ? stateName("working")
        : shortTime(item.updatedAt);
    return (
      <a
        key={item.key}
        role="option"
        aria-selected={i === at}
        aria-current={current ? "page" : undefined}
        data-derived-worker={item.key}
        href={href(to)}
        onClick={(e) => {
          if (e.metaKey || e.ctrlKey || e.shiftKey) return;
          e.preventDefault();
          go(to);
        }}
        onMouseMove={() => { if (i >= 0) setAt(i); }}
        className={cx("flex h-8 items-center gap-2 rounded-chip px-2 text-meta", current ? "bg-hover-2 font-medium text-ink" : i === at ? "bg-hover text-ink" : "text-ink")}
      >
        <StatusMark state={markStateOf(item.state)} size="sm" />
        <span title={machine} className="max-w-16 shrink-0 truncate rounded bg-field px-1 text-submeta text-ink-2">{machine}</span>
        <span className="min-w-0 flex-1 truncate">{item.label}</span>
        {statusText && (
          <span className={cx(
            "shrink-0 text-submeta tabular-nums",
            item.state === "needs_you" ? "font-medium text-attention" : item.state === "working" ? "text-orange" : "text-ink-3",
          )}>
            {statusText}
          </span>
        )}
      </a>
    );
  };

  const renderTodoRow = (td: DerivedTodoSummary) => {
    const i = indexByKey.get(`t:${td.id}`) ?? -1;
    const to = todoRoute(td);
    const current = activeKey === `todo:${td.id}`;
    return (
      <a
        key={td.id}
        role="option"
        aria-selected={i === at}
        aria-current={current ? "page" : undefined}
        data-derived-todo={td.id}
        href={href(to)}
        onClick={(e) => {
          if (e.metaKey || e.ctrlKey || e.shiftKey) return;
          e.preventDefault();
          go(to);
        }}
        onMouseMove={() => { if (i >= 0) setAt(i); }}
        className={cx("flex h-8 items-center gap-2 rounded-chip px-2 text-meta", current ? "bg-hover-2 font-medium text-ink" : i === at ? "bg-hover text-ink" : "text-ink")}
      >
        <Icon name="todo" size={12} stroke={2} className="shrink-0 text-ink-3" />
        <StatusMark state={markStateOf(td.state)} size="sm" />
        <span className="min-w-0 flex-1 truncate">{td.title || t("session-relations.todo")}</span>
      </a>
    );
  };

  const footerRoute: Route | null = target.kind === "task"
    ? (target.todo ? { name: "todos", id: target.todo.id, ...(target.todo.manager ? { manager: target.todo.manager } : {}) } : null)
    : derivedTodos.length === 1
      ? todoRoute(derivedTodos[0])
      : derivedTodos.length > 1
        ? { name: "todos" }
        : null;

  return createPortal(
    <div
      ref={panel}
      role="dialog"
      aria-label={t("assistant-history.derived_popover_title")}
      onKeyDown={onKey}
      data-derived-chats
      className="fixed z-50 flex flex-col overflow-hidden rounded-card bg-surface shadow-overlay"
      style={{ left: place.left, top: place.top, width: WIDTH, maxHeight: place.maxHeight }}
    >
      <div className="flex items-center gap-2 px-3 pt-2.5 pb-1">
        <span className="min-w-0 flex-1 truncate text-meta font-semibold text-ink">{headerTitle}</span>
        <span className="shrink-0 rounded-full bg-field px-2 py-0.5 text-submeta font-medium text-ink-2 tabular-nums">{summaryText}</span>
      </div>
      {target.kind === "task" && originConversation && originConversation.mid && (
        <div className="px-2 pt-0.5">
          <a
            href={href(workerRoute(originConversation))}
            data-derived-origin-link
            onClick={(e) => {
              if (e.metaKey || e.ctrlKey || e.shiftKey) return;
              e.preventDefault();
              go(workerRoute(originConversation));
            }}
            title={t("assistant-history.derived_from_chat", { title: originConversation.label })}
            className="flex h-7 items-center gap-1.5 rounded-chip px-2 text-submeta font-medium text-accent-ink hover:bg-hover"
          >
            <Icon name="chat" size={12} stroke={2} className="shrink-0" />
            <span className="min-w-0 flex-1 truncate">{t("assistant-history.derived_from_chat", { title: originConversation.label })}</span>
            <Icon name="chevronRight" size={11} stroke={2.2} className="shrink-0 opacity-75" />
          </a>
        </div>
      )}
      <div className="px-2 pt-1 pb-1">
        <label className="flex h-8 items-center gap-2 rounded-chip bg-field px-2.5 text-ink-3">
          <Icon name="search" size={13} stroke={2} />
          <input
            ref={input}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setAt(0);
            }}
            onCompositionStart={() => setComposingSearch(true)}
            onCompositionEnd={() => setComposingSearch(false)}
            aria-label={t("assistant-history.derived_search_placeholder")}
            placeholder={t("assistant-history.derived_search_placeholder")}
            className="min-w-0 flex-1 bg-transparent text-meta text-ink outline-none placeholder:text-ink-3"
          />
        </label>
      </div>
      {hasDerived && (
        <SidebarFilterSegments
          label={t("assistant-history.derived_popover_title")}
          value={filter}
          onChange={(f) => { setFilter(f); setAt(0); }}
          data-derived-filter-tabs
          className="px-3"
          options={[
            { id: "active", label: t("assistant-history.derived_filter_active"), count: derivedActiveCount, leading: <StatusMark state="working" size="sm" />, attrs: { "data-derived-tab": "active" } },
            ...(showTodosSection ? [{ id: "todos" as const, label: t("assistant-history.derived_filter_todos"), count: derivedTodos.length, attrs: { "data-derived-tab": "todos" } }] : []),
            { id: "all", label: t("assistant-history.derived_filter_all"), count: summaryCount, attrs: { "data-derived-tab": "all" } },
          ]}
        />
      )}
      <div role="listbox" aria-label={t("assistant-history.derived_popover_title")} className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-1.5 pb-1.5">
        {primaryWorkers.length > 0 && (
          <div role="group" aria-label={t("assistant-history.derived_section_workers")}>
            <div className="px-2 pt-2 pb-1 text-label font-semibold text-ink-3">
              {olderWorkers.length > 0 ? t("assistant-history.derived_current_batch") : t("assistant-history.derived_section_workers")}
            </div>
            {primaryWorkers.map(renderWorkerRow)}
          </div>
        )}
        {olderWorkers.length > 0 && (
          <div role="group" aria-label={t("sidebar.older_batches", { count: olderWorkers.length })}>
            <button
              type="button"
              data-derived-older-toggle
              aria-expanded={olderOpen}
              onClick={() => { setOlderOpen((v) => !v); setAt(0); }}
              className="mt-1 flex h-7 w-full items-center gap-1.5 rounded-chip px-2 text-label font-semibold text-ink-3 hover:bg-hover hover:text-ink-2"
            >
              <Icon name={olderOpen ? "chevron" : "chevronRight"} size={11} stroke={2.2} />
              <span className="truncate">{t("sidebar.older_batches", { count: olderWorkers.length })}</span>
            </button>
            {olderOpen && olderWorkers.map(renderWorkerRow)}
          </div>
        )}
        {shownTodos.length > 0 && (
          <div role="group" aria-label={t("session-relations.derived_todos")}>
            <div className="px-2 pt-2 pb-1 text-label font-semibold text-ink-3">{t("session-relations.derived_todos")}</div>
            {shownTodos.map(renderTodoRow)}
          </div>
        )}
        {entries.length === 0 && (!historyError || hasDerived) && (
          closedLoading && !query.trim() && !hasDerived ? (
            <p className="px-2 py-6 text-center text-meta text-ink-3">{t("assistant-history.derived_loading_history")}</p>
          ) : filter === "active" && !query.trim() && hasDerived ? (
            <div className="flex items-center justify-center gap-2 px-2 py-6 text-meta text-ink-3">
              <span>{t("assistant-history.derived_active_empty")}</span>
              <button
                type="button"
                data-derived-show-all
                onClick={() => { setFilter("all"); setAt(0); }}
                className="touch-hit rounded-control px-1.5 py-0.5 text-meta font-medium text-accent-ink hover:bg-hover"
              >
                {t("sidebar.show_all")}
              </button>
            </div>
          ) : !query.trim() && !hasDerived ? (
            <p className="px-2 py-6 text-center text-meta text-ink-3">{t("assistant-history.derived_empty")}</p>
          ) : (
            <p className="px-2 py-6 text-center text-meta text-ink-3">{t("sidebar.no_match")}</p>
          )
        )}
      </div>
      {hasOlderClosed && (
        <div className="shrink-0 px-2.5 pt-1 pb-1.5">
          {historyError && (
            <p role="alert" className="px-2 py-1 text-center text-submeta text-red [overflow-wrap:anywhere]">{historyError}</p>
          )}
          <button
            type="button"
            data-derived-load-older
            disabled={closedLoading}
            onClick={loadHistory}
            className={cx("flex h-7 w-full items-center justify-center rounded-control px-2 text-submeta font-medium text-accent-ink hover:bg-hover disabled:opacity-50", historyError && "touch-hit")}
          >
            {closedLoading ? t("assistant-history.derived_loading_history") : historyError ? t("todos.closed_retry") : t("assistant-history.derived_load_older")}
          </button>
        </div>
      )}
      {footerRoute && (
        <a
          href={href(footerRoute)}
          onClick={(e) => {
            if (e.metaKey || e.ctrlKey) return;
            e.preventDefault();
            go(footerRoute);
          }}
          className="flex h-10 shrink-0 items-center gap-2 border-t border-line px-3.5 text-meta text-ink-2 hover:text-ink"
        >
          <Icon name="todo" size={13} stroke={2} />
          <span className="min-w-0 flex-1 truncate">
            {target.kind === "task"
              ? t("assistant-history.derived_view_task")
              : derivedTodos.length === 1
                ? t("assistant-history.derived_view_todos")
                : t("assistant-history.derived_view_all_todos", { count: derivedTodos.length })}
          </span>
          <Icon name="chevronRight" size={12} stroke={2.2} />
        </a>
      )}
    </div>,
    document.body,
  );
}
